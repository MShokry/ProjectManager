package store

// Checks of section 2.4 and 2.6: a value that the quoted text does not clearly
// give gets a warning, so that "Accept all without a warning" skips it.

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"projectmanager/internal/calc"
	"projectmanager/internal/core"
	"projectmanager/internal/textnorm"
)

// knownTerms are the keys the app computes with: one active term each.
var knownTerms = []string{"price", "ld_amount", "ld_period", "ld_cap", "payment_days", "warranty_months", "notice_method"}

func knownTerm(key string) string {
	key = strings.ToLower(strings.TrimSpace(key))
	if slices.Contains(knownTerms, key) {
		return key
	}
	return ""
}

// groupKey is what makes two items speak of the same thing.
func groupKey(it core.SetupItem) string {
	if it.Group == "terms" {
		if key := knownTerm(valueOf(it.Fields.TermKey)); key != "" {
			return "term:" + key
		}
	}
	return it.Key
}

func percentUnit(unit string) bool {
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "%", "٪", "percent", "per cent", "pct", "بالمائة", "بالمئة", "في المائة", "في المئة":
		return true
	}
	return false
}

// fillCurrency takes the one currency the quote names for an amount that came
// without one: it is what the document says, not a guess.
func fillCurrency(item *core.SetupInput) {
	if found := currenciesIn(item.Quote); valueOf(item.Fields.Amount) != "" && valueOf(item.Fields.Currency) == "" && len(found) == 1 && len(found[0]) == 1 {
		item.Fields.Currency = ptr(found[0][0])
	}
}

var (
	perWeek = regexp.MustCompile(`(?i)\b(?:per|each|every)\s+(?:full\s+|complete\s+|calendar\s+)?week\b|\bweekly\b|(?:لكل|عن كل|كل)\s+(?:أسبوع|اسبوع)|أسبوعيا|أسبوعياً`)
	perDay  = regexp.MustCompile(`(?i)\b(?:per|each|every)\s+(?:calendar\s+)?day\b|\bdaily\b|(?:لكل|عن كل|كل)\s+يوم|يوميا|يومياً`)
	// A rule that rounds a part up is not one the app can compute.
	partPeriod = regexp.MustCompile(`(?i)\bpart\s+(?:thereof|of)|or\s+part\b|جزء`)
)

// currencyUnit reports a unit that says nothing about the period.
func currencyUnit(unit string) bool {
	unit = strings.TrimSpace(unit)
	return unit == "" || len(unit) == 3 && len(currenciesIn(unit)) == 1
}

// fillPeriod keeps on the damages rate the period its own quote names.
func fillPeriod(item *core.SetupInput) {
	if item.Group != "terms" || knownTerm(valueOf(item.Fields.TermKey)) != "ld_amount" || !currencyUnit(valueOf(item.Fields.Unit)) || partPeriod.MatchString(item.Quote) {
		return
	}
	switch week, day := perWeek.MatchString(item.Quote), perDay.MatchString(item.Quote); {
	case week && !day:
		item.Fields.Unit = ptr("week")
	case day && !week:
		item.Fields.Unit = ptr("day")
	}
}

// keepPercent saves a percentage where the app and the record screen read it.
func keepPercent(item *core.SetupInput) {
	f := &item.Fields
	if percentUnit(valueOf(f.Unit)) {
		f.Unit = ptr("%")
	}
	if item.Percent == "" {
		return
	}
	switch item.Group {
	case "terms":
		if valueOf(f.Value) == "" && valueOf(f.Amount) == "" {
			f.Value, f.Unit = ptr(item.Percent), ptr("%")
			return
		}
		value, err1 := calc.Decimal(valueOf(f.Value))
		percent, err2 := calc.Decimal(item.Percent)
		if err1 == nil && err2 == nil && value.Cmp(percent) == 0 && valueOf(f.Unit) == "" {
			f.Unit = ptr("%")
			return
		}
	case "payments":
	default:
		return
	}
	extra := map[string]any{}
	_ = json.Unmarshal(f.Extra, &extra)
	extra["percent"] = item.Percent
	f.Extra = json.RawMessage(encodeJSON(extra))
}

