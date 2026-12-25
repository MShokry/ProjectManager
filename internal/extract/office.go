package extract

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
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
			if found || root != "" && start.Name.Local != root {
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
	return readParagraph(d, root, 0)
}

func readParagraph(d *xml.Decoder, root xml.StartElement, nesting int) (string, string, error) {
	if nesting >= 32 {
		return "", "", errors.New("office paragraphs are too deeply nested")
	}
	var b strings.Builder
	var style string
	err := visit(d, root, func(tag xml.StartElement) (bool, error) {
		switch {
		case isFallback(tag):
			return true, d.Skip()
		case tag.Name.Local == "p":
			nested, _, err := readParagraph(d, tag, nesting+1)
			if err != nil {
				return true, err
			}
			if nested != "" {
				if b.Len()+len(nested)+4 > maxText {
					return true, errors.New("office paragraph exceeds text limit")
				}
				if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n\n") {
					b.WriteString("\n\n")
				}
				b.WriteString(nested)
				b.WriteString("\n\n")
			}
			return true, nil
		case tag.Name.Local == "t":
			var value string
			if err := d.DecodeElement(&value, &tag); err != nil {
				return false, err
			}
			if b.Len()+len(value) > maxText {
				return false, errors.New("office paragraph exceeds text limit")
			}
			b.WriteString(value)
			return true, nil
		case tag.Name.Local == "tab":
			b.WriteByte('\t')
		case tag.Name.Local == "br" || tag.Name.Local == "cr":
			b.WriteByte('\n')
		case tag.Name.Local == "noBreakHyphen":
			b.WriteByte('-')
		case tag.Name.Local == "pStyle":
			style = attr(tag, "val")
		}
		return false, nil
	})
	return b.String(), style, err
}

func isFallback(tag xml.StartElement) bool {
	return tag.Name.Local == "Fallback" && (tag.Name.Space == "http://schemas.openxmlformats.org/markup-compatibility/2006" || tag.Name.Space == "mc")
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
			if isFallback(tag) {
				return true, d.Skip()
			}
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
	if err != nil {
		return Result{}, err
	}
	if err := wordExtras(a, &out); err != nil {
		return Result{}, err
	}
	return out, nil
}

func wordExtras(a *archive, out *Result) error {
	type extra struct{ kind, root string }
	extras := map[string]extra{}
	for _, spec := range []extra{{"footnote", "footnotes"}, {"endnote", "endnotes"}, {"comment", "comments"}} {
		file := "word/" + spec.root + ".xml"
		if a.files[file] != nil {
			extras[file] = spec
		}
	}
	for file := range a.files {
		if path.Dir(file) != "word" || path.Ext(file) != ".xml" {
			continue
		}
		for _, spec := range []extra{{"header", "hdr"}, {"footer", "ftr"}} {
			if strings.HasPrefix(path.Base(file), spec.kind) {
				extras[file] = spec
			}
		}
	}
	refs, err := relationships(a, "word/_rels/document.xml.rels")
	if err != nil {
		out.warn("Word relationships not fully read")
	}
	for _, rel := range refs {
		for _, spec := range []extra{{"header", "hdr"}, {"footer", "ftr"}, {"footnote", "footnotes"}, {"endnote", "endnotes"}, {"comment", "comments"}} {
			if path.Base(rel.kind) == spec.kind || path.Base(rel.kind) == spec.root {
				if rel.target == "" {
					out.warn("External Word " + spec.kind + " not read")
					continue
				}
				extras[rel.target] = spec
			}
		}
	}
	files := make([]string, 0, len(extras))
	for file := range extras {
		files = append(files, file)
	}
	sort.Strings(files)
	seen := map[[2]string]bool{}
	for _, file := range files {
		spec := extras[file]
		var parts []Part
		var size int
		err := a.parse(file, spec.root, func(d *xml.Decoder, root xml.StartElement) error {
			if spec.root == "hdr" || spec.root == "ftr" {
				text, err := paragraphs(d, root)
				name := strings.TrimSuffix(path.Base(file), ".xml")
				locator := spec.kind
				if suffix := strings.TrimPrefix(name, spec.kind); suffix != "" {
					locator += " " + suffix
				}
				key := [2]string{spec.kind, text}
				if text != "" && !seen[key] {
					seen[key] = true
					parts = append(parts, Part{Locator: locator, Text: text})
				}
				return err
			}
			return visit(d, root, func(tag xml.StartElement) (bool, error) {
				if isFallback(tag) {
					return true, d.Skip()
				}
				if tag.Name.Local != spec.kind {
					return false, nil
				}
				text, err := paragraphs(d, tag)
				size += len(text)
				if size > maxText || len(parts) >= 100000 {
					return true, errors.New("Word notes exceed extraction limits")
				}
				if text != "" {
					id := attr(tag, "id")
					if id == "" {
						id = strconv.Itoa(len(parts) + 1)
					}
					parts = append(parts, Part{Locator: spec.kind + " " + id, Text: text})
				}
				return true, err
			})
		})
		if err != nil {
			out.warn("Word part not read: " + file)
			continue
		}
		out.Parts = append(out.Parts, parts...)
		if err := checkResult(*out); err != nil {
			return err
		}
	}
	return nil
}

