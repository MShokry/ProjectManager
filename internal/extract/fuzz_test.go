package extract

import (
	"archive/zip"
	"bytes"
	"testing"
)

func FuzzOfficeZIP(f *testing.F) {
	f.Add([]byte("PK\x03\x04"), uint8(0))
	for i, members := range []map[string]string{
		{"word/document.xml": "<document><body><p><t>First</t><p><t>Nested</t></p></p></body></document>"},
		{"xl/workbook.xml": "<workbook xmlns:r='r'><sheets><sheet name='Sheet1' r:id='s'/></sheets></workbook>",
			"xl/_rels/workbook.xml.rels": "<Relationships><Relationship Id='s' Target='worksheets/sheet1.xml'/></Relationships>",
			"xl/worksheets/sheet1.xml":   "<worksheet><sheetData><row><c r='A1'><f>2+2</f><v>4</v></c></row></sheetData></worksheet>"},
		{"ppt/presentation.xml": "<presentation xmlns:r='r'><sldId r:id='s'/></presentation>",
			"ppt/_rels/presentation.xml.rels": "<Relationships><Relationship Id='s' Target='slides/slide1.xml'/></Relationships>",
			"ppt/slides/slide1.xml":           "<sld><p><t>Slide title</t></p></sld>"},
	} {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for _, name := range []string{"word/document.xml", "xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/worksheets/sheet1.xml",
			"ppt/presentation.xml", "ppt/_rels/presentation.xml.rels", "ppt/slides/slide1.xml"} {
			body, ok := members[name]
			if !ok {
				continue
			}
			w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
			if err != nil {
				f.Fatal(err)
			}
			if _, err := w.Write([]byte(body)); err != nil {
				f.Fatal(err)
			}
		}
		if err := z.Close(); err != nil {
			f.Fatal(err)
		}
		f.Add(b.Bytes(), uint8(i))
	}
	f.Fuzz(func(t *testing.T, data []byte, format uint8) {
		if len(data) > 1<<20 {
			t.Skip()
		}
		exts := [...]string{".docx", ".xlsx", ".pptx"}
		out, err := office(t.Context(), bytes.NewReader(data), int64(len(data)), exts[int(format)%len(exts)])
		if err == nil {
			_ = checkResult(out)
		}
	})
}

func FuzzEML(f *testing.F) {
	f.Add([]byte("Subject: Plain\r\n\r\nMeeting notes"))
	f.Add([]byte("Subject: Nested\nContent-Type: multipart/mixed; boundary=x\n\n--x\nContent-Type: message/rfc822\n\nSubject: Forwarded\n\nMinutes\n--x\nContent-Type: text/plain\nContent-Disposition: attachment; filename=notes.txt\nContent-Transfer-Encoding: base64\n\nSGVsbG8=\n--x--\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			t.Skip()
		}
		_, _ = mail(t.Context(), data)
	})
}

func FuzzHTML(f *testing.F) {
	for _, seed := range []string{"<head><title>ignored</title><body><p>Budget", "<div>Owner</div>Ali<dl><dt>Due</dt><dd>May</dd></dl>",
		"<template><template><hr></template>hidden</template><h2>Visible</h2>", "<", "<h1><script/>body</script></h1>", "<script>"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data string) {
		if len(data) > 1<<20 {
			t.Skip()
		}
		_, _ = extractText(t.Context(), bytes.NewBufferString(data), ".html")
	})
}
