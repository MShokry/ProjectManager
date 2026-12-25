// Package docmeta classifies indexed documents and recognizes clause markers.
package docmeta

import (
	"encoding/json"
	"net/mail"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"projectmanager/internal/calc"
	"projectmanager/internal/core"
	"projectmanager/internal/textnorm"
)

var keywords = map[string][]string{
	"contract":       {"contract", "subcontract", "contracts", "agreement", "terms", "عقد", "اتفاقية"},
	"amendment":      {"amendment", "addendum", "variation order", "ملحق", "تعديل"},
	"scope":          {"scope", "sow", "specification", "requirements", "نطاق", "مواصفات", "كراسة الشروط"},
	"schedule":       {"schedule", "programme", "baseline", "جدول زمني", "برنامج", "start finish"},
	"budget":         {"budget", "cost", "boq", "bill of quantities", "ميزانية", "تكلفة", "مقايسة"},
	"minutes":        {"minutes", "mom", "progress meeting", "محضر", "اجتماع", "attendees"},
	"change":         {"change request", "change order", "cr", "co", "طلب تغيير", "أمر تغيير"},
	"risk_register":  {"risk", "risks", "probability", "impact", "مخاطر", "احتمال"},
	"payment":        {"invoice", "invoices", "payment certificate", "فاتورة", "فواتير", "مستخلص"},
	"report":         {"progress report", "status report", "monthly report", "تقرير"},
	"correspondence": {"letter", "letters", "correspondence", "notice", "خطاب", "إخطار"},
}

var marker = regexp.MustCompile(`(?i)^\s*(?:(?:clause|article|المادة|الماده|البند|بند)\s*[:(]?\s*([0-9]+(?:\.[0-9]+)*)|([0-9]+(?:\.[0-9]+)+)(?:[.):\s]|$)|([0-9]{1,3})[.)]\s+)`)

func Clause(s string) string {
	m := marker.FindStringSubmatch(calc.FoldDigits(strings.TrimLeft(strings.TrimSpace(s), "#*")))
	if len(m) == 0 {
		return ""
	}
	for _, s := range m[1:] {
		if s != "" {
			return s
		}
	}
	return ""
}

