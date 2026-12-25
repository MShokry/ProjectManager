package extract

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
)

type archive struct {
	ctx   context.Context
	files map[string]*zip.File
	left  int64
}

// archiveReader caps the central-directory reads performed before archive/zip
// returns control. A forged count cannot make it allocate millions of entries.
type archiveReader struct {
	ctx            context.Context
	r              io.ReaderAt
	directoryBytes int
	opening        bool
}

func (r *archiveReader) ReadAt(p []byte, offset int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.opening {
		r.directoryBytes -= len(p)
		if r.directoryBytes < 0 {
			return 0, errors.New("office ZIP directory exceeds extraction limit")
		}
	}
	return r.r.ReadAt(p, offset)
}

func office(ctx context.Context, reader io.ReaderAt, size int64, ext string) (Result, error) {
	bounded := &archiveReader{ctx: ctx, r: reader, directoryBytes: 4 << 20, opening: true}
	z, err := zip.NewReader(bounded, size)
	bounded.opening = false
	if err != nil {
		return Result{}, err
	}
	if len(z.File) > 30000 {
		return Result{}, errors.New("office archive has too many entries")
	}
	a := &archive{ctx: ctx, files: make(map[string]*zip.File, len(z.File)), left: maxExpanded}
	var total uint64
	for _, f := range z.File {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		if f.UncompressedSize64 > maxExpanded-total {
			return Result{}, errors.New("office archive exceeds 200 MiB uncompressed")
		}
		total += f.UncompressedSize64
		name := strings.TrimSuffix(f.Name, "/")
		if !validMember(name) || a.files[name] != nil {
			return Result{}, errors.New("invalid or duplicate ZIP member")
		}
		a.files[name] = f
	}
	switch ext {
	case ".docx":
		return word(a)
	case ".pptx":
		return slides(a)
	default:
		return workbook(a)
	}
}

func validMember(name string) bool {
	return name != "." && name != ".." && name != "" && path.Clean(name) == name &&
		!strings.HasPrefix(name, "/") && !strings.HasPrefix(name, "../") && !strings.ContainsAny(name, "\\:\x00")
}

type xmlBudget struct {
	r    io.Reader
	left *int64
}

func (r xmlBudget) Read(p []byte) (int, error) {
	if *r.left < 0 {
		return 0, errors.New("office archive exceeds XML expansion limit")
	}
	n, err := r.r.Read(p[:min(int64(len(p)), *r.left+1)])
	*r.left -= int64(n)
	if *r.left < 0 {
		return 0, errors.New("office archive exceeds XML expansion limit")
	}
	return n, err
}

func (a *archive) parse(name, root string, parse func(*xml.Decoder, xml.StartElement) error) error {
	f := a.files[name]
	if f == nil {
		return fmt.Errorf("office archive has no %s", name)
	}
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	// Bound the inflation of each member as well as the sum of members used.
	member := int64(f.UncompressedSize64)
	reader := xmlBudget{r: xmlBudget{r: contextReader{a.ctx, r}, left: &member}, left: &a.left}
	d := xml.NewDecoder(reader)
	found := false
	for {
		token, err := d.Token()
		if err == io.EOF && found {
			return nil
		}
		if err != nil {
			return err
		}
		if start, ok := token.(xml.StartElement); ok {
			if found || start.Name.Local != root {
				return fmt.Errorf("unexpected XML root in %s", name)
			}
			found = true
			if err := parse(d, start); err != nil {
				return err
			}
		}
	}
}

func attr(s xml.StartElement, key string) string {
	for _, a := range s.Attr {
		if a.Name.Local == key {
			return a.Value
		}
	}
	return ""
}

// visit traverses element content. Handlers may consume a subtree with
// DecodeElement or another visit and report whether they consumed it.
func visit(d *xml.Decoder, root xml.StartElement, fn func(xml.StartElement) (bool, error)) error {
	depth := 1
	for depth > 0 {
		t, err := d.Token()
		if err != nil {
			return err
		}
		switch tag := t.(type) {
		case xml.StartElement:
			consumed, err := fn(tag)
			if err != nil {
				return err
			}
			if !consumed {
				depth++
			}
		case xml.EndElement:
			depth--
		}
		if depth > 128 {
			return fmt.Errorf("office XML is too deeply nested under %s", root.Name.Local)
		}
	}
	return nil
}