func supportedNumber(quotes, value string) bool {
	exact, err := calc.Decimal(value)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(calc.Values(quotes), func(v calc.Value) bool {
		n, err := calc.Decimal(v.Text)
		if err != nil || v.Bracketed || v.Malformed {
			return false
		}
		if v.Scale != nil {
			n.Mul(n, v.Scale)
		}
		return exact.Cmp(n) == 0
	})
}

// A word can stand for several currencies; the item's code must be one of them.
var currencyWords = []struct {
	re    *regexp.Regexp
	codes []string
}{
	{regexp.MustCompile(`(?i)\bEGP\b|\bE\.G\.P\b|\bL\.E\.?|جنيه|ج\.م`), []string{"EGP"}},
	{regexp.MustCompile(`\bLE\b`), []string{"EGP"}},
	{regexp.MustCompile(`(?i)\bUSD\b|\$|دولار|\bdollars?\b`), []string{"USD"}},
	{regexp.MustCompile(`(?i)\bSAR\b|ريال\s+سعودي`), []string{"SAR"}},
	{regexp.MustCompile(`(?i)\bQAR\b|ريال\s+قطري`), []string{"QAR"}},
	{regexp.MustCompile(`(?i)\bOMR\b|ريال\s+عماني`), []string{"OMR"}},
	{regexp.MustCompile(`(?i)ريال|\briyals?\b`), []string{"SAR", "QAR", "OMR", "YER"}},
	{regexp.MustCompile(`(?i)\bAED\b|درهم|\bdirhams?\b`), []string{"AED", "MAD"}},
	{regexp.MustCompile(`(?i)\bKWD\b|دينار\s+كويتي`), []string{"KWD"}},
	{regexp.MustCompile(`(?i)\bBHD\b|دينار\s+بحريني`), []string{"BHD"}},
	{regexp.MustCompile(`(?i)\bJOD\b|دينار\s+أردني`), []string{"JOD"}},
	{regexp.MustCompile(`(?i)دينار|\bdinars?\b`), []string{"KWD", "BHD", "JOD", "IQD", "LYD", "DZD", "TND"}},
	{regexp.MustCompile(`(?i)\bEUR\b|€|يورو|\beuros?\b`), []string{"EUR"}},
	{regexp.MustCompile(`(?i)\bGBP\b|£|جنيه\s+إسترليني|\bpounds?\s+sterling\b`), []string{"GBP"}},
}

// currenciesIn returns the codes of every currency word, the specific name first.
func currenciesIn(text string) (found [][]string) {
	for _, c := range currencyWords {
		if c.re.MatchString(text) {
			found = append(found, c.codes)
			// What this word said must not be read again by a wider one.
			text = c.re.ReplaceAllString(text, " ")
		}
	}
	return
}

func checkCurrency(item *core.SetupItem, quotes string, sources map[string]core.SetupClause) {
	if valueOf(item.Fields.Amount) == "" {
		return
	}
	code := strings.ToUpper(strings.TrimSpace(valueOf(item.Fields.Currency)))
	found := currenciesIn(quotes)
	for _, words := range found[min(1, len(found)):] {
		if !slices.ContainsFunc(words, func(c string) bool { return slices.Contains(found[0], c) }) {
			addWarning(item, "check_currency", strings.Join(append(slices.Clone(found[0]), words...), "/"))
			return
		}
	}
	if code == "" {
		if len(found) > 0 {
			addWarning(item, "check_currency", strings.Join(found[0], "/"))
		}
		return
	}
	if len(found) == 0 {
		found = currenciesIn(sources[item.Ref].Text)
	}
	if len(found) == 0 {
		var all strings.Builder
		for _, c := range sources {
			all.WriteString(c.Text + "\n")
		}
		found = currenciesIn(all.String())
	}
	if !slices.ContainsFunc(found, func(words []string) bool { return slices.Contains(words, code) }) {
		addWarning(item, "check_currency", code)
	}
}

