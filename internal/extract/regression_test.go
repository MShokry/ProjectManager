package extract

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	textunicode "golang.org/x/text/encoding/unicode"

	"projectmanager/internal/ocr"
)

func TestHTMLImplicitHeadAndBlockSpacing(t *testing.T) {
	for _, tc := range []struct{ html, want string }{
		{"<html><head><meta charset=utf-8><title>Hidden</title><body><p>Budget is 500</p>", "Budget is 500"},
		{"<head><style>Hidden</style><div>Budget is 500</div>", "Budget is 500"},
		{"<div>Owner</div>Ali<dl><dt>Due</dt><dd>May</dd></dl><table><tr><td>One</td><td>Two</td></tr></table><ul><li>Done</li></ul>Next", "Owner Ali Due May One Two Done Next"},
	} {
		got, err := htmlParts(t.Context(), tc.html)
		if err != nil || len(got.Parts) != 1 || strings.Join(strings.Fields(got.Parts[0].Text), " ") != tc.want {
			t.Fatalf("%q: %#v, %v", tc.html, got, err)
		}
	}
}

func readParts(t *testing.T, file string) (Result, map[string]string) {
	t.Helper()
	got, err := File(t.Context(), file, nil)
	if err != nil {
		t.Fatal(err)
	}
	parts := map[string]string{}
	for _, part := range got.Parts {
		if _, exists := parts[part.Locator]; exists {
			t.Fatalf("duplicate locator: %s", part.Locator)
		}
		parts[part.Locator] = strings.TrimSpace(part.Text)
	}
	return got, parts
}

func TestWordSupplementaryPartsAndTextBoxes(t *testing.T) {
	const ns = `xmlns:w="urn:word" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"`
	file := zipFixture(t, ".docx", map[string]string{
		"word/document.xml": `<w:document ` + ns + `><w:body>
 <w:p><w:t>Before</w:t><mc:AlternateContent><mc:Choice><w:txbxContent><w:p><w:t>Total</w:t></w:p><w:p><w:t>500</w:t></w:p></w:txbxContent></mc:Choice>
 <mc:Fallback><w:p><w:t>Duplicate</w:t></w:p></mc:Fallback></mc:AlternateContent><w:t>After</w:t></w:p>
 <w:p><w:t>INV</w:t><w:noBreakHyphen/><w:t>7</w:t></w:p>
 </w:body></w:document>`,
		"word/header1.xml":   "<hdr><p><t>Contract 4471</t></p></hdr>",
		"word/header2.xml":   "<hdr><p><t>Contract 4471</t></p></hdr>",
		"word/footer1.xml":   "<ftr><p><t>Owner review</t></p></ftr>",
		"word/footer2.xml":   "<ftr><p><t>Owner review</t></p></ftr>",
		"word/footnotes.xml": "<footnotes><footnote id='7'><p><t>Penalty</t></p></footnote><footnote id='8'><p><t>Approval</t></p></footnote></footnotes>",
		"word/endnotes.xml":  "<endnotes><endnote id='9'><p><t>Appendix</t></p></endnote></endnotes>",
		"word/comments.xml":  "<comments><comment id='10'><p><t>Check with finance</t></p></comment></comments>",
	})
	got, parts := readParts(t, file)
	want := map[string]string{"part 1": "Before\n\nTotal\n\n500\n\nAfter\n\nINV-7", "header 1": "Contract 4471", "footer 1": "Owner review",
		"footnote 7": "Penalty", "footnote 8": "Approval", "endnote 9": "Appendix", "comment 10": "Check with finance"}
	if !reflect.DeepEqual(parts, want) || got.Warning != "" {
		t.Fatalf("parts=%#v warning=%q", parts, got.Warning)
	}
}

