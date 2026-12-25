package insight

import (
	"math/big"
	"slices"
	"strings"

	"projectmanager/internal/calc"
	"projectmanager/internal/core"
)

// ChartRow is one milestone on the chart of contract against forecast.
type ChartRow struct {
	RecordID int64  `json:"record_id"`
	Title    string `json:"title"`
	Baseline string `json:"baseline"`
	Due      string `json:"due"`
	DoneOn   string `json:"done_on"`
	Slip     *int   `json:"slip"` // nil: nothing to compare
	Damages  bool   `json:"damages"`
	Cost     string `json:"cost"` // delay damages for the slip, "" if none or unknown
	Currency string `json:"currency"`
	// CostUnknown: damages apply but the terms cannot be read safely.
	CostUnknown bool `json:"cost_unknown"`
}

type MilestoneChart struct {
	Show bool       `json:"show"`
	Rows []ChartRow `json:"rows"`
	// UnmarkedDamages: the contract has delay damages but no milestone says they run from it.
	UnmarkedDamages bool `json:"unmarked_damages"`
}

type PaymentLine struct {
	RecordID int64  `json:"record_id"`
	Title    string `json:"title"`
	Amount   string `json:"amount"`
	State    string `json:"state"` // paid late expected waiting
	Date     string `json:"date"`
	Expected bool   `json:"expected"`
	Waiting  string `json:"waiting"`
	// Promise is a forecast that differs from the day the money is due.
	Promise     string `json:"promise,omitempty"`
	TermUnknown bool   `json:"term_unknown,omitempty"`
}

type Month struct {
	Month    string `json:"month"` // YYYY-MM, "" = paid on an unknown date
	Paid     string `json:"paid"`
	Late     string `json:"late"`
	Expected string `json:"expected"`
}

// PaymentChart covers one currency; currencies are never added together.
type PaymentChart struct {
	Currency string        `json:"currency"`
	Months   []Month       `json:"months"`
	Lines    []PaymentLine `json:"lines"`
	Paid     string        `json:"paid"`
	Late     string        `json:"late"`
	Expected string        `json:"expected"`
	Waiting  string        `json:"waiting"`
	Price    string        `json:"price"` // contract price in this currency, "" if unknown
}

type Charts struct {
	Milestones MilestoneChart `json:"milestones"`
	Payments   []PaymentChart `json:"payments"`
}

// BuildCharts computes both charts. A missing value stays missing.
func BuildCharts(project core.Project, records []core.Record, today string) Charts {
	out := Charts{Milestones: MilestoneChart{Rows: []ChartRow{}}, Payments: []PaymentChart{}}
	recent := shift(today, -60)
	currency := func(r core.Record) string {
		if r.Currency != "" {
			return r.Currency
		}
		if price, ok := Term(records, "price"); ok && price.Currency != "" {
			return price.Currency
		}
		return project.Currency
	}
	withBaseline, marked := 0, false
	for _, r := range records {
		marked = marked || r.Kind == "milestone" && Damages(r)
		if r.Kind != "milestone" || !open(r) && (r.DoneOn == "" || r.DoneOn < recent) {
			continue
		}
		row := ChartRow{RecordID: r.ID, Title: r.Title, Baseline: r.Baseline, Due: r.Due, DoneOn: r.DoneOn, Damages: Damages(r)}
		actual := r.DoneOn
		if actual == "" {
			actual = r.Due
		}
		if n, ok := days(r.Baseline, actual); ok {
			row.Slip = &n
			if row.Damages {
				cost, unit, unknown := delayCost(records, n)
				if row.CostUnknown = unknown; cost != nil && cost.Sign() > 0 {
					row.Cost, row.Currency = calc.DecimalText(cost), unit
					if unit == "" {
						row.Currency = currency(core.Record{})
					}
				}
			}
		}
		if r.Baseline != "" {
			withBaseline++
		}
		out.Milestones.Rows = append(out.Milestones.Rows, row)
	}
	out.Milestones.Show = withBaseline >= 2
	_, hasRate := Term(records, "ld_amount")
	out.Milestones.UnmarkedDamages = hasRate && !marked
	slices.SortStableFunc(out.Milestones.Rows, func(a, b ChartRow) int {
		return strings.Compare(sortDate(a.Baseline, a.Due), sortDate(b.Baseline, b.Due))
	})

	m := newMoney(records)
	type sums struct {
		months map[string]map[string]*big.Rat
		totals map[string]*big.Rat
		lines  []PaymentLine
	}
	byCurrency := map[string]*sums{}
	add := func(to map[string]*big.Rat, key string, n *big.Rat) {
		if to[key] == nil {
			to[key] = new(big.Rat)
		}
		to[key].Add(to[key], n)
	}
	for _, r := range records {
		if r.Kind != "payment" || r.Direction == "out" || r.Amount == "" {
			continue
		}
		amount, err := calc.Decimal(r.Amount)
		if err != nil {
			continue
		}
		c := currency(r)
		s := byCurrency[c]
		if s == nil {
			s = &sums{months: map[string]map[string]*big.Rat{}, totals: map[string]*big.Rat{}}
			byCurrency[c] = s
		}
		d := m.date(r)
		line := PaymentLine{RecordID: r.ID, Title: r.Title, Amount: r.Amount, Date: d.Date, Expected: d.Expected, Waiting: d.Waiting, Promise: d.Promise, TermUnknown: d.TermUnknown}
		switch {
		case r.Status == "paid":
			// The month a payment was due is not the month it was paid in.
			line.State, line.Date, line.Expected, line.Waiting, line.Promise, line.TermUnknown = "paid", r.DoneOn, false, "", "", false
		case d.Date == "":
			line.State = "waiting"
		case !d.Expected && d.Date < today:
			line.State = "late"
		default:
			line.State = "expected"
		}
		s.lines = append(s.lines, line)
		add(s.totals, line.State, amount)
		if line.State != "waiting" {
			month := ""
			if len(line.Date) >= 7 {
				month = line.Date[:7]
			}
			if s.months[month] == nil {
				s.months[month] = map[string]*big.Rat{}
			}
			add(s.months[month], line.State, amount)
		}
	}
	text := func(n *big.Rat) string {
		if n == nil {
			return "0"
		}
		return calc.DecimalText(n)
	}
	for c, s := range byCurrency {
		chart := PaymentChart{Currency: c, Months: []Month{}, Lines: s.lines, Paid: text(s.totals["paid"]), Late: text(s.totals["late"]),
			Expected: text(s.totals["expected"]), Waiting: text(s.totals["waiting"])}
		if t, ok := Term(records, "price"); ok && currency(t) == c {
			if n, _ := price(records); n != nil {
				chart.Price = calc.DecimalText(n)
			}
		}
		for month, v := range s.months {
			chart.Months = append(chart.Months, Month{month, text(v["paid"]), text(v["late"]), text(v["expected"])})
		}
		slices.SortFunc(chart.Months, func(a, b Month) int { return strings.Compare(a.Month, b.Month) })
		slices.SortStableFunc(chart.Lines, func(a, b PaymentLine) int {
			return strings.Compare(sortDate(a.Date, ""), sortDate(b.Date, ""))
		})
		out.Payments = append(out.Payments, chart)
	}
	slices.SortFunc(out.Payments, func(a, b PaymentChart) int { return strings.Compare(a.Currency, b.Currency) })
	return out
}

func sortDate(a, b string) string {
	if a != "" {
		return a
	}
	if b != "" {
		return b
	}
	return "9999"
}
