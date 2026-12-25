package calc

import (
	"math/big"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Value is one number as a text writes it. A number that is scaled by a word,
// bracketed like a negative amount, or cut out of a longer one must not be
// taken at face value.
type Value struct {
	Text      string   // digits without thousands separators
	Scale     *big.Rat // nil: no "million", "thousand" or the like follows
	Bracketed bool     // "(200,000)": negative in accounts
	Malformed bool     // part of something like "1,5" or "12.2.1"
	Unit      string   // time unit written after it: day business week month year hour
}

var (
	scaleWord   = regexp.MustCompile(`^(?:\s*(?i:(millions?|mn|thousands?|billions?|bn)\b|(مليون|ملايين|ألف|الف|آلاف|الاف|مليار|مليارات))|([MKk])(?:$|[^\p{L}\d]))`)
	unitEnglish = regexp.MustCompile(`(?i)^[\s\-)\]]*(?:\([^)]{0,30}\)\s*)?(?:(calendar)\s+|(business|working)\s+)?(days?|weeks?|months?|years?|hours?)\b`)
	unitArabic  = regexp.MustCompile(`^[\s)\]]*(?:\([^)]{0,30}\)\s*)?(يوم[اًى]*|أيام|ايام|أسبوع[اًى]*|اسبوع[اًى]*|أسابيع|اسابيع|شهر[اًى]*|أشهر|اشهر|شهور|سنة|سنوات|عام[اًى]*|أعوام|ساعة|ساعات)(\s+عمل)?`)
	currencyEnd = regexp.MustCompile(`(?i)(?:\b(?:EGP|USD|SAR|AED|EUR|GBP|KWD|QAR|BHD|OMR|JOD|LE)|[$€£]|جنيه|ريال|دولار|درهم|دينار|يورو)\s*$`)
)

func scaleOf(word string) *big.Rat {
	switch w := strings.ToLower(word); {
	case strings.HasPrefix(w, "milliard"), strings.HasPrefix(w, "billion"), w == "bn", strings.HasPrefix(w, "مليار"):
		return big.NewRat(1_000_000_000, 1)
	case strings.HasPrefix(w, "million"), w == "mn", w == "m", w == "مليون", w == "ملايين":
		return big.NewRat(1_000_000, 1)
	}
	return big.NewRat(1000, 1)
}

func unitName(word, qualifier string) string {
	w := strings.ToLower(word)
	switch {
	case strings.HasPrefix(w, "day"), strings.HasPrefix(w, "يوم"), w == "أيام", w == "ايام":
		if qualifier != "" {
			return "business"
		}
		return "day"
	case strings.HasPrefix(w, "week"), strings.Contains(w, "سبوع"), strings.Contains(w, "سابيع"):
		return "week"
	case strings.HasPrefix(w, "month"), strings.HasPrefix(w, "شهر"), w == "أشهر", w == "اشهر", w == "شهور":
		return "month"
	case strings.HasPrefix(w, "hour"), strings.HasPrefix(w, "ساع"):
		return "hour"
	}
	return "year"
}

// Values reads every number of a text with what surrounds it.
func Values(text string) []Value {
	text = FoldDigits(text)
	digitAt := func(i int) bool { return i >= 0 && i < len(text) && unicode.IsDigit(rune(text[i])) }
	var out []Value
	for _, m := range numberPattern.FindAllStringIndex(text, -1) {
		start, end := m[0], m[1]
		raw := text[start:end]
		v := Value{Text: strings.ReplaceAll(raw, ",", "")}
		separator := func(i int) bool { return i >= 0 && i < len(text) && (text[i] == ',' || text[i] == '.') }
		v.Malformed = separator(start-1) && digitAt(start-2) || separator(end) && digitAt(end+1)
		rest := text[end:]
		if s := scaleWord.FindStringSubmatch(rest); s != nil {
			v.Scale = scaleOf(s[1] + s[2] + s[3])
		}
		if u := unitEnglish.FindStringSubmatch(rest); u != nil {
			v.Unit = unitName(u[3], u[2])
		} else if u := unitArabic.FindStringSubmatch(rest); u != nil {
			v.Unit = unitName(u[1], u[2])
		}
		before := strings.TrimRight(text[:start], " \t")
		if inside, ok := strings.CutSuffix(before, "("); ok && strings.HasPrefix(strings.TrimLeft(rest, " \t"), ")") {
			// "thirty (30) days" repeats a word; "(200,000)" and "EGP (500)" are negative.
			large := strings.Contains(raw, ",") || utf8.RuneCountInString(strings.SplitN(v.Text, ".", 2)[0]) >= 4
			v.Bracketed = large || currencyEnd.MatchString(inside)
		}
		out = append(out, v)
	}
	return out
}

// Plain reports whether the text states this exact number as a plain value: not
// scaled, not bracketed and not part of a longer one.
func Plain(text, value string) bool {
	want, err := Decimal(value)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(Values(text), func(v Value) bool {
		have, err := Decimal(v.Text)
		return err == nil && v.Scale == nil && !v.Bracketed && !v.Malformed && have.Cmp(want) == 0
	})
}

// Units lists the time units written after the number wherever the text has it.
func Units(text, value string) []string {
	want, err := Decimal(value)
	if err != nil {
		return nil
	}
	var out []string
	for _, v := range Values(text) {
		if have, err := Decimal(v.Text); err == nil && v.Unit != "" && have.Cmp(want) == 0 && !slices.Contains(out, v.Unit) {
			out = append(out, v.Unit)
		}
	}
	return out
}

var unitWords = map[string]*regexp.Regexp{
	"day":      regexp.MustCompile(`(?i)\bdays?\b|يوم|أيام|ايام`),
	"business": regexp.MustCompile(`(?i)\b(?:business|working)\s+days?\b|(?:أيام|ايام|يوم|يوما)\s+عمل`),
	"week":     regexp.MustCompile(`(?i)\bweek(?:s|ly)?\b|أسبوع|اسبوع|أسابيع|اسابيع`),
	"month":    regexp.MustCompile(`(?i)\bmonth(?:s|ly)?\b|شهر|أشهر|اشهر|شهور`),
	"year":     regexp.MustCompile(`(?i)\byears?\b|سنة|سنوات|أعوام`),
	"hour":     regexp.MustCompile(`(?i)\bhours?\b|ساعة|ساعات`),
}

// NamesUnit reports whether the text names the unit (day business week month year hour).
func NamesUnit(text, unit string) bool {
	re := unitWords[unit]
	return re != nil && re.MatchString(text)
}