func paragraphs(d *xml.Decoder, root xml.StartElement) (string, error) {
	return inspectParagraphs(d, root, nil)
}

func inspectParagraphs(d *xml.Decoder, root xml.StartElement, inspect func(xml.StartElement)) (string, error) {
	var b strings.Builder
	err := visit(d, root, func(tag xml.StartElement) (bool, error) {
		if isFallback(tag) {
			return true, d.Skip()
		}
		if inspect != nil {
			inspect(tag)
		}
		if tag.Name.Local != "p" {
			return false, nil
		}
		text, _, err := paragraph(d, tag)
		text = strings.TrimSpace(text)
		if b.Len()+len(text)+2 > maxText {
			return true, errors.New("office text exceeds extraction limit")
		}
		if text != "" {
			if b.Len() > 0 {
				b.WriteString("\n\n")
			}
			b.WriteString(text)
		}
		return true, err
	})
	return b.String(), err
}

type officeRef struct{ id, name string }

func loadRefs(a *archive, file, root, element string, inspect func(xml.StartElement)) ([]officeRef, error) {
	var refs []officeRef
	err := a.parse(file, root, func(d *xml.Decoder, start xml.StartElement) error {
		return visit(d, start, func(tag xml.StartElement) (bool, error) {
			if inspect != nil {
				inspect(tag)
			}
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

type relationship struct {
	target, kind string
}

func relationships(a *archive, file string) (map[string]relationship, error) {
	result := map[string]relationship{}
	if a.files[file] == nil {
		return result, nil
	}
	err := a.parse(file, "Relationships", func(d *xml.Decoder, root xml.StartElement) error {
		return visit(d, root, func(tag xml.StartElement) (bool, error) {
			if tag.Name.Local != "Relationship" {
				return false, nil
			}
			id, target := attr(tag, "Id"), attr(tag, "Target")
			if _, exists := result[id]; id == "" || target == "" || exists || len(result) >= 30000 {
				return false, errors.New("invalid office relationships")
			}
			kind := attr(tag, "Type")
			if strings.EqualFold(attr(tag, "TargetMode"), "External") {
				result[id] = relationship{kind: kind}
				return false, nil
			}
			base := path.Dir(path.Dir(file))
			if strings.HasPrefix(target, "/") {
				base, target = "", strings.TrimPrefix(target, "/")
			}
			target = path.Join(base, target)
			if !validMember(target) {
				return false, errors.New("invalid office relationship target")
			}
			result[id] = relationship{target: target, kind: kind}
			return false, nil
		})
	})
	return result, err
}

func slides(a *archive) (Result, error) {
	refs, err := loadRefs(a, "ppt/presentation.xml", "presentation", "sldId", nil)
	if err != nil {
		return Result{}, err
	}
	targets, err := relationships(a, "ppt/_rels/presentation.xml.rels")
	if err != nil {
		return Result{}, err
	}
	out := Result{Pages: len(refs)}
	for i, ref := range refs {
		file := targets[ref.id].target
		p := Part{Locator: fmt.Sprintf("slide %d", i+1)}
		referenced := map[string]string{}
		err := a.parse(file, "sld", func(d *xml.Decoder, root xml.StartElement) error {
			text, err := inspectParagraphs(d, root, func(tag xml.StartElement) {
				switch tag.Name.Local {
				case "chart":
					referenced[attr(tag, "id")] = "chart"
				case "relIds":
					referenced[attr(tag, "dm")] = "SmartArt"
				}
			})
			p.Text = text
			p.Heading, _, _ = strings.Cut(text, "\n\n")
			return err
		})
		if err != nil {
			return Result{}, err
		}
		out.Parts = append(out.Parts, p)
		if err := slideExtras(a, file, p.Locator, referenced, &out); err != nil {
			return Result{}, err
		}
	}
	return out, nil
}

func slideExtras(a *archive, file, locator string, referenced map[string]string, out *Result) error {
	rels, err := relationships(a, path.Join(path.Dir(file), "_rels", path.Base(file)+".rels"))
	if err != nil {
		out.warn(locator + " relationships not fully read")
	}
	for _, kind := range []string{"chart", "SmartArt"} {
		for id, part := range referenced {
			if _, ok := rels[id]; !ok && part == kind {
				out.warn(locator + " " + kind + " relationship missing")
				break
			}
		}
	}
	ids := make([]string, 0, len(rels))
	for id := range rels {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	seen := map[[2]string]bool{}
	for _, id := range ids {
		rel := rels[id]
		var kind, root string
		switch {
		case path.Base(rel.kind) == "notesSlide" || strings.HasPrefix(rel.target, "ppt/notesSlides/"):
			kind, root = "notes", "notes"
		case path.Base(rel.kind) == "chartEx" || strings.HasPrefix(rel.target, "ppt/charts/chartEx"):
			out.warn(locator + " chart not read")
			continue
		case path.Base(rel.kind) == "chart" || strings.HasPrefix(rel.target, "ppt/charts/chart") || referenced[id] == "chart":
			kind, root = "chart", "chartSpace"
		case path.Base(rel.kind) == "diagramData" || strings.HasPrefix(rel.target, "ppt/diagrams/data") || referenced[id] == "SmartArt":
			kind, root = "SmartArt", "dataModel"
		case path.Base(rel.kind) == "diagramDrawing" || strings.HasPrefix(rel.target, "ppt/diagrams/drawing"):
			kind, root = "SmartArt", "drawing"
		default:
			continue
		}
		var text string
		err := a.parse(rel.target, root, func(d *xml.Decoder, tag xml.StartElement) error {
			if kind == "chart" {
				text, err = chartText(d, tag)
			} else {
				text, err = paragraphs(d, tag)
			}
			return err
		})
		if err != nil || text == "" && kind != "notes" {
			out.warn(locator + " " + kind + " not fully read")
		}
		key := [2]string{kind, text}
		if text != "" && !seen[key] {
			seen[key] = true
			out.Parts = append(out.Parts, Part{Locator: locator + " " + kind, Text: text})
			if err := checkResult(*out); err != nil {
				return err
			}
		}
	}
	return checkResult(*out)
}

// Chart labels may use DrawingML rich text or cached chart values.
func chartText(d *xml.Decoder, root xml.StartElement) (string, error) {
	var b strings.Builder
	var formulas, cached int
	err := visit(d, root, func(tag xml.StartElement) (bool, error) {
		var value string
		var err error
		switch tag.Name.Local {
		case "f":
			formulas++
		case "strCache", "numCache", "multiLvlStrCache":
			cached++
		case "p":
			value, _, err = paragraph(d, tag)
		case "t", "v":
			err = d.DecodeElement(&value, &tag)
		default:
			return false, nil
		}
		if b.Len()+len(value)+1 > maxText {
			return true, errors.New("chart text exceeds extraction limit")
		}
		if strings.TrimSpace(value) != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(value)
		}
		consumed := tag.Name.Local == "p" || tag.Name.Local == "t" || tag.Name.Local == "v"
		return consumed, err
	})
	if err == nil && formulas > cached {
		err = errors.New("chart references data without a cache")
	}
	return b.String(), err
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
	var date1904 bool
	refs, err := loadRefs(a, "xl/workbook.xml", "workbook", "sheet", func(tag xml.StartElement) {
		if tag.Name.Local == "workbookPr" {
			value := attr(tag, "date1904")
			date1904 = value == "1" || value == "true"
		}
	})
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
	styles, err := loadSheetStyles(a, date1904)
	if err != nil {
		return Result{}, err
	}
	out := Result{}
	var skipped []string
	var cells, bodyBytes, missingValues int
	for _, ref := range refs {
		p := Part{Locator: "sheet " + ref.name, Heading: ref.name}
		rel := targets[ref.id]
		if rel.kind != "" && path.Base(rel.kind) != "worksheet" || strings.HasPrefix(rel.target, "xl/chartsheets/") {
			skipped = append(skipped, ref.name)
			continue
		}
		worksheet := false
		err := a.parse(rel.target, "", func(d *xml.Decoder, root xml.StartElement) error {
			switch root.Name.Local {
			case "chartsheet", "dialogsheet", "macrosheet", "intlMacrosheet":
				return d.Skip()
			case "worksheet":
				worksheet = true
			default:
				return fmt.Errorf("unexpected spreadsheet root %s", root.Name.Local)
			}
			return visit(d, root, func(tag xml.StartElement) (bool, error) {
				if tag.Name.Local != "row" {
					return false, nil
				}
				row, err := readRow(d, tag, table, styles, &missingValues)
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
		if worksheet {
			out.Pages++
			out.Parts = append(out.Parts, p)
		} else {
			skipped = append(skipped, ref.name)
		}
	}
	if missingValues > 0 {
		if missingValues == 1 {
			out.warn("1 formula has no saved value")
		} else {
			out.warn(fmt.Sprintf("%d formulas have no saved value", missingValues))
		}
	}
	if len(skipped) > 0 {
		out.warn(fmt.Sprintf("%d non-worksheet sheets not read: %s", len(skipped), strings.Join(skipped, ", ")))
	}
	return out, nil
}

func readRow(d *xml.Decoder, root xml.StartElement, table []string, styles sheetStyles, missingValues *int) ([]string, error) {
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
		var formula, cached bool
		err := visit(d, tag, func(inner xml.StartElement) (bool, error) {
			switch inner.Name.Local {
			case "f":
				formula = true
				return true, d.Skip()
			case "v":
				cached = true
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
		kind := attr(tag, "t")
		switch {
		case formula && (!cached || value == "" && kind != "str"):
			(*missingValues)++
		case value == "" && kind != "inlineStr":
			// An empty, styled cell has no text or shared-string index.
		case kind == "s":
			index, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || index < 0 || index >= len(table) {
				return true, errors.New("invalid shared-string index")
			}
			value = table[index]
		case kind == "b":
			if value == "1" {
				value = "TRUE"
			} else if value == "0" {
				value = "FALSE"
			}
		case kind == "" || kind == "n":
			value = styles.format(value, attr(tag, "s"))
		}
		for len(row) < col {
			row = append(row, "")
		}
		row = append(row, value)
		return true, nil
	})
	return row, err
}