func TestSlideNotesChartsAndSmartArt(t *testing.T) {
	file := zipFixture(t, ".pptx", map[string]string{
		"ppt/presentation.xml":            `<presentation xmlns:r="r"><sldId r:id="a"/><sldId r:id="b"/><sldId r:id="c"/></presentation>`,
		"ppt/_rels/presentation.xml.rels": `<Relationships><Relationship Id="a" Target="slides/slide1.xml"/><Relationship Id="b" Target="slides/slide2.xml"/><Relationship Id="c" Target="slides/slide3.xml"/></Relationships>`,
		"ppt/slides/slide1.xml":           "<sld><p><t>First</t></p></sld>",
		"ppt/slides/slide2.xml":           "<sld><p><t>Second</t></p></sld>",
		"ppt/slides/slide3.xml":           "<sld xmlns:r='r'><p><t>Third</t></p><chart r:id='missing'/></sld>",
		"ppt/slides/_rels/slide3.xml.rels": `<Relationships><Relationship Id="n" Target="../notesSlides/notesSlide12.xml"/>
 <Relationship Id="c" Target="../charts/chart5.xml"/><Relationship Id="u" Type="http://example.test/chartEx" Target="../charts/chartEx1.xml"/>
 <Relationship Id="d" Target="../diagrams/data7.xml"/></Relationships>`,
		"ppt/notesSlides/notesSlide12.xml": "<notes><p><t>Go-live moved to June</t></p></notes>",
		"ppt/charts/chart5.xml":            "<chartSpace><title><p><t>Pipeline</t></p></title><strRef><f>Sheet!A1</f><strCache><pt><v>Forecast</v></pt></strCache></strRef></chartSpace>",
		"ppt/diagrams/data7.xml":           "<dataModel><pt><t><p><t>Legal review</t></p></t></pt></dataModel>",
	})
	got, parts := readParts(t, file)
	if got.Pages != 3 || parts["slide 3 notes"] != "Go-live moved to June" || parts["slide 3 chart"] != "Pipeline\nForecast" ||
		parts["slide 3 SmartArt"] != "Legal review" || parts["slide 3"] != "Third" || !strings.Contains(got.Warning, "slide 3 chart not read") || !strings.Contains(got.Warning, "slide 3 chart relationship missing") {
		t.Fatalf("parts=%#v result=%#v", parts, got)
	}
}

func TestWorkbookStylesMissingValuesChartSheetAndMerges(t *testing.T) {
	for _, tc := range []struct{ date1904, date string }{{"0", "1900-01-02"}, {"1", "1904-01-03"}} {
		t.Run(tc.date, func(t *testing.T) {
			file := zipFixture(t, ".xlsx", map[string]string{
				"xl/workbook.xml":            `<workbook xmlns:r="r"><workbookPr date1904="` + tc.date1904 + `"/><sheets><sheet name="Chart1" r:id="chart"/><sheet name="Data" r:id="data"/></sheets></workbook>`,
				"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="data" Target="worksheets/sheet1.xml"/><Relationship Id="chart" Target="chartsheets/sheet1.xml"/></Relationships>`,
				"xl/chartsheets/sheet1.xml":  "<chartsheet/>",
				"xl/styles.xml": `<styleSheet><numFmts><numFmt numFmtId="165" formatCode="yyyy-mm-dd hh:mm:ss"/><numFmt numFmtId="166" formatCode="0.0#%"/><numFmt numFmtId="167" formatCode="0.0&quot; days&quot;"/></numFmts><cellXfs>
 <xf numFmtId="0"/><xf numFmtId="14"/><xf numFmtId="20"/><xf numFmtId="9"/><xf numFmtId="10"/><xf numFmtId="165"/><xf numFmtId="166"/><xf numFmtId="167"/>
 </cellXfs></styleSheet>`,
				"xl/worksheets/sheet1.xml": `<worksheet><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>Merged title</t></is></c><c r="C1" t="inlineStr"><is><t>Other header</t></is></c></row>
 <row r="3"><c r="A3" s="1"><v>2</v></c><c r="B3" s="2"><v>0.5625</v></c><c r="C3" s="3"><v>0.15</v></c><c r="D3" s="4"><v>0.15</v></c>
 <c r="E3" s="5"><v>2.5</v></c><c r="F3" s="6"><v>0.1255</v></c><c r="G3"><f>SUM(1,2)</f><v/></c><c r="H3"><f>1+1</f><v>2</v></c>
 <c r="I3" s="7"><v>12</v></c><c r="J3" t="s"><f>f()</f></c></row></sheetData><mergeCells><mergeCell ref="A1:B2"/></mergeCells></worksheet>`,
			})
			got, err := File(t.Context(), file, nil)
			if err != nil || got.Pages != 1 || len(got.Parts) != 1 || got.Parts[0].Locator != "sheet Data" ||
				!strings.Contains(got.Warning, "2 formulas have no saved value") || !strings.Contains(got.Warning, "Chart1") {
				t.Fatalf("%#v %v", got, err)
			}
			want := [][]string{{"Merged title", "", "Other header"}, nil, {tc.date, "13:30:00", "15%", "15.00%", tc.date + "T12:00:00", "12.55%", "", "2", "12", ""}}
			if !reflect.DeepEqual(got.Parts[0].Rows, want) {
				t.Fatalf("rows %#v", got.Parts[0].Rows)
			}
		})
	}
}

