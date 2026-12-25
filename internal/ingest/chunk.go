package ingest

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"projectmanager/internal/core"
	"projectmanager/internal/docmeta"
	"projectmanager/internal/extract"
)

const target = 1200
const overlap = 150

func trimRunes(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit])
}

func chunk(ctx context.Context, parts []extract.Part) ([]core.Chunk, error) {
	var out []core.Chunk
	var clause string
	for _, p := range parts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		locator, heading := trimRunes(p.Locator, 512), trimRunes(p.Heading, 512)
		if len(p.Rows) > 0 {
			out = appendRows(out, p, locator, heading)
			continue
		}
		body := strings.ReplaceAll(p.Text, "\r\n", "\n")
		if n := docmeta.Clause(heading); n != "" {
			clause = n
		}
		if clause == "" {
			clause = "intro"
		}
		var part strings.Builder
		flush := func() error {
			runes := []rune(strings.TrimSpace(part.String()))
			part.Reset()
			for start := 0; start < len(runes); {
				if err := ctx.Err(); err != nil {
					return err
				}
				end := findEnd(runes, start, target)
				text := strings.TrimSpace(string(runes[start:end]))
				if text != "" {
					out = append(out, core.Chunk{Locator: locator, Heading: heading, Clause: clause, Body: text})
				}
				if end == len(runes) {
					break
				}
				next := end
				if clause == "intro" {
					next = max(start+1, end-overlap)
					for next < end-3*overlap/4 && !unicode.IsSpace(runes[next-1]) {
						next++
					}
				}
				start = next
			}
			return nil
		}
		for line := range strings.SplitSeq(body, "\n") {
			if n := docmeta.Clause(line); n != "" {
				if err := flush(); err != nil {
					return nil, err
				}
				clause = n
			}
			part.WriteString(line)
			part.WriteByte('\n')
		}
		if err := flush(); err != nil {
			return nil, err
		}
		if strings.TrimSpace(body) == "" && heading != "" {
			out = append(out, core.Chunk{Locator: locator, Heading: heading, Clause: clause, Body: heading})
		}

	}
	return out, nil
}

func findEnd(s []rune, start, length int) int {
	end := min(start+length, len(s))
	if end == len(s) {
		return end
	}
	// Only prefer a soft boundary near the target, so short paragraphs do
	// not turn into a large number of overlapping chunks.
	floor := start + length*3/4
	for i := end; i > floor; i-- {
		if i >= 2 && s[i-1] == '\n' && s[i-2] == '\n' {
			return i
		}
	}
	for i := end; i > floor; i-- {
		if strings.ContainsRune(".!?؟؛。", s[i-1]) && unicode.IsSpace(s[i]) {
			return i
		}
	}
	for i := end; i > floor; i-- {
		if unicode.IsSpace(s[i-1]) {
			return i
		}
	}
	return end
}

func appendRows(out []core.Chunk, p extract.Part, locator, heading string) []core.Chunk {
	var first int
	for first < len(p.Rows) && len(p.Rows[first]) == 0 {
		first++
	}
	if first == len(p.Rows) {
		return out
	}
	rowText := func(row []string) string {
		return strings.TrimSpace(strings.Join(row, " | "))
	}
	headerText := rowText(p.Rows[first])
	header := trimRunes(headerText, target/2)
	var body strings.Builder
	rowLines := func(n int) extract.LineRange {
		if len(p.RowLines) == len(p.Rows) {
			return p.RowLines[n]
		}
		return extract.LineRange{First: n + 1, Last: n + 1}
	}
	headerLines := rowLines(first)
	start, last, count := headerLines.First, headerLines.Last, utf8.RuneCountInString(header)
	body.WriteString(header)
	flush := func() {
		if body.Len() == 0 {
			return
		}
		out = append(out, core.Chunk{Locator: fmt.Sprintf("%s, rows %d-%d", locator, start, last),
			Heading: heading, Body: body.String()})
		body.Reset()
		body.WriteString(header)
		count = utf8.RuneCountInString(header)
	}
	if header != headerText {
		// Index any header text beyond the portion repeated in each chunk.
		long := []rune(headerText)
		for pos := 0; pos < len(long); {
			end := findEnd(long, pos, target)
			out = append(out, core.Chunk{Locator: fmt.Sprintf("%s, rows %d-%d", locator, headerLines.First, headerLines.Last), Heading: heading, Body: string(long[pos:end])})
			pos = end
		}
	}
	for n := first + 1; n < len(p.Rows); n++ {
		row := []rune(rowText(p.Rows[n]))
		if len(row) == 0 {
			continue
		}
		if count+1+len(row) > target && last > headerLines.Last {
			flush()
			start = rowLines(n).First
		}
		for pos := 0; pos < len(row); {
			room := target - count - 1
			if room < 1 {
				flush()
				start = rowLines(n).First
				room = target - count - 1
			}
			end := findEnd(row, pos, room)
			if body.Len() > 0 {
				body.WriteByte('\n')
			}
			body.WriteString(string(row[pos:end]))
			count += 1 + end - pos
			last = rowLines(n).Last
			pos = end
			if pos < len(row) {
				flush()
				start = rowLines(n).First
			}
		}
	}
	flush()
	return out
}
