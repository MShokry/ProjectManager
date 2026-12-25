// Package extract converts supported documents into independently locatable parts.
package extract

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"projectmanager/internal/ocr"
)

const (
	MaxFileSize = 100 << 20
	maxExpanded = 200 << 20
	maxText     = 32 << 20
	maxPages    = 2000
)

type Part struct {
	Locator string
	Heading string
	Text    string
	// Tabular parts carry raw rows; the chunker repeats their first row.
	Rows [][]string
	// RowLines holds physical line ranges for formats with multiline rows.
	RowLines []LineRange
}

type LineRange struct{ First, Last int }

type Result struct {
	Parts    []Part
	Pages    int
	OCRPages int
	NeedsOCR bool
	Error    string
	Warning  string
	Meta     json.RawMessage
}

func (r *Result) warn(message string) {
	if r.Warning == "" {
		r.Warning = message
	} else if len(r.Warning) < maxWarningBytes {
		r.Warning += "; " + message
	}
}

const maxWarningBytes = 8000

func Supported(ext string) bool {
	switch strings.ToLower(ext) {
	case ".pdf", ".docx", ".xlsx", ".pptx", ".html", ".htm", ".md", ".txt", ".csv", ".eml", ".png", ".jpg", ".jpeg", ".tiff", ".tif":
		return true
	}
	return false
}

func File(ctx context.Context, path string, engine *ocr.Engine) (result Result, err error) {
	defer func() {
		if recover() != nil {
			result, err = Result{}, errors.New("malformed document caused an extractor error")
		}
	}()
	f, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return result, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxFileSize {
		return result, errors.New("document must be a regular file of at most 100 MiB")
	}
	extractCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".pdf":
		result, err = extractPDF(extractCtx, ctx, path, engine)
	case ".png", ".jpg", ".jpeg", ".tiff", ".tif":
		result, err = extractImage(ctx, f, info.Size(), path, ext, engine)
	case ".docx", ".xlsx", ".pptx":
		result, err = office(extractCtx, f, info.Size(), ext)
	case ".txt", ".md", ".html", ".htm", ".csv", ".eml":
		result, err = extractText(extractCtx, f, ext)
	default:
		return result, fmt.Errorf("unsupported extension %q", ext)
	}
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if err != nil {
		return Result{}, err
	}
	if ext != ".pdf" && ext != ".png" && ext != ".jpg" && ext != ".jpeg" && ext != ".tiff" && ext != ".tif" && extractCtx.Err() != nil {
		return Result{}, extractCtx.Err()
	}
	return result, checkResult(result)
}

func checkResult(r Result) error {
	total := 0
	if r.Pages > maxPages {
		return fmt.Errorf("document exceeds %d pages", maxPages)
	}
	for _, part := range r.Parts {
		total += len(part.Heading) + len(part.Text)
		for _, row := range part.Rows {
			for _, cell := range row {
				total += len(cell) + 1
			}
		}
		if total > maxText {
			return fmt.Errorf("extracted text exceeds %d MiB", maxText>>20)
		}
	}
	return nil
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func readBounded(ctx context.Context, r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(contextReader{ctx, r}, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = fmt.Errorf("input exceeds %d bytes", limit)
	}
	return b, err
}
