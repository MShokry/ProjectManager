// Package ocr runs the operating system's OCR engine without a shell.
package ocr

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"projectmanager/internal/core"
)

type Engine struct {
	command   string
	prefix    []string
	name      string
	languages []string
	enabled   bool
}

type Page struct {
	Number int    `json:"page"`
	Text   string `json:"text"`
	Blank  bool   `json:"blank,omitempty"`
}

const outputLimit = 32 << 20

var ErrUnavailable = errors.New("OCR engine unavailable")

const visionUnavailable = "Vision recognition service unavailable"

// UnavailableMessage recognizes an unavailable service in persisted diagnostics.
func UnavailableMessage(message string) bool {
	return strings.Contains(message, visionUnavailable)
}

// Detect checks capabilities. A Vision helper can still extract PDF text when
// Vision's recognition service is unavailable.
func Detect(ctx context.Context, helperDir string) (*Engine, core.OCRInfo, error) {
	info := core.OCRInfo{Engine: "none", Languages: []string{}, Hint: "Enable the operating system OCR engine with Arabic and English language support."}
	dir, err := filepath.Abs(helperDir)
	if err != nil {
		return nil, info, err
	}
	engine, err := platform(dir)
	if errors.Is(err, exec.ErrNotFound) {
		return nil, info, nil
	}
	if err != nil || engine == nil {
		return nil, info, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if engine.name == "tesseract" {
		out, err := engine.run(ctx, "--list-langs")
		if err != nil {
			return nil, info, err
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		info.Languages = append(info.Languages, lines[1:]...)
	} else {
		out, err := engine.run(ctx, "info")
		if err != nil {
			return engine, info, err
		}
		var caps struct{ Languages []string }
		if err := json.Unmarshal(out, &caps); err != nil {
			return engine, info, err
		}
		info.Languages = append(info.Languages, caps.Languages...)
	}
	engine.languages = info.Languages
	var english bool
	for _, lang := range engine.languages {
		base, _, _ := strings.Cut(strings.ToLower(lang), "-")
		info.Arabic = info.Arabic || base == "ar" || base == "ara"
		english = english || base == "en" || base == "eng"
	}
	engine.enabled = info.Arabic || english
	if engine.enabled {
		info.Engine = engine.name
	}
	if info.Arabic && english {
		info.Hint = ""
	} else if engine.name == "windows" {
		info.Hint = "Install the missing Arabic or English OCR language features in Windows Settings."
	}
	return engine, info, nil
}

func (e *Engine) Available() bool { return e != nil && e.enabled }
func (e *Engine) NativePDF() bool { return e != nil && e.name == "vision" }

func (e *Engine) PDFText(ctx context.Context, path string) ([]Page, error) {
	if !e.NativePDF() {
		return nil, ErrUnavailable
	}
	return e.pages(ctx, "pdftext", path, nil)
}

func (e *Engine) Recognize(ctx context.Context, path string, pages []int) ([]Page, error) {
	if !e.Available() {
		return nil, ErrUnavailable
	}
	if e.name == "tesseract" {
		if len(pages) != 0 || strings.EqualFold(filepath.Ext(path), ".pdf") {
			return nil, ErrUnavailable
		}
		var langs []string
		for _, l := range []string{"ara", "eng"} {
			for _, supported := range e.languages {
				if l == supported {
					langs = append(langs, l)
				}
			}
		}
		data, err := e.run(ctx, path, "stdout", "-l", strings.Join(langs, "+"))
		if err != nil {
			return nil, err
		}
		frames := strings.Split(strings.TrimRight(string(data), "\f"), "\f")
		result := make([]Page, 0, len(frames))
		for i, frame := range frames {
			result = append(result, Page{Number: i + 1, Text: frame})
		}
		return result, nil
	}
	return e.pages(ctx, "ocr", path, pages)
}

func (e *Engine) pages(ctx context.Context, mode, path string, numbers []int) ([]Page, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	args := []string{mode, absolute}
	wanted := make(map[int]bool, len(numbers))
	if len(numbers) > 0 {
		list := make([]string, 0, len(numbers))
		for _, page := range numbers {
			if page < 1 || page > 2000 || wanted[page] {
				return nil, fmt.Errorf("invalid OCR page %d", page)
			}
			wanted[page] = true
			list = append(list, strconv.Itoa(page))
		}
		args = append(args, "--pages", strings.Join(list, ","))
	}
	out, err := e.run(ctx, args...)
	if err != nil {
		return nil, err
	}
	scanner := bufio.NewScanner(bytes.NewReader(out))
	scanner.Buffer(make([]byte, 4096), outputLimit)
	result := []Page{}
	last := 0
	for scanner.Scan() {
		var p Page
		if err := json.Unmarshal(scanner.Bytes(), &p); err != nil {
			return nil, fmt.Errorf("invalid %s helper output: %w", mode, err)
		}
		if p.Number <= last || p.Number > 2000 || len(numbers) == 0 && p.Number != last+1 || len(numbers) != 0 && !wanted[p.Number] {
			return nil, fmt.Errorf("unexpected %s page %d", mode, p.Number)
		}
		last = p.Number
		result = append(result, p)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(result) == 0 || len(numbers) != 0 && len(result) != len(numbers) {
		return nil, fmt.Errorf("%s helper omitted pages", mode)
	}
	return result, nil
}

type limitedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, fmt.Errorf("helper output exceeds %d bytes", b.limit)
	}
	return b.Buffer.Write(p)
}

func (e *Engine) run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, e.command, append(append([]string{}, e.prefix...), args...)...)
	cmd.WaitDelay = time.Second
	out := limitedBuffer{limit: outputLimit}
	stderr := limitedBuffer{limit: 8192}
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		diagnostic := strings.TrimSpace(stderr.String())
		var exit *exec.ExitError
		if e.name == "vision" && errors.As(err, &exit) {
			noService := exit.ExitCode() == 69 && UnavailableMessage(diagnostic)
			// The framework emits both lines when its pixel-buffer service
			// is inaccessible in a restricted process.
			restricted := strings.Contains(diagnostic, "sysctlbyname for kern.hv_vmm_present failed") &&
				strings.Contains(diagnostic, "com.apple.Vision Code=8") && strings.Contains(diagnostic, "Failed to create CVPixelBuffer")
			if noService || restricted {
				return nil, fmt.Errorf("%w: %s: %s", ErrUnavailable, visionUnavailable, diagnostic)
			}
		}
		return nil, fmt.Errorf("%s %s: %w: %s", e.name, args[0], err, diagnostic)
	}
	return out.Bytes(), nil
}

func install(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() == int64(len(data)) {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(h, io.LimitReader(f, int64(len(data))+1))
		_ = f.Close()
		sum := sha256.Sum256(data)
		if err == nil && bytes.Equal(h.Sum(nil), sum[:]) && (mode&0100 == 0 || info.Mode().Perm() == mode) {
			return nil
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pm-helper-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	closeErr := tmp.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return os.Rename(tmp.Name(), path)
}
