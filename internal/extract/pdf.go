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
		if err := encoder.Encode(ocr.Page{Number: i, Text: text}); err != nil {
			return err
		}
	}
	return nil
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
	s := bufio.NewScanner(io.LimitReader(pipe, 2*maxText+1))
	s.Buffer(make([]byte, 4096), 2*maxText)
	var parseErr error
	for s.Scan() {
		var page ocr.Page
		if err := json.Unmarshal(s.Bytes(), &page); err != nil || page.Number != len(pages)+1 || page.Number > maxPages {
			parseErr = errors.New("invalid PDF text output")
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

	} else {
		pages, err = fallbackPDF(textCtx, path)
	}
	if err != nil {
		return Result{}, err
	}
	out := Result{Pages: len(pages)}
	var needs []int
	for _, page := range pages {
		if !usableText(page.Text) {
			needs = append(needs, page.Number)
		}
	}
	recognized := make(map[int]string)
	if len(needs) > 0 && engine.Available() {
		// Batch page rendering while bounding OCR time separately from text extraction.
		for i := 0; i < len(needs); i += 16 {
			ocrCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
			batch, err := engine.Recognize(ocrCtx, path, needs[i:min(i+16, len(needs))])
			cancel()
			if err != nil {
				out.Error = err.Error()
				break
			}
			for _, page := range batch {
				recognized[page.Number] = page.Text
				out.OCRPages++
			}
		}
	}
	out.NeedsOCR = out.OCRPages < len(needs)
	for _, page := range pages {
		text := page.Text
		if !usableText(text) {
			text = recognized[page.Number]
		}
		if strings.TrimSpace(text) != "" {
			out.Parts = append(out.Parts, Part{Locator: fmt.Sprintf("p. %d", page.Number), Text: text})
		}
	}
	return out, nil
}

func usableText(s string) bool {
	var letters, bad, total int
	for _, r := range s {
		total++
		switch {
		case unicode.IsLetter(r):
			letters++
		case r == utf8.RuneError, unicode.Is(unicode.Co, r),
			unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t':
			bad++
		}
	}
	return letters >= 20 && bad*100 <= 15*total
}
