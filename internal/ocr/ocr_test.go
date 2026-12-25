//go:build darwin

package ocr

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"projectmanager/internal/textnorm"
)

func TestEmbeddedHelperExecutableAndSigned(t *testing.T) {
	dir := t.TempDir()
	engine, _, err := Detect(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(dir, "pm-ocr")
	s, err := os.Stat(helper)
	if err != nil || s.Mode().Perm() != 0700 {
		t.Fatalf("unpacked helper mode: %v (%v)", s, err)
	}
	out, err := exec.CommandContext(t.Context(), "codesign", "--verify", "--strict", "--all-architectures", helper).CombinedOutput()
	if err != nil {
		t.Fatalf("signature: %v: %s", err, out)
	}
	out, err = exec.CommandContext(t.Context(), "lipo", "-archs", helper).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "x86_64") || !strings.Contains(string(out), "arm64") {
		t.Fatalf("architectures: %s (%v)", out, err)
	}
	pages, err := engine.PDFText(t.Context(), filepath.Join("..", "..", "testdata", "mixed.pdf"))
	if err != nil || len(pages) != 2 || !strings.Contains(pages[0].Text, "Engineering project") || strings.TrimSpace(pages[1].Text) != "" {
		t.Fatalf("PDFKit returned %#v (%v)", pages, err)
	}
	arabic, err := engine.PDFText(t.Context(), filepath.Join("..", "..", "testdata", "arabic-text.pdf"))
	if err != nil || len(arabic) != 1 {
		t.Fatalf("Arabic PDF text: %#v (%v)", arabic, err)
	}
	normalized := textnorm.Normalize(arabic[0].Text)
	if !strings.Contains(normalized, "مشروع") || !strings.Contains(normalized, "احمد") {
		t.Fatalf("Arabic PDFKit normalization: %q -> %q", arabic[0].Text, normalized)
	}

	if err := os.Chmod(helper, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Detect(t.Context(), dir); err != nil {
		t.Fatalf("could not repair permissions: %v", err)
	}
	if info, err := os.Stat(helper); err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("helper permissions not repaired: %v (%v)", info, err)
	}
}

func TestVisionRecognizesBilingualImages(t *testing.T) {
	engine, info, err := Detect(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !engine.Available() || !info.Arabic {
		t.Skipf("Arabic Vision engine unavailable: %s", info.Hint)
	}
	for _, ext := range []string{"png", "jpg", "tiff"} {
		pages, err := engine.Recognize(t.Context(), filepath.Join("..", "..", "testdata", "bilingual."+ext), nil)
		if errors.Is(err, ErrUnavailable) {
			t.Skipf("Vision recognition engine unavailable: %v", err)
		}
		if err != nil || len(pages) != 1 {
			t.Fatalf("%s: %#v (%v)", ext, pages, err)
		}
		text := textnorm.Normalize(pages[0].Text)
		if !strings.Contains(text, "project") || !strings.Contains(text, "مشروع") ||
			!strings.Contains(text, "احمد") {
			t.Fatalf("%s: unexpected Vision output %q", ext, pages[0].Text)
		}
	}
}
