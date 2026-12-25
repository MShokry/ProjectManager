package extract

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/charmap"
	textunicode "golang.org/x/text/encoding/unicode"
)

func extractText(ctx context.Context, f io.Reader, ext string) (Result, error) {
	raw, err := readBounded(ctx, f, maxText)
	if err != nil {
		return Result{}, err
	}
	if ext == ".eml" {
		return mail(ctx, raw)
	}
	if bytes.HasPrefix(raw, []byte("%PDF-")) || bytes.HasPrefix(raw, []byte("PK\x03\x04")) {
		return Result{}, errors.New("binary file has a text extension")
	}
	if ext == ".html" || ext == ".htm" {
		encoding, _, certain := charset.DetermineEncoding(raw, "")
		if certain {
			s, err := encoding.NewDecoder().Bytes(raw)
			if err != nil {
				return Result{}, err
			}
			return htmlParts(ctx, string(s))
		}
	}
	text, err := decodeText(raw)
	if err != nil {
		return Result{}, err
	}
	switch ext {
	case ".md":
		return markdown(ctx, text)
	case ".html", ".htm":
		return htmlParts(ctx, text)
	case ".csv":
		return csvParts(ctx, text)
	}
	return Result{Parts: []Part{{Locator: "part 1", Text: text}}}, nil
}

func decodeText(raw []byte) (string, error) {
	if bytes.HasPrefix(raw, []byte("\xef\xbb\xbf")) {
		raw = raw[3:]
	}
	var text string
	switch {
	case bytes.HasPrefix(raw, []byte("\xff\xfe")), bytes.HasPrefix(raw, []byte("\xfe\xff")):
		b, err := textunicode.UTF16(textunicode.LittleEndian, textunicode.ExpectBOM).NewDecoder().Bytes(raw)
		if err != nil {
			return "", err
		}
		text = string(b)
	case utf8.Valid(raw):
		text = string(raw)
	default:
		arabic, err := charmap.Windows1256.NewDecoder().Bytes(raw)
		if err != nil {
			return "", err
		}
		// Adjacent Arabic letters distinguish common Arabic legacy text from
		// isolated accented letters in Windows-1252 content.
		run, longest := 0, 0
		for _, r := range string(arabic) {
			if isArabicLetter(r) {
				run++
				longest = max(run, longest)
			} else {
				run = 0
			}
		}
		if longest >= 2 {
			text = string(arabic)
		} else {
			b, err := charmap.Windows1252.NewDecoder().Bytes(raw)
			if err != nil {
				return "", err
			}
			text = string(b)
		}
	}
	var bad int
	for _, r := range text {
		if r == 0 {
			return "", errors.New("binary data in text file")
		}
		if unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' && r != '\f' {
			bad++
		}
	}
	if bad > 0 && bad*20 > len(text) {
		return "", errors.New("too many control characters in text file")
	}
	return strings.TrimPrefix(text, "\ufeff"), nil
}

func isArabicLetter(r rune) bool { return unicode.IsLetter(r) && unicode.Is(unicode.Arabic, r) }

type sectionBuilder struct {
	parts   []Part
	heading string
	body    strings.Builder
}

func (b *sectionBuilder) headingStart(title string) {
	b.flush()
	b.heading = strings.TrimSpace(title)
}

func (b *sectionBuilder) flush() {
	text := strings.TrimSpace(b.body.String())
	if text != "" || b.heading != "" {
		locator := fmt.Sprintf("part %d", len(b.parts)+1)
		if b.heading != "" {
			locator = "heading " + b.heading
		}
		b.parts = append(b.parts, Part{Locator: locator, Heading: b.heading, Text: text})
	}
	b.body.Reset()
}

func markdown(ctx context.Context, text string) (Result, error) {
	var b sectionBuilder
	var fence byte
	var fenceLen int
	for len(text) > 0 {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		line, rest, _ := strings.Cut(text, "\n")
		text = rest
		t := strings.TrimSpace(line)
		if len(t) >= 3 && (t[0] == '`' || t[0] == '~') {
			n := len(t) - len(strings.TrimLeft(t, string(t[0])))
			if fence == 0 && n >= 3 {
				fence, fenceLen = t[0], n
			} else if fence == t[0] && n >= fenceLen && strings.TrimSpace(t[n:]) == "" {
				fence = 0
			}
		}
		if fence == 0 {
			n := len(t) - len(strings.TrimLeft(t, "#"))
			if n >= 1 && n <= 6 && n < len(t) && (t[n] == ' ' || t[n] == '\t') {
				b.headingStart(strings.TrimSpace(strings.TrimRight(strings.TrimSpace(t[n:]), "#")))
				if len(b.parts) > 100000 {
					return Result{}, errors.New("too many Markdown sections")
				}
				continue
			}
		}
		b.body.WriteString(line)
		b.body.WriteByte('\n')
	}
	b.flush()
	return Result{Parts: b.parts}, nil
}

