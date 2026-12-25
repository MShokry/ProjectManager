package insight

// One rule for the day a payment is due, used by health, the charts, Today, the
// status report, the summaries and the overview.

import (
	"regexp"
	"strings"

	"projectmanager/internal/calc"
	"projectmanager/internal/core"
)

// PaymentDate is what is known about when a payment is due.
type PaymentDate struct {
	Date        string // the day to judge it by, "" if not known
	Expected    bool   // from what triggers it: never makes money late
	Waiting     string // the trigger, when there is no date
	Promise     string // a forecast that differs from Date: shown, not judged
	TermUnknown bool   // invoiced, but neither a payment term nor a contract date
}

type money struct {
	byID        map[int64]core.Record
	paymentDays int // 0 = not known
}

var (
	dayCount  = regexp.MustCompile(`^(\d{1,4})(?:\s|$)`)
	otherUnit = regexp.MustCompile(`(?i)business|working|week|month|year|hour|\bor\b|عمل|أسبوع|اسبوع|شهر|ساعة|سنة`)
)

func newMoney(records []core.Record) money {
	m := money{byID: make(map[int64]core.Record, len(records))}
	for _, r := range records {
		m.byID[r.ID] = r
	}
	if t, ok := Term(records, "payment_days"); ok {
		text := t.Value
		if text == "" {
			text = t.Amount
		}
		// Weeks, months or business days are not turned into days by guessing.
		text = calc.FoldDigits(strings.TrimSpace(text + " " + t.Unit))
		if found := dayCount.FindStringSubmatch(text); found != nil && !otherUnit.MatchString(text) && len(calc.Numbers(text)) == 1 {
			if n, err := calc.Decimal(found[1]); err == nil && n.Sign() > 0 && n.Num().Int64() < 3660 {
				m.paymentDays = int(n.Num().Int64())
			}
		}
	}
	return m
}

func (m money) trigger(p core.Record) (core.Record, bool) {
	id, ok := strings.CutPrefix(p.Trigger, "r:")
	if !ok {
		return core.Record{}, false
	}
	n, err := calc.Decimal(id)
	if err != nil || !n.IsInt() {
		return core.Record{}, false
	}
	r, ok := m.byID[n.Num().Int64()]
	return r, ok
}

// date: once invoiced, a payment is due at the invoice date plus the payment
// term, else at its contract date; a forecast is only a promise. Before that
// it is its forecast, else its contract date, else (expected) the date of what
// triggers it plus the payment term.
func (m money) date(p core.Record) PaymentDate {
	var d PaymentDate
	switch {
	case p.InvoicedOn != "":
		switch {
		case m.paymentDays > 0:
			d.Date = shift(p.InvoicedOn, m.paymentDays)
		case p.Baseline != "":
			d.Date = p.Baseline
		default:
			d.TermUnknown = true
		}
		if p.Due != d.Date {
			d.Promise = p.Due
		}
		return d
	case p.Due != "":
		d.Date = p.Due
		return d
	case p.Baseline != "":
		d.Date = p.Baseline
		return d
	}
	t, ok := m.trigger(p)
	if !ok {
		return d
	}
	d.Waiting = t.Title
	base := t.DoneOn
	if base == "" {
		base = Date(t)
	}
	if base != "" && m.paymentDays > 0 {
		d.Date, d.Expected = shift(base, m.paymentDays), true
	}
	return d
}

// late is the date to judge lateness by; an expected date never makes money late.
func (m money) late(p core.Record, today string) (string, bool) {
	d := m.date(p)
	if d.Expected {
		return "", false
	}
	return d.Date, d.Date != "" && d.Date < today
}

// Dates returns, for the records of one project, the day each must be done by.
// expected is a payment date that nobody is bound by yet.
func Dates(records []core.Record) func(core.Record) (date string, expected bool) {
	m := newMoney(records)
	return func(r core.Record) (string, bool) {
		if r.Kind == "payment" {
			d := m.date(r)
			return d.Date, d.Expected
		}
		return Deadline(r), false
	}
}
