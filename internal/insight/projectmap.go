package insight

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"projectmanager/internal/core"
)

const mapLimit = 1500

// MapLine is one line of the project map; Ref is "" when the line cannot be cited.
type MapLine struct{ Ref, Text string }

// ProjectMap tells the agent where to look: our party, the documents by type,
// the key terms and the next contract dates. At most 1,500 characters.
func ProjectMap(project core.Project, records []core.Record, documents []core.Document, today string) (string, []MapLine) {
	var lines []MapLine
	add := func(ref, text string) {
		lines = append(lines, MapLine{ref, text})
	}
	if project.OurParty != "" {
		add("", "Our party: "+clip(project.OurParty, 80))
	}
	byType := map[string][]core.Document{}
	older := 0
	for _, d := range documents {
		if d.Status != "ready" && d.Status != "needs_ocr" {
			continue
		}
		if !d.Current && d.Revision != "" {
			older++
			continue
		}
		byType[d.Type] = append(byType[d.Type], d)
	}
	for _, typ := range core.DocumentTypes {
		docs := byType[typ]
		if len(docs) == 0 {
			continue
		}
		slices.SortStableFunc(docs, func(a, b core.Document) int { return strings.Compare(b.DocDate, a.DocDate) })
		name := func(d core.Document) string {
			s := clip(d.Title, 50)
			if d.DocDate != "" {
				s += " " + d.DocDate
			}
			if d.Revision != "" {
				s += " rev " + d.Revision
			}
			return s
		}
		if len(docs) > 3 {
			add("", fmt.Sprintf("%s: %d files, newest %s", typ, len(docs), name(docs[0])))
			continue
		}
		var names []string
		for _, d := range docs {
			names = append(names, name(d))
		}
		add("", typ+": "+strings.Join(names, "; "))
	}
	if older > 0 {
		add("", fmt.Sprintf("older revisions not listed: %d", older))
	}
	record := func(r core.Record, text string) {
		ref := fmt.Sprintf("r:%d", r.ID)
		add(ref, "["+ref+"] "+text)
	}
	for _, key := range []string{"price", "ld_amount", "ld_cap", "payment_days", "warranty_months", "notice_method"} {
		if t, ok := Term(records, key); ok {
			record(t, strings.TrimSpace(key+": "+clip(t.Title+" "+strings.TrimSpace(t.Value+" "+t.Unit+" "+t.Amount+" "+t.Currency), 100)))
		}
	}
	var next []core.Record
	for _, r := range records {
		if open(r) && Date(r) != "" && (r.Kind == "milestone" || r.Kind == "obligation" && (r.LosesRight || Date(r) <= shift(today, 30))) {
			next = append(next, r)
		}
	}
	slices.SortStableFunc(next, func(a, b core.Record) int { return strings.Compare(Date(a), Date(b)) })
	for _, r := range next[:min(8, len(next))] {
		text := r.Kind + " " + clip(r.Title, 70)
		if r.Baseline != "" {
			text += ", contract " + r.Baseline
		}
		if r.Due != "" {
			text += ", forecast " + r.Due
		}
		record(r, text)
	}
	var b strings.Builder
	kept := []MapLine{}
	size := 0
	for _, l := range lines {
		n := utf8.RuneCountInString(l.Text) + 1
		if size+n > mapLimit {
			continue
		}
		size += n
		kept = append(kept, l)
		b.WriteString(l.Text + "\n")
	}
	return b.String(), kept
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