func timeUnit(unit string) string {
	switch u := strings.ToLower(strings.TrimSpace(unit)); {
	case strings.Contains(u, "business"), strings.Contains(u, "working"), strings.Contains(u, "عمل"):
		return "business"
	case strings.Contains(u, "day"), strings.Contains(u, "يوم"), strings.Contains(u, "أيام"), u == "calendar":
		return "day"
	case strings.Contains(u, "week"), strings.Contains(u, "سبوع"), strings.Contains(u, "سابيع"):
		return "week"
	case strings.Contains(u, "month"), strings.Contains(u, "شهر"), strings.Contains(u, "أشهر"):
		return "month"
	case strings.Contains(u, "year"), strings.Contains(u, "سنة"), strings.Contains(u, "عام"):
		return "year"
	case strings.Contains(u, "hour"), strings.Contains(u, "ساع"):
		return "hour"
	}
	return ""
}

// checkPeriod warns when the text counts the number in another unit.
func checkPeriod(item *core.SetupItem, quotes, number, want string) {
	units := calc.Units(quotes, number)
	if len(units) > 0 && !slices.Contains(units, want) || len(units) == 0 && !calc.NamesUnit(quotes, want) {
		addWarning(item, "check_unit", strings.Join(append(units, "≠", want), " "))
	}
}

func checkTermUnit(item *core.SetupItem, quotes string) {
	if item.Fields.NoticeDays != nil && *item.Fields.NoticeDays > 0 {
		n := strconv.Itoa(*item.Fields.NoticeDays)
		if units := calc.Units(quotes, n); len(units) > 0 && !slices.Contains(units, "day") {
			addWarning(item, "check_unit", strings.Join(units, " "))
		}
	}
	value := valueOf(item.Fields.Value)
	if item.Group != "terms" || value == "" {
		return
	}
	numbers := calc.Numbers(value)
	if len(numbers) != 1 {
		return
	}
	written := timeUnit(valueOf(item.Fields.Unit))
	want := map[string]string{"payment_days": "day", "warranty_months": "month"}[knownTerm(valueOf(item.Fields.TermKey))]
	if want == "" {
		want = written
	} else if written != "" && written != want {
		addWarning(item, "check_unit", written+" ≠ "+want)
		return
	}
	if want != "" {
		checkPeriod(item, quotes, numbers[0], want)
	}
}

var (
	beforeWords  = regexp.MustCompile(`(?i)\b(?:before|prior|advance of)\b|قبل`)
	noticePeriod = regexp.MustCompile(`(?i)\d+\s*(?:\([^)]{0,20}\)\s*)?(?:calendar |business |working )?days?['’]?\s+(?:prior |advance )?(?:written )?(?:prior |advance )?notice\b`)
	afterWords   = regexp.MustCompile(`(?i)\b(?:after|following|from)\b|بعد|من تاريخ`)
	// "from" is left out: "30 days before the expiry date from ..." is common.
	strictAfter  = regexp.MustCompile(`(?i)\b(?:after|following)\b|بعد`)
	statedPeriod = regexp.MustCompile(`(?i)(?:\bwithin|خلال)\s+(?:[\p{L}-]+\s+){0,2}(?:days?|weeks?|months?|يوم|أيام|أسبوع|أسابيع|شهر|أشهر)`)
)

func checkRule(item *core.SetupItem, quotes string) {
	r := item.Rule
	if r == nil {
		return
	}
	if r.N == 0 {
		// "Within 14 days" read as zero days.
		if statedPeriod.MatchString(quotes) || slices.ContainsFunc(calc.Values(quotes), func(v calc.Value) bool { return v.Unit != "" && v.Text != "0" }) {
			addWarning(item, "check_number", "0")
		}
		return
	}
	want := r.Unit
	if want == "calendar" {
		want = "day"
		if calc.NamesUnit(quotes, "business") && !calendarWords.MatchString(quotes) {
			addWarning(item, "check_unit", r.Unit)
		}
	}
	checkPeriod(item, quotes, strconv.Itoa(r.N), want)
	before := beforeWords.MatchString(quotes) || noticePeriod.MatchString(quotes)
	if r.Dir == "before" && (!before || strictAfter.MatchString(quotes)) || r.Dir == "after" && before && !afterWords.MatchString(quotes) {
		addWarning(item, "check_unit", r.Dir)
	}
}