func tinyPDF(t *testing.T, contents ...string) string {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	object := func(data string) {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offsets)-1, data)
	}
	object("<</Type/Catalog/Pages 2 0 R>>")
	var kids strings.Builder
	for i := range contents {
		fmt.Fprintf(&kids, "%d 0 R ", i+3)
	}
	object(fmt.Sprintf("<</Type/Pages/Kids[%s]/Count %d>>", kids.String(), len(contents)))
	font := 3 + 2*len(contents)
	for i := range contents {
		object(fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Resources<</Font<</F1 %d 0 R>>>>/Contents %d 0 R>>", font, i+3+len(contents)))
	}
	for _, text := range contents {
		object(fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(text), text))
	}
	object("<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>")
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return fixture(t, "sample.pdf", b.Bytes())
}

func TestPDFShortNativeAndBlankPages(t *testing.T) {
	file := tinyPDF(t, "BT /F1 12 Tf 72 700 Td (Total: 5,000 SAR) Tj ET", "q Q", "BT /F1 12 Tf 72 700 Td (Ordinary readable text on another page) Tj ET")
	got, parts := readParts(t, file)
	if got.NeedsOCR || got.Pages != 3 || got.OCRPages != 0 || parts["p. 1"] != "Total: 5,000 SAR" || len(parts) != 2 {
		t.Fatalf("parts=%#v result=%#v", parts, got)
	}
	pages := []ocr.Page{{Number: 1, Text: "Total: 5,000 SAR"}, {Number: 2, Blank: true}, {Number: 3, Text: "Due"}, {Number: 4}}
	got = pdfParts(pages, map[int]string{1: "", 2: "", 3: "Due next Friday", 4: ""})
	if !got.NeedsOCR || got.OCRPages != 1 || len(got.Parts) != 2 || got.Parts[0].Text != "Total: 5,000 SAR" || got.Parts[1].Text != "Due next Friday" {
		t.Fatalf("OCR merge: %#v", got)
	}
	got = pdfParts(pages[:3], map[int]string{1: "Total", 3: ""})
	if got.NeedsOCR || got.OCRPages != 0 || got.Parts[0].Text != "Total: 5,000 SAR" {
		t.Fatalf("%#v", got)
	}
}