func htmlParts(ctx context.Context, text string) (Result, error) {
	z := html.NewTokenizer(contextReader{ctx, strings.NewReader(text)})
	z.SetMaxBuf(maxText)
	var b sectionBuilder
	var title strings.Builder
	var headingTag, ignored string
	var inHead bool
	var templateDepth int
	separator := func(s string) {
		if headingTag != "" {
			title.WriteString(s)
		} else if b.body.Len() > 0 {
			b.body.WriteString(s)
		}
	}
	for {
		token := z.Next()
		switch token {
		case html.ErrorToken:
			if z.Err() != io.EOF {
				return Result{}, z.Err()
			}
			if headingTag != "" {
				b.headingStart(title.String())
			}
			b.flush()
			return Result{Parts: b.parts}, nil
		case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
			tag, _ := z.TagName()
			name := string(tag)
			closing := token == html.EndTagToken
			if ignored != "" {
				if closing && ignored == name {
					ignored = ""
				}
				continue
			}
			if name == "template" {
				if closing {
					templateDepth = max(0, templateDepth-1)
				} else if token == html.StartTagToken {
					templateDepth++
				}
				continue
			}
			if templateDepth > 0 {
				continue
			}
			if name == "head" {
				inHead = !closing && token == html.StartTagToken
				continue
			}
			if inHead {
				switch name {
				case "base", "basefont", "bgsound", "link", "meta":
					continue
				case "title", "script", "style", "noframes", "noscript":
					if token == html.StartTagToken {
						ignored = name
					}
					continue
				default:
					if closing {
						continue
					}
					inHead = false
				}
			}
			switch name {
			case "script", "style":
				// A self-closing flag on an HTML raw-text element is ignored.
				if !closing {
					ignored = name
				}
			case "h1", "h2", "h3", "h4", "h5", "h6":
				if headingTag != "" && (!closing || headingTag == name) {
					b.headingStart(title.String())
					headingTag = ""
				}
				if token == html.StartTagToken {
					headingTag = name
					title.Reset()
				}
			case "br":
				separator("\n")
			case "address", "article", "aside", "blockquote", "caption", "center", "dd", "details",
				"dialog", "dir", "div", "dl", "dt", "fieldset", "figcaption", "figure", "footer",
				"form", "header", "hgroup", "hr", "legend", "li", "main", "menu", "nav", "ol",
				"p", "pre", "section", "summary", "table", "tbody", "thead", "tfoot", "tr", "ul":
				separator("\n\n")
			case "td", "th":
				separator("\t")
			}
		case html.TextToken:
			if ignored != "" || templateDepth > 0 {
				continue
			}
			value := z.Text()
			if inHead {
				if strings.TrimSpace(string(value)) == "" {
					continue
				}
				inHead = false
			}
			if headingTag != "" {
				title.Write(value)
			} else {
				b.body.Write(value)
			}
		}
		if len(b.parts) > 100000 || b.body.Len() > maxText || title.Len() > maxText {
			return Result{}, errors.New("HTML content exceeds extraction limits")
		}
	}
}

func csvParts(ctx context.Context, text string) (Result, error) {
	r := csv.NewReader(contextReader{ctx, strings.NewReader(text)})
	r.FieldsPerRecord = -1
	sheet := Part{Locator: "sheet CSV"}
	total := 0
	offset, physicalLine := 0, 1
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Result{}, err
		}
		total += len(row) + 1
		if total > 1_500_000 {
			return Result{}, errors.New("CSV has too many cells")
		}
		first, _ := r.FieldPos(0)
		end := int(r.InputOffset())
		consumed := text[offset:end]
		physicalLine += strings.Count(consumed, "\n")
		last := physicalLine
		if strings.HasSuffix(consumed, "\n") {
			last--
		}
		offset = end
		sheet.Rows = append(sheet.Rows, row)
		sheet.RowLines = append(sheet.RowLines, LineRange{First: first, Last: last})
	}
	return Result{Parts: []Part{sheet}}, nil
}

func jsonMeta(fields map[string]string) json.RawMessage {
	meta, _ := json.Marshal(fields)
	return meta
}
