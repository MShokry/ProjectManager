package insight

// Delay damages: the rate, its period and the limit are read into known units.
// Anything else gives "cannot compute", never a number.

import (
	"math/big"
	"regexp"
	"strings"

	"projectmanager/internal/calc"
	"projectmanager/internal/core"
)

var (
	percentWord = regexp.MustCompile(`(?i)[%٪]|per\s?cent|\bpct\b|بالمائة|بالمئة|في المائة|في المئة`)
	currencyTag = regexp.MustCompile(`(?i)\b(?:EGP|USD|SAR|AED|EUR|GBP|KWD|QAR|BHD|OMR|JOD|LE)\b|[$€£]|جنيه|ريال|دولار|درهم|دينار|يورو`)
	plainNumber = regexp.MustCompile(`^\d{1,3}(?:,\d{3})+(?:\.\d+)?$|^\d+(?:\.\d+)?$`)
	// A period at the start, then only words that do not change it.
	weekPeriod = regexp.MustCompile(`(?i)^(?:(?:per|each|every|a|for each|/|لكل|عن كل|كل)\s*)?(?:1\s+)?(?:(?:full\s+|complete\s+|calendar\s+)?(?:week|weekly)|(?:7|seven)\s+(?:calendar\s+)?days?|أسبوع|اسبوع|أسبوعيا|أسبوعياً|اسبوعيا|(?:7|سبعة)\s+(?:أيام|ايام))(?:\s|$)`)
	dayPeriod  = regexp.MustCompile(`(?i)^(?:(?:per|each|every|a|for each|/|لكل|عن كل|كل)\s*)?(?:1\s+)?(?:(?:calendar\s+)?(?:day|days|daily)|يوم|يوميا|يومياً)(?:\s|$)`)
	otherWords = regexp.MustCompile(`(?i)\d|\b(?:or|and|part|month|year|hour|business|working|days?|weeks?)\b|جزء|عمل|شهر|يوم|أسبوع|اسبوع|ساعة|سنة`)
)

// periodOf reads "full week", "7 days" or "per day". rest is what the text
// holds besides a period, a currency and a percent sign.
func periodOf(text string) (period, rest string) {
	text = currencyTag.ReplaceAllString(calc.FoldDigits(text), " ")
	text = percentWord.ReplaceAllString(text, " ")
	text = strings.Join(strings.Fields(strings.Trim(strings.TrimSpace(text), ".")), " ")
	if text == "" || text == "/" {
		return "", ""
	}
	for _, p := range []struct {
		name string
		re   *regexp.Regexp
	}{{"week", weekPeriod}, {"day", dayPeriod}} {
		if head := p.re.FindString(text); head != "" && !otherWords.MatchString(text[len(head):]) {
			return p.name, ""
		}
	}
	return "", text
}

// termAmount is the number a term states, strictly: "23 million" or "8 or 10"
// is not a number. percent tells that it is a share of the price.
func termAmount(t core.Record) (n *big.Rat, percent, ok bool) {
	text := t.Amount
	percent = percentWord.MatchString(t.Unit)
	if text == "" {
		text = calc.FoldDigits(t.Value)
		percent = percent || percentWord.MatchString(text)
		text = strings.TrimSpace(percentWord.ReplaceAllString(currencyTag.ReplaceAllString(text, ""), ""))
	} else if percent && t.Value != "" {
		// Both given: the percent sign belongs to the value, the amount is money.
		if v, err := calc.Decimal(percentWord.ReplaceAllString(t.Value, "")); err == nil {
			if a, err := calc.Decimal(text); err == nil && a.Cmp(v) != 0 {
				percent = false
			}
		}
	}
	if !plainNumber.MatchString(text) {
		return nil, false, false
	}
	n, err := calc.Decimal(text)
	if err != nil || percent && n.Cmp(big.NewRat(100, 1)) > 0 {
		return nil, false, false
	}
	return n, percent, true
}

// price returns the contract price and its currency.
func price(records []core.Record) (*big.Rat, string) {
	t, ok := Term(records, "price")
	if !ok {
		return nil, ""
	}
	n, percent, ok := termAmount(t)
	if _, rest := periodOf(t.Unit); !ok || percent || rest != "" {
		return nil, ""
	}
	return n, t.Currency
}

func share(total, percent *big.Rat) *big.Rat {
	return new(big.Rat).Quo(new(big.Rat).Mul(total, percent), big.NewRat(100, 1))
}

// delayCost is min(full weeks or days of slip x the rate, the limit). unknown
// tells that damages apply but the terms cannot be read safely.
func delayCost(records []core.Record, slip int) (cost *big.Rat, currency string, unknown bool) {
	rateTerm, found := Term(records, "ld_amount")
	if !found || slip <= 0 {
		return nil, "", false
	}
	cannot := func() (*big.Rat, string, bool) { return nil, "", true }
	rate, percent, ok := termAmount(rateTerm)
	period, rest := periodOf(rateTerm.Unit)
	if !ok || rest != "" {
		return cannot()
	}
	if t, ok := Term(records, "ld_period"); ok {
		stated, rest := periodOf(t.Value + " " + t.Unit)
		if stated == "" || rest != "" || period != "" && period != stated {
			return cannot()
		}
		period = stated
	}
	if period == "" {
		return cannot()
	}
	total, totalCurrency := price(records)
	currency = rateTerm.Currency
	if percent {
		if total == nil || currency != "" && totalCurrency != "" && currency != totalCurrency {
			return cannot()
		}
		rate, currency = share(total, rate), totalCurrency
	}
	if currency == "" {
		currency = totalCurrency
	}
	units := slip
	if period == "week" {
		units = slip / 7
	}
	cost = new(big.Rat).Mul(rate, big.NewRat(int64(units), 1))
	limitTerm, limited := Term(records, "ld_cap")
	if !limited {
		return cost, currency, false
	}
	limit, percent, ok := termAmount(limitTerm)
	if _, rest := periodOf(limitTerm.Unit); !ok || rest != "" {
		return cannot()
	}
	switch {
	case percent:
		if total == nil || currency != "" && totalCurrency != "" && currency != totalCurrency {
			return cannot()
		}
		limit = share(total, limit)
	case limitTerm.Amount == "" && limit.Cmp(big.NewRat(100, 1)) <= 0 && !currencyTag.MatchString(limitTerm.Unit+limitTerm.Value):
		return cannot() // "8" could be a percentage
	case limitTerm.Currency != "" && currency != "" && limitTerm.Currency != currency:
		return cannot()
	}
	if cost.Cmp(limit) > 0 {
		cost = limit
	}
	return cost, currency, false
}
