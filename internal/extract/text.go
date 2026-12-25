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
		b.body.Reset()
	}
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
	for {
		switch z.Next() {
		case html.ErrorToken:
			if z.Err() != io.EOF {
				return Result{}, z.Err()
			}
			if headingTag != "" {
				b.headingStart(title.String())
			}
			b.flush()
			return Result{Parts: b.parts}, nil
		case html.StartTagToken, html.SelfClosingTagToken:
			tag, _ := z.TagName()
			name := string(tag)
			if ignored != "" {
				continue
			}
			switch name {
			case "script", "style", "head", "template":
				if z.Raw()[len(z.Raw())-2] != '/' {
					ignored = name
				}
			case "h1", "h2", "h3", "h4", "h5", "h6":
				if headingTag != "" {
					b.headingStart(title.String())
				}
				headingTag = name
				title.Reset()
			case "br":
				b.body.WriteByte('\n')
			case "p", "div", "li", "section", "tr", "blockquote", "pre":
				if headingTag == "" && b.body.Len() > 0 {
					b.body.WriteString("\n\n")
				}
			case "td", "th":
				if b.body.Len() > 0 {
					b.body.WriteByte('\t')
				}
			}
		case html.EndTagToken:
			tag, _ := z.TagName()
			if ignored == string(tag) {
				ignored = ""
			}
			if headingTag == string(tag) {
				b.headingStart(title.String())
				headingTag = ""
			}
		case html.TextToken:
			if ignored != "" {
				continue
			}
			if headingTag != "" {
				title.Write(z.Text())
			} else {
				b.body.Write(z.Text())
			}
		}
		if len(b.parts) > 100000 || b.body.Len() > maxText {
			return Result{}, errors.New("HTML content exceeds extraction limits")
		}
	}
}

func csvParts(ctx context.Context, text string) (Result, error) {
	r := csv.NewReader(contextReader{ctx, strings.NewReader(text)})
	r.FieldsPerRecord = -1
	sheet := Part{Locator: "sheet CSV"}
	total := 0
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
		sheet.Rows = append(sheet.Rows, row)
	}
	return Result{Parts: []Part{sheet}}, nil
}

func jsonMeta(fields map[string]string) json.RawMessage {
	meta, _ := json.Marshal(fields)
	return meta
}