func paragraph(d *xml.Decoder, root xml.StartElement) (string, string, error) {
	var b strings.Builder
	var style string
	err := visit(d, root, func(tag xml.StartElement) (bool, error) {
		switch tag.Name.Local {
		case "t":
			var value string
			if err := d.DecodeElement(&value, &tag); err != nil {
				return false, err
			}
			if b.Len()+len(value) > maxText {
				return false, errors.New("office paragraph exceeds text limit")
			}
			b.WriteString(value)
			return true, nil
		case "tab":
			b.WriteByte('\t')
		case "br", "cr":
			b.WriteByte('\n')
		case "pStyle":
			style = attr(tag, "val")
		}
		return false, nil
	})
	return b.String(), style, err
}

func word(a *archive) (Result, error) {
	out := Result{}
	var b strings.Builder
	var heading string
	size := 0
	flush := func() {
		if b.Len() != 0 || heading != "" {
			out.Parts = append(out.Parts, Part{Locator: fmt.Sprintf("part %d", len(out.Parts)+1), Heading: heading, Text: b.String()})
			b.Reset()
		}
	}
	err := a.parse("word/document.xml", "document", func(d *xml.Decoder, root xml.StartElement) error {
		return visit(d, root, func(tag xml.StartElement) (bool, error) {
			if tag.Name.Local != "p" {
				return false, nil
			}
			s, style, err := paragraph(d, tag)
			if err != nil {
				return true, err
			}
			s = strings.TrimSpace(s)
			if s == "" {
				return true, nil
			}
			size += len(s) + 2
			if size > maxText || len(out.Parts) > 100000 {
				return true, errors.New("Word text exceeds extraction limits")
			}
			style = strings.ToLower(style)
			if strings.HasPrefix(style, "heading") || style == "title" {
				flush()
				heading = s
			}
			if b.Len() > 0 {
				b.WriteString("\n\n")
			}
			b.WriteString(s)
			return true, nil
		})
	})
	flush()
	return out, err
}

type officeRef struct{ id, name string }

func loadRefs(a *archive, file, root, element string) ([]officeRef, error) {
	var refs []officeRef
	err := a.parse(file, root, func(d *xml.Decoder, start xml.StartElement) error {
		return visit(d, start, func(tag xml.StartElement) (bool, error) {
			if tag.Name.Local != element {
				return false, nil
			}
			var id string
			for _, a := range tag.Attr {
				if a.Name.Local == "id" && a.Name.Space != "" {
					id = a.Value
				}
			}
			if id == "" {
				return false, errors.New("missing office relationship reference")
			}
			refs = append(refs, officeRef{id, attr(tag, "name")})
			if len(refs) > maxPages {
				return false, errors.New("too many office sections")
			}
			return false, nil
		})
	})
	return refs, err
}

func relationships(a *archive, file string) (map[string]string, error) {
	result := map[string]string{}
	if a.files[file] == nil {
		return result, nil
	}
	err := a.parse(file, "Relationships", func(d *xml.Decoder, root xml.StartElement) error {
		return visit(d, root, func(tag xml.StartElement) (bool, error) {
			if tag.Name.Local != "Relationship" || attr(tag, "TargetMode") == "External" {
				return false, nil
			}
			id, target := attr(tag, "Id"), attr(tag, "Target")
			if id == "" || target == "" || result[id] != "" || len(result) >= 30000 {
				return false, errors.New("invalid office relationships")
			}
			base := path.Dir(path.Dir(file))
			if strings.HasPrefix(target, "/") {
				base, target = "", strings.TrimPrefix(target, "/")
			}
			target = path.Join(base, target)
			if !validMember(target) {
				return false, errors.New("invalid office relationship target")
			}
			result[id] = target
			return false, nil
		})
	})
	return result, err
}

func slides(a *archive) (Result, error) {
	refs, err := loadRefs(a, "ppt/presentation.xml", "presentation", "sldId")
	if err != nil {
		return Result{}, err
	}
	targets, err := relationships(a, "ppt/_rels/presentation.xml.rels")
	if err != nil {
		return Result{}, err
	}
	out := Result{Pages: len(refs)}
	for i, ref := range refs {
		var b strings.Builder
		p := Part{Locator: fmt.Sprintf("slide %d", i+1)}
		err := a.parse(targets[ref.id], "sld", func(d *xml.Decoder, root xml.StartElement) error {
			return visit(d, root, func(tag xml.StartElement) (bool, error) {
				if tag.Name.Local != "p" {
					return false, nil
				}
				s, _, err := paragraph(d, tag)
				s = strings.TrimSpace(s)
				if s != "" {
					if p.Heading == "" {
						p.Heading = s
					}
					if b.Len()+len(s)+2 > maxText {
						return true, errors.New("slide text exceeds extraction limit")
					}
					if b.Len() > 0 {
						b.WriteString("\n\n")
					}
					b.WriteString(s)
				}
				return true, err
			})
		})
		if err != nil {
			return Result{}, err
		}
		p.Text = b.String()
		out.Parts = append(out.Parts, p)
		if err := checkResult(out); err != nil {
			return Result{}, err
		}
	}
	return out, nil
}