var weekdayWords = [7]*regexp.Regexp{
	regexp.MustCompile(`(?i)\bsundays?\b|الأحد|الاحد|آخر أحد`),
	regexp.MustCompile(`(?i)\bmondays?\b|الاثنين|الإثنين|اثنين`),
	regexp.MustCompile(`(?i)\btuesdays?\b|ثلاثاء`),
	regexp.MustCompile(`(?i)\bwednesdays?\b|أربعاء|اربعاء`),
	regexp.MustCompile(`(?i)\bthursdays?\b|خميس`),
	regexp.MustCompile(`(?i)\bfridays?\b|الجمعة|آخر جمعة`),
	regexp.MustCompile(`(?i)\bsaturdays?\b|السبت|آخر سبت`),
}

func checkWeekday(item *core.SetupItem, quotes string) {
	r := item.Fields.Repeat
	if r == nil || r.Mode != "monthly_last_weekday" || r.Weekday < 0 || r.Weekday > 6 {
		return
	}
	if !weekdayWords[r.Weekday].MatchString(quotes) {
		named := ""
		for _, re := range weekdayWords {
			if w := re.FindString(quotes); w != "" {
				named = w
			}
		}
		addWarning(item, "check_weekday", named)
	}
}

// recordPercent is the percentage a record holds.
func recordPercent(r core.Record) string {
	var extra struct {
		Percent string `json:"percent"`
	}
	_ = json.Unmarshal(r.Extra, &extra)
	if extra.Percent == "" && r.Unit == "%" {
		return r.Value
	}
	return extra.Percent
}

// differs reports whether the item says something else than the record holds.
func differs(r core.Record, it core.SetupItem) bool {
	f := it.Fields
	unequal := func(a, b string) bool {
		if a == "" || b == "" {
			return false
		}
		x, e1 := calc.Decimal(a)
		y, e2 := calc.Decimal(b)
		if e1 == nil && e2 == nil {
			return x.Cmp(y) != 0
		}
		return textnorm.Normalize(a) != textnorm.Normalize(b)
	}
	if unequal(r.Amount, valueOf(f.Amount)) || unequal(r.Value, valueOf(f.Value)) || unequal(recordPercent(r), it.Percent) {
		return true
	}
	if r.Amount != "" && valueOf(f.Amount) != "" && r.Currency != "" && valueOf(f.Currency) != "" && !strings.EqualFold(r.Currency, valueOf(f.Currency)) {
		return true
	}
	if u, v := timeUnit(r.Unit), timeUnit(valueOf(f.Unit)); u != "" && v != "" && u != v {
		return true
	}
	if it.Rule != nil && r.DateRule != nil && (it.Rule.N != r.DateRule.N || it.Rule.Unit != r.DateRule.Unit || it.Rule.Dir != r.DateRule.Dir) {
		return true
	}
	if date := firstDate(it.ComputedDate, valueOf(f.Baseline)); f.Repeat == nil && date != "" && r.Baseline != "" && date != r.Baseline {
		return true
	}
	if it.Group != "terms" {
		return false
	}
	ours := valueOf(f.Value) != "" || valueOf(f.Amount) != ""
	theirs := r.Value != "" || r.Amount != ""
	if ours != theirs {
		return true
	}
	// A term without a number: only the clauses it came from say what it was.
	return !ours && !slices.ContainsFunc(r.Sources, func(s core.Source) bool { return s.Locator == it.Clause })
}

// wasValue describes what the record holds now.
func wasValue(r core.Record) string {
	for _, v := range []string{r.Value, r.Amount, r.Baseline, r.Title} {
		if v == "" {
			continue
		}
		switch {
		case v == r.Value && r.Unit == "%":
			return v + "%"
		case v == r.Value && r.Unit != "":
			return v + " " + r.Unit
		case v == r.Amount && r.Currency != "":
			return v + " " + r.Currency
		}
		return v
	}
	return ""
}