var (
	iso      = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}\b`)
	named    = regexp.MustCompile(`(?i)(?:^|[^\p{L}\d])(\d{1,2})\s+([\p{L}]+)\s*,?\s*(\d{4})(?:$|[^\d])`)
	revision = regexp.MustCompile(`(?i)(^|[^\p{L}\d])(?:rev(?:ision)?\.?\s*|v\s*|مراجعة\s*)(\d+)(?:$|[^\p{L}\d])`)
)

var arabicMonths = []string{"يناير", "فبراير", "مارس", "أبريل", "مايو", "يونيو", "يوليو", "أغسطس", "سبتمبر", "أكتوبر", "نوفمبر", "ديسمبر"}

// Date finds a single unambiguous calendar date in a short piece of text.
func datesIn(s string) map[string]bool {
	s = calc.FoldDigits(s)
	dates := map[string]bool{}
	for _, match := range iso.FindAllString(s, -1) {
		if _, err := time.Parse(time.DateOnly, match); err == nil {
			dates[match] = true
		}
	}
	for _, m := range named.FindAllStringSubmatch(s, -1) {
		for i, ar := range arabicMonths {
			month := time.Month(i + 1)
			word := textnorm.Normalize(m[2])
			if word != textnorm.Normalize(ar) && word != strings.ToLower(month.String()) && word != strings.ToLower(month.String()[:3]) && !(month == time.September && word == "sept") {
				continue
			}
			if d, err := time.Parse("2 January 2006", m[1]+" "+month.String()+" "+m[3]); err == nil {
				dates[d.Format(time.DateOnly)] = true
			}
		}
	}
	return dates
}

func Date(s string) string {
	dates := datesIn(s)
	if len(dates) == 1 {
		for date := range dates {
			return date
		}
	}
	return ""
}

func ContainsDate(s, date string) bool { return datesIn(s)[date] }

func Score(s string, terms []string) int {
	s = " " + textnorm.Normalize(s) + " "
	total := 0
	for _, term := range terms {
		if strings.Contains(s, " "+textnorm.Normalize(term)+" ") {
			total++
		}
	}
	return total
}

func Identify(f core.Document, chunks []core.Chunk) (meta core.DocumentMeta, series string) {
	base := strings.TrimSuffix(path.Base(f.RelPath), path.Ext(f.RelPath))
	name := calc.FoldDigits(base)
	folder := strings.NewReplacer("/", " ", "_", " ", "-", " ").Replace(path.Dir(f.RelPath)) // people sort files into folders by type
	headings := f.Title
	var contents strings.Builder
	for _, c := range chunks {
		if c.Heading != "" && !strings.Contains(headings, c.Heading) && len(headings) < 24000 {
			headings += "\n" + c.Heading
		}
		if contents.Len() < 12000 {
			contents.WriteString(c.Body)
			contents.WriteByte('\n')
		}
	}
	intro := []rune(contents.String())
	snippet := string(intro[:min(3000, len(intro))])
	meta.Type, meta.Current = "unknown", true
	if strings.EqualFold(f.Ext, ".eml") {
		meta.Type = "correspondence"
	} else {
		best := 2
		tied := false
		for typ, words := range keywords {
			score := 3*Score(name, words) + 2*Score(folder, words) + 2*Score(headings, words) + Score(snippet, words)
			if score == best {
				tied = true
			}
			if score > best {
				best, meta.Type, tied = score, typ, false
			}
		}
		if tied {
			meta.Type = "unknown"
		}
	}
	var mailMeta map[string]string
	_ = json.Unmarshal(f.Meta, &mailMeta)
	if t, err := mail.ParseDate(mailMeta["date"]); err == nil {
		meta.DocDate = t.Format(time.DateOnly)
	}
	if meta.DocDate == "" {
		meta.DocDate = Date(name)
	}
	if meta.DocDate == "" {
		lines := strings.Split(headings+"\n"+string(intro[:min(700, len(intro))]), "\n")
		// Inspect the title and the first lines, using date/signature cues on body lines.
		for i, line := range lines[:min(12, len(lines))] {
			if i == 0 || Score(line, []string{"signed", "dated", "date", "التاريخ", "تاريخ", "وقع"}) > 0 {
				if d := Date(line); d != "" {
					meta.DocDate = d
					break
				}
			}
		}
		if meta.DocDate == "" && len(chunks) > 0 {
			first, _, _ := strings.Cut(chunks[0].Body, "\n")
			if len([]rune(first)) <= 180 {
				meta.DocDate = Date(first)
			}
		}
	}
	for _, s := range []string{name, calc.FoldDigits(headings)} {
		if m := revision.FindStringSubmatch(s); len(m) > 0 {
			if n, err := strconv.Atoi(m[2]); err == nil {
				meta.Revision = strconv.Itoa(n)
				break
			}
		}
	}
	// Drop a file-list ordinal only when it precedes a title.
	stem := regexp.MustCompile(`^\d{1,3}\s+`).ReplaceAllString(name, "")
	// A new schedule replaces the old one. New minutes, logs or invoices do not:
	// each of them stays valid, so there the date is part of the name.
	switch meta.Type {
	case "schedule", "budget", "risk_register", "scope":
		stem = iso.ReplaceAllString(stem, " ")
		stem = named.ReplaceAllString(stem, " ")
	}
	stem = revision.ReplaceAllString(stem, " ")
	series = textnorm.Normalize(path.Dir(f.RelPath)) + "/" + textnorm.Normalize(stem)
	if strings.HasSuffix(series, "/") {
		series += textnorm.Normalize(base)
	}
	return
}
