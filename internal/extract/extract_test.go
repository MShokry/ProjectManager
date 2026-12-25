package extract

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"

	"projectmanager/internal/ocr"
)

const bilingual = "Engineering schedule أحمد المشروع"

func fixture(t *testing.T, name string, b []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func zipFixture(t *testing.T, ext string, contents map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bilingual"+ext)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for name, body := range contents {
		z, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := z.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTextAndOfficeFixtures(t *testing.T) {
	cp, err := charmap.Windows1256.NewEncoder().String(bilingual)
	if err != nil {
		t.Fatal(err)
	}
	word := map[string]string{"word/document.xml": `<w:document xmlns:w="urn:word"><w:body><w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>Overview</w:t></w:r></w:p><w:p><w:r><w:t>` + bilingual + `</w:t></w:r></w:p></w:body></w:document>`}
	book := map[string]string{
		"xl/workbook.xml":            `<workbook xmlns:r="urn:relationships"><sheets><sheet name="Budget" r:id="sheet"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="sheet" Target="/xl/worksheets/sheet7.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       `<sst><si><t>Engineering schedule</t></si><si><r><t>أحمد </t></r><r><t>المشروع</t></r></si></sst>`,
		"xl/worksheets/sheet7.xml":   `<worksheet><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>Header</t></is></c></row><row r="4"><c r="A4" t="s"><v>0</v></c><c r="C4" t="s"><v>1</v></c></row></sheetData></worksheet>`,
	}
	presentation := map[string]string{
		"ppt/presentation.xml":            `<p:presentation xmlns:p="urn:ppt" xmlns:r="urn:rel"><p:sldIdLst><p:sldId id="256" r:id="a"/><p:sldId id="257" r:id="b"/></p:sldIdLst></p:presentation>`,
		"ppt/_rels/presentation.xml.rels": `<Relationships><Relationship Id="b" Target="slides/slide1.xml"/><Relationship Id="a" Target="slides/slide2.xml"/></Relationships>`,
		"ppt/slides/slide1.xml":           `<p:sld xmlns:p="urn:ppt" xmlns:a="urn:drawing"><p:spTree><a:p><a:r><a:t>Second</a:t></a:r></a:p></p:spTree></p:sld>`,
		"ppt/slides/slide2.xml":           `<p:sld xmlns:p="urn:ppt" xmlns:a="urn:drawing"><p:spTree><a:p><a:r><a:t>` + bilingual + `</a:t></a:r></a:p></p:spTree></p:sld>`,
	}
	cases := []struct {
		path, locator string
		check         func(Result)
	}{
		{fixture(t, "utf8.txt", []byte(bilingual)), "part 1", nil},
		{fixture(t, "legacy.txt", []byte(cp)), "part 1", nil},
		{fixture(t, "notes.md", []byte("# Overview\n"+bilingual+"\n\n```\n# Code\n```\n")), "heading Overview", nil},
		{fixture(t, "report.html", []byte("<html><head><title>hidden</title></head><body><h1>Overview</h1><p>Engineering <b>schedule</b> أحمد المشروع</p><script>hidden</script></body></html>")), "heading Overview", nil},
		{fixture(t, "data.csv", []byte("Header,Owner\nEngineering schedule,أحمد المشروع\n")), "sheet CSV", nil},
		{fixture(t, "mail.eml", []byte("From: Owner <owner@example.test>\r\nSubject: =?UTF-8?Q?Project_report?=\r\nMIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=b\r\n\r\n--b\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n"+bilingual+"\r\n--b\r\nContent-Type: text/html; charset=UTF-8\r\n\r\n<p>additional alternative</p>\r\n--b--\r\n")), "body", func(r Result) {
			var meta map[string]string
			if err := json.Unmarshal(r.Meta, &meta); err != nil || meta["subject"] != "Project report" || !strings.Contains(meta["from"], "owner@example.test") {
				t.Fatalf("mail metadata: %s (%v)", r.Meta, err)
			}
		}},
		{zipFixture(t, ".docx", word), "part 1", nil},
		{zipFixture(t, ".xlsx", book), "sheet Budget", func(r Result) {
			if len(r.Parts[0].Rows) != 4 || len(r.Parts[0].Rows[3]) != 3 || r.Parts[0].Rows[3][1] != "" {
				t.Fatalf("rows: %#v", r.Parts[0].Rows)
			}
		}},
		{zipFixture(t, ".pptx", presentation), "slide 1", func(r Result) {
			if r.Pages != 2 || r.Parts[0].Heading != bilingual || r.Parts[1].Heading != "Second" {
				t.Fatalf("slide order: %#v", r)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(filepath.Base(tc.path), func(t *testing.T) {
			got, err := File(t.Context(), tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, part := range got.Parts {
				text := part.Text
				for _, row := range part.Rows {
					text += " " + strings.Join(row, " ")
				}
				if strings.Contains(text, "hidden") {
					t.Fatalf("unexpected text: %s", text)
				}
				found = found || part.Locator == tc.locator && strings.Contains(text, "Engineering schedule") && strings.Contains(text, "أحمد المشروع")
			}
			if !found {
				t.Fatalf("missing bilingual text and locator: %#v", got)
			}
			if tc.check != nil {
				tc.check(got)
			}
		})
	}
}

func TestMalformedAndHostileFiles(t *testing.T) {
	bomb := zipFixture(t, ".docx", map[string]string{"unused": ""})
	// A forged central-directory size tests the preflight expansion limit
	// without allocating or expanding hundreds of megabytes in the test.
	data, err := os.ReadFile(bomb)
	if err != nil {
		t.Fatal(err)
	}
	index := strings.Index(string(data), "PK\x01\x02")
	if index < 0 {
		t.Fatal("invalid fixture")
	}
	data[index+24], data[index+25], data[index+26], data[index+27] = 0, 0, 0, 13
	if err := os.WriteFile(bomb, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		bomb, fixture(t, "broken.docx", []byte("PK\x03\x04 corrupted")),
		fixture(t, "broken.pdf", []byte("%PDF-1.7\nnot a page tree")),
		fixture(t, "wrong.png", []byte("this is text")),
		fixture(t, "wrong.txt", []byte("PK\x03\x04")),
		zipFixture(t, ".xlsx", map[string]string{"word/document.xml": `<document/>`}),
	} {
		if _, err := File(t.Context(), path, nil); err == nil {
			t.Errorf("%s unexpectedly succeeded", filepath.Base(path))
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := File(ctx, fixture(t, "cancel.txt", []byte(bilingual)), nil); err != context.Canceled {
		t.Fatalf("cancel: %v", err)
	}
}

func TestImageMetadataAndMixedPDFWithoutOCR(t *testing.T) {
	for _, ext := range []string{"png", "jpg", "tiff"} {
		got, err := File(t.Context(), filepath.Join("..", "..", "testdata", "bilingual."+ext), nil)
		if err != nil || got.Pages != 1 || !got.NeedsOCR || got.OCRPages != 0 {
			t.Fatalf("%s: %#v (%v)", ext, got, err)
		}
	}
	got, err := File(t.Context(), filepath.Join("..", "..", "testdata", "mixed.pdf"), nil)
	if err != nil || got.Pages != 2 || len(got.Parts) != 1 || got.Parts[0].Locator != "p. 1" ||
		!strings.Contains(got.Parts[0].Text, "Engineering project") || !got.NeedsOCR {
		t.Fatalf("mixed PDF: %#v (%v)", got, err)
	}
}

func TestVisionMixedPDF(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS Vision")
	}
	e, info, err := ocr.Detect(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !e.Available() || !info.Arabic {
		t.Skipf("Arabic Vision engine unavailable: %s", info.Hint)
	}
	got, err := File(t.Context(), filepath.Join("..", "..", "testdata", "mixed.pdf"), e)
	if err != nil {
		t.Fatal(err)
	}
	if got.NeedsOCR && ocr.UnavailableMessage(got.Error) {
		t.Skipf("Vision recognition engine unavailable: %s", got.Error)
	}
	if got.NeedsOCR || got.OCRPages != 1 || len(got.Parts) != 2 || got.Parts[1].Locator != "p. 2" ||
		!strings.Contains(got.Parts[1].Text, "المشروع") || !strings.Contains(strings.ToLower(got.Parts[1].Text), "project") {
		t.Fatalf("mixed PDF: %#v", got)
	}
}
