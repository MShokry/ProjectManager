package extract

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"

	"projectmanager/internal/ocr"
)

// The fallback parser operates in a disposable process so malformed fonts,
// compressed streams and cyclic PDF objects cannot hang the scan worker.
const pdfWorkerArg = "--pm-internal-pdf-text"

func init() {
	if len(os.Args) != 2 || os.Args[1] != pdfWorkerArg {
		return
	}
	debug.SetMemoryLimit(96 << 20)
	if err := pdfWorker(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func pdfWorker(f *os.File, out io.Writer) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("malformed PDF")
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxFileSize {
		return errors.New("invalid PDF input")
	}
	reader, err := pdf.NewReader(f, info.Size())
	if err != nil {
		return err
	}
	count := reader.NumPage()
	if count < 1 || count > maxPages {
		return errors.New("invalid PDF page count")
	}
	fonts := make(map[string]*pdf.Font)
	total := 0
	encoder := json.NewEncoder(out)
	for i := 1; i <= count; i++ {
		page := reader.Page(i)
		if page.V.IsNull() {
			return errors.New("invalid PDF page tree")
		}
		for _, name := range page.Fonts() {
			font := page.Font(name)
			fonts[name] = &font
		}
		text, err := page.GetPlainText(fonts)
		clear(fonts)
		if err != nil {
			return err
		}
		total += len(text)
		if total > maxText {
			return errors.New("PDF text exceeds the extraction limit")
		}
		if err := encoder.Encode(ocr.Page{Number: i, Text: text, Blank: strings.TrimSpace(text) == "" && blankPDFPage(page)}); err != nil {
			return err
		}
	}
	return nil
}

// Blankness is a structural check. A page with painting operations or
// annotations may be a scan or outlined text even when the text layer is empty.
func blankPDFPage(page pdf.Page) bool {
	if page.V.Key("Annots").Len() != 0 {
		return false
	}
	content := page.V.Key("Contents")
	if content.IsNull() {
		return true
	}
	blank := true
	pdf.Interpret(content, func(stack *pdf.Stack, op string) {
		for stack.Len() > 0 {
			stack.Pop()
		}
		switch op {
		case "Do", "BI", "ID", "EI", "sh", "S", "s", "f", "F", "f*", "B", "B*", "b", "b*", "Tj", "TJ", "'", "\"":
			blank = false
		}
	})
	return blank
}

func fallbackPDF(ctx context.Context, path string) ([]ocr.Page, error) {
	command, err := os.Executable()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	cmd := exec.CommandContext(ctx, command, pdfWorkerArg)
	cmd.Stdin = f
	cmd.WaitDelay = time.Second
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	defer pipe.Close()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pages := []ocr.Page{}
	// JSON can escape each source byte into six output bytes. Bound the
	// decoded worker output and kill on overflow before waiting for the process.
	s := bufio.NewScanner(pipe)
	s.Buffer(make([]byte, 4096), 6*maxText+1024)
	total := 0
	var parseErr error
	for s.Scan() {
		var page ocr.Page
		if err := json.Unmarshal(s.Bytes(), &page); err != nil || page.Number != len(pages)+1 || page.Number > maxPages {
			parseErr = errors.New("invalid PDF text output")
			break
		}
		total += len(page.Text)
		if total > maxText {
			parseErr = errors.New("PDF text exceeds the extraction limit")
			break
		}
		pages = append(pages, page)
	}
	if parseErr == nil {
		parseErr = s.Err()
	}
	if parseErr != nil {
		_ = cmd.Process.Kill()
	}
	if err := cmd.Wait(); ctx.Err() != nil {
		return nil, ctx.Err()
	} else if parseErr != nil {
		return nil, parseErr
	} else if err != nil || len(pages) == 0 {
		return nil, errors.New("cannot read PDF pages (damaged or encrypted PDF)")
	}
	return pages, nil
}

func extractPDF(textCtx, ctx context.Context, path string, engine *ocr.Engine) (Result, error) {
	f, err := os.Open(path)
	if err != nil {
		return Result{}, err
	}
	var head [1024]byte
	n, readErr := f.Read(head[:])
	_ = f.Close()
	if readErr != nil && readErr != io.EOF {
		return Result{}, readErr
	}
	if bytes.Index(head[:n], []byte("%PDF-")) < 0 {
		return Result{}, errors.New("file is not a PDF")
	}
	var pages []ocr.Page
	if engine.NativePDF() {
		pages, err = engine.PDFText(textCtx, path)
		if err == nil {
			// PDFKit returns empty text for both scans and empty pages. Use the
			// isolated parser to identify empty pages when it can read the file.
			for _, page := range pages {
				if strings.TrimSpace(page.Text) == "" {
					if structure, e := fallbackPDF(textCtx, path); e == nil && len(structure) == len(pages) {
						for i := range pages {
							pages[i].Blank = structure[i].Blank && strings.TrimSpace(pages[i].Text) == ""
						}
					}
					break
				}
			}
		}
	} else {
		pages, err = fallbackPDF(textCtx, path)
	}
	if err != nil {
		return Result{}, err
	}
	out := Result{Pages: len(pages)}
	var needs []int
	for _, page := range pages {
		if !page.Blank && (textQuality(page.Text) == 0 || letterCount(page.Text) < 20) {
			needs = append(needs, page.Number)
		}
	}
	recognized := make(map[int]string)
	var ocrError string
	if len(needs) > 0 && engine.Available() {
		for i := 0; i < len(needs); i += 16 {
			ocrCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
			batch, err := engine.Recognize(ocrCtx, path, needs[i:min(i+16, len(needs))])
			cancel()
			if err != nil {
				ocrError = err.Error()
				break
			}
			for _, page := range batch {
				recognized[page.Number] = page.Text
			}
		}
	}
	out = pdfParts(pages, recognized)
	if out.NeedsOCR {
		out.Error = ocrError
	}
	return out, nil
}

func pdfParts(pages []ocr.Page, recognized map[int]string) Result {
	out := Result{Pages: len(pages)}
	for _, page := range pages {
		text := page.Text
		if candidate := recognized[page.Number]; textQuality(candidate) > textQuality(text) {
			text = candidate
			out.OCRPages++
		}
		if !page.Blank && textQuality(text) == 0 {
			out.NeedsOCR = true
		}
		if strings.TrimSpace(text) != "" {
			out.Parts = append(out.Parts, Part{Locator: fmt.Sprintf("p. %d", page.Number), Text: text})
		}
	}
	return out
}

func letterCount(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

func textQuality(s string) int {
	var score, bad, total int
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		total++
		switch {
		case r == utf8.RuneError, unicode.Is(unicode.Co, r), unicode.IsControl(r):
			bad++
		case unicode.IsLetter(r), unicode.IsNumber(r):
			score += 3
		case unicode.IsPunct(r), unicode.IsSymbol(r):
			score++
		}
	}
	if bad*100 > 15*total {
		return 0
	}
	return score
}
