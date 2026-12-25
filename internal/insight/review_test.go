package insight

import (
	"encoding/json"
	"slices"
	"testing"

	"projectmanager/internal/core"
)

func TestDelayDamagesFromTheTerms(t *testing.T) {
	term := func(id int64, key, value, unit, amount string) core.Record {
		return core.Record{ID: id, Kind: "term", Status: "active", TermKey: key, Value: value, Unit: unit, Amount: amount, Currency: "EGP"}
	}
	price := term(9, "price", "", "", "23000000")
	ms := core.Record{ID: 1, Kind: "milestone", Status: "planned", Title: "M", Baseline: "2027-03-23", Due: "2027-04-13", Extra: json.RawMessage(`{"damages":true}`)}
	rate := term(2, "ld_amount", "", "", "92000")
	week := term(3, "ld_period", "week", "", "")
	for _, c := range []struct {
		name  string
		terms []core.Record
		cost  string // empty: cannot compute
	}{
		{"weekly with a cap", []core.Record{rate, week, term(4, "ld_cap", "8", "%", "")}, "276000"},
		{"percent of the price", []core.Record{term(2, "ld_amount", "0.5", "%", ""), week}, "345000"},
		{"percent written as a word", []core.Record{rate, week, term(4, "ld_cap", "8", "percent", "")}, "276000"},
		{"percent in the amount", []core.Record{rate, week, term(4, "ld_cap", "", "%", "8")}, "276000"},
		{"daily", []core.Record{rate, term(3, "ld_period", "daily", "", "")}, "1932000"},
		{"seven days", []core.Record{rate, term(3, "ld_period", "7", "days", "")}, "276000"},
		{"month", []core.Record{rate, term(3, "ld_period", "month", "", "")}, ""},
		{"no period", []core.Record{rate}, ""},
	} {
		row := BuildCharts(core.Project{}, append([]core.Record{ms, price}, c.terms...), today).Milestones.Rows[0]
		if *row.Slip != 21 || row.Cost != c.cost || row.CostUnknown != (c.cost == "") {
			t.Errorf("%s: slip %d cost %q unknown %v", c.name, *row.Slip, row.Cost, row.CostUnknown)
		}
	}
}

func TestUnknownPaymentDatesAreSaid(t *testing.T) {
	invoiced := core.Record{ID: 4, Kind: "payment", Status: "invoiced", Title: "invoiced, no payment term", Amount: "10", InvoicedOn: "2026-06-01"}
	c := BuildCharts(core.Project{Currency: "EGP"}, []core.Record{
		{ID: 1, Kind: "payment", Status: "paid", Title: "paid, day unknown", Amount: "10", Baseline: "2027-03-01"}, invoiced,
	}, today)
	for _, l := range c.Payments[0].Lines {
		if l.State == "paid" && l.Date != "" || l.State != "paid" && !l.TermUnknown {
			t.Errorf("line %+v", l)
		}
	}
	_, why := Health([]core.Record{invoiced}, today)
	if !slices.ContainsFunc(why, func(r core.Reason) bool { return r.Code == "payment_term_unknown" }) {
		t.Errorf("reasons %+v", why)
	}
}
