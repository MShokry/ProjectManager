package mail

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"projectmanager/internal/calc"
)

var (
	months   = [...]string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}
	arMonths = [...]string{"يناير", "فبراير", "مارس", "أبريل", "مايو", "يونيو", "يوليو", "أغسطس", "سبتمبر", "أكتوبر", "نوفمبر", "ديسمبر"}

	isoDay     = regexp.MustCompile(`\b(\d{4})-(\d{2})-(\d{2})`)
	dayMonth   = regexp.MustCompile(`(\d{1,2})\s+([\p{L}]{3,})\.?,?\s+(\d{4})`)
	monthDay   = regexp.MustCompile(`([\p{L}]{3,})\.?\s+(\d{1,2}),?\s+(\d{4})`)
	numericDay = regexp.MustCompile(`\b(\d{1,2})/(\d{1,2})/(\d{4})\b`)
)

func month(name string) int {
	for i := range months {
		if strings.HasPrefix(strings.ToLower(name), months[i]) || name == arMonths[i] {
			return i + 1
		}
	}
	return 0
}

func ymd(y, m, d string) string {
	month, _ := strconv.Atoi(m)
	day, _ := strconv.Atoi(d)
	year, _ := strconv.Atoi(y)
	t := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	if month < 1 || day < 1 || t.Day() != day || int(t.Month()) != month {
		return ""
	}
	return t.Format(time.DateOnly)
}

// Day reads the day of a message from the date that the mail page showed. It
// returns "" rather than guess, for example between day/month and month/day.
func Day(shown string) string {
	s := calc.FoldDigits(shown)
	if m := isoDay.FindStringSubmatch(s); m != nil {
		return ymd(m[1], m[2], m[3])
	}
	if m := dayMonth.FindStringSubmatch(s); m != nil && month(m[2]) > 0 {
		return ymd(m[3], strconv.Itoa(month(m[2])), m[1])
	}
	if m := monthDay.FindStringSubmatch(s); m != nil && month(m[1]) > 0 {
		return ymd(m[3], strconv.Itoa(month(m[1])), m[2])
	}
	if m := numericDay.FindStringSubmatch(s); m != nil {
		a, _ := strconv.Atoi(m[1])
		b, _ := strconv.Atoi(m[2])
		switch {
		case a > 12 || a == b:
			return ymd(m[3], m[2], m[1])
		case b > 12:
			return ymd(m[3], m[1], m[2])
		}
	}
	return ""
}