func TestMailForwardedAndAttachments(t *testing.T) {
	document := zipFixture(t, ".docx", map[string]string{"word/document.xml": "<document><p><t>Attached decision</t></p></document>"})
	zipBytes, err := os.ReadFile(document)
	if err != nil {
		t.Fatal(err)
	}
	mailText := `From: owner@example.test
Subject: Project
Content-Type: multipart/mixed; boundary=x

--x
Content-Type: text/plain

See attached
--x
Content-Type: text/plain; charset=windows-1252
Content-Disposition: attachment; filename=minutes.txt
Content-Transfer-Encoding: quoted-printable

ATTACHED caf=E9
--x
Content-Type: message/rfc822

Subject: Forwarded
Content-Type: message/rfc822

Subject: Nested

FORWARDED approval
--x
Content-Type: application/octet-stream
Content-Disposition: attachment; filename=decision.docx
Content-Transfer-Encoding: base64

` + base64.StdEncoding.EncodeToString(zipBytes) + `
--x
Content-Type: text/csv
Content-Disposition: attachment; filename=report.csv

Owner,Status
Ali,Approved
--x
Content-Type: application/zip
Content-Disposition: attachment; filename=a.zip

skip
--x
Content-Type: application/pdf
Content-Disposition: attachment; filename=b.pdf

skip
--x--
`
	got, parts := readParts(t, fixture(t, "report.eml", []byte(mailText)))
	if parts["attachment minutes.txt"] != "ATTACHED café" || parts["attachment decision.docx"] != "Attached decision" ||
		parts["forwarded message forwarded message body"] != "FORWARDED approval" ||
		got.Warning != "2 attachments not read: a.zip, b.pdf" {
		t.Fatalf("parts=%#v warning=%q", parts, got.Warning)
	}
	if !slices.ContainsFunc(got.Parts, func(p Part) bool {
		return p.Locator == "attachment report.csv sheet CSV" && reflect.DeepEqual(p.Rows, [][]string{{"Owner", "Status"}, {"Ali", "Approved"}})
	}) {
		t.Fatalf("CSV attachment: %#v", got.Parts)
	}
}

func TestLegacyEncodingsInTextAndCSV(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		enc        encoding.Encoding
	}{
		{"windows-1256", "أحمد يتابع المشروع", charmap.Windows1256},
		{"windows-1252", "“Café déjà vu” – coût €", charmap.Windows1252},
		{"utf16le", "المشروع and café", textunicode.UTF16(textunicode.LittleEndian, textunicode.UseBOM)},
		{"utf16be", "المشروع and café", textunicode.UTF16(textunicode.BigEndian, textunicode.UseBOM)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, ext := range []string{".txt", ".csv"} {
				source := tc.text
				if ext == ".csv" {
					source = "Owner,Description\nAli," + source + "\n"
				}
				data, err := tc.enc.NewEncoder().Bytes([]byte(source))
				if err != nil {
					t.Fatal(err)
				}
				out, err := extractText(t.Context(), bytes.NewReader(data), ext)
				if err != nil || len(out.Parts) != 1 {
					t.Fatal(out, err)
				}
				if ext == ".txt" && out.Parts[0].Text != source || ext == ".csv" &&
					!reflect.DeepEqual(out.Parts[0].Rows, [][]string{{"Owner", "Description"}, {"Ali", tc.text}}) {
					t.Fatalf("%s: %#v", ext, out)
				}
			}
		})
	}
}

func TestCustomNumberFormatSections(t *testing.T) {
	styles := sheetStyles{formats: [][]numberFormat{
		parseFormats(`[>=1]0.0%;[<0]0.00%;0`),
		parseFormats(`0.0"% literal;";0.00%`),
		parseFormats(`[h]:mm:ss`),
	}}
	for _, tc := range []struct{ raw, style, want string }{
		{"1.125", "0", "112.5%"}, {"-0.125", "0", "-12.50%"}, {"0.5", "0", "0.5"},
		{"2", "1", "2"}, {"-0.2", "1", "-20.00%"}, {"1.5", "2", "PT36H0M0S"},
	} {
		if got := styles.format(tc.raw, tc.style); got != tc.want {
			t.Errorf("%v: got %q", tc, got)
		}
	}
}