func sharedStrings(a *archive) ([]string, error) {
	var stringsTable []string
	if a.files["xl/sharedStrings.xml"] == nil {
		return stringsTable, nil
	}
	bytes := 0
	err := a.parse("xl/sharedStrings.xml", "sst", func(d *xml.Decoder, root xml.StartElement) error {
		return visit(d, root, func(tag xml.StartElement) (bool, error) {
			if tag.Name.Local != "si" {
				return false, nil
			}
			s, _, err := paragraph(d, tag)
			bytes += len(s)
			stringsTable = append(stringsTable, s)
			if bytes > maxText || len(stringsTable) > 1_000_000 {
				return true, errors.New("spreadsheet shared strings exceed extraction limit")
			}
			return true, err
		})
	})
	return stringsTable, err
}

func workbook(a *archive) (Result, error) {
	refs, err := loadRefs(a, "xl/workbook.xml", "workbook", "sheet")
	if err != nil {
		return Result{}, err
	}
	targets, err := relationships(a, "xl/_rels/workbook.xml.rels")
	if err != nil {
		return Result{}, err
	}
	table, err := sharedStrings(a)
	if err != nil {
		return Result{}, err
	}
	out := Result{Pages: len(refs)}
	var cells, bodyBytes int
	for _, ref := range refs {
		p := Part{Locator: "sheet " + ref.name, Heading: ref.name}
		err := a.parse(targets[ref.id], "worksheet", func(d *xml.Decoder, root xml.StartElement) error {
			return visit(d, root, func(tag xml.StartElement) (bool, error) {
				if tag.Name.Local != "row" {
					return false, nil
				}
				row, err := readRow(d, tag, table)
				if err != nil {
					return true, err
				}
				if len(row) == 0 {
					return true, nil
				}
				number := len(p.Rows) + 1
				if spec := attr(tag, "r"); spec != "" {
					number, err = strconv.Atoi(spec)
					if err != nil || number < len(p.Rows)+1 || number > 1_048_576 {
						return true, errors.New("invalid spreadsheet row number")
					}
				}
				cells += len(row) + number - len(p.Rows)
				for _, cell := range row {
					bodyBytes += len(cell)
				}
				if cells > 1_500_000 || bodyBytes > maxText {
					return true, errors.New("spreadsheet cells exceed extraction limits")
				}
				for len(p.Rows)+1 < number {
					p.Rows = append(p.Rows, nil)
				}
				p.Rows = append(p.Rows, row)
				return true, nil
			})
		})
		if err != nil {
			return Result{}, err
		}
		out.Parts = append(out.Parts, p)
	}
	return out, nil
}

func readRow(d *xml.Decoder, root xml.StartElement, table []string) ([]string, error) {
	var row []string
	err := visit(d, root, func(tag xml.StartElement) (bool, error) {
		if tag.Name.Local != "c" {
			return false, nil
		}
		col := len(row)
		if ref := attr(tag, "r"); ref != "" {
			n := 0
			for _, c := range ref {
				if c < 'A' || c > 'Z' {
					break
				}
				n = 26*n + int(c-'A'+1)
				if n > 16384 {
					return false, errors.New("invalid spreadsheet column")
				}
			}
			col = n - 1
		}
		if col < len(row) || col >= 16384 {
			return false, errors.New("invalid spreadsheet cell ordering")
		}
		var value string
		err := visit(d, tag, func(inner xml.StartElement) (bool, error) {
			switch inner.Name.Local {
			case "v":
				return true, d.DecodeElement(&value, &inner)
			case "is":
				s, _, err := paragraph(d, inner)
				value = s
				return true, err
			}
			return false, nil
		})
		if err != nil {
			return true, err
		}
		switch attr(tag, "t") {
		case "s":
			index, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || index < 0 || index >= len(table) {
				return true, errors.New("invalid shared-string index")
			}
			value = table[index]
		case "b":
			if value == "1" {
				value = "TRUE"
			} else if value == "0" {
				value = "FALSE"
			}
		}
		for len(row) < col {
			row = append(row, "")
		}
		row = append(row, value)
		return true, nil
	})
	return row, err
}
