// Package insight turns records into what a project manager must see: health
// with reasons, Today, the charts and the project map. It only reads what it is
// given and never calls the agent.
package insight

import (
	"encoding/json"
	"slices"
	"strings"

	"projectmanager/internal/calc"
	"projectmanager/internal/core"
)

// HighRisk is probability x impact from which a risk is high.
const HighRisk = 12

// Date is the date the app works with: the forecast, else the contract date.
func Date(r core.Record) string {
	if r.Due != "" {
		return r.Due
	}
	return r.Baseline
}

// Deadline is the day a duty must be done by. A forecast that is later than
// the contract date does not give more time.
func Deadline(r core.Record) string {
	if r.Kind == "obligation" && r.Baseline != "" && (r.Due == "" || r.Baseline < r.Due) {
		return r.Baseline
	}
	return Date(r)
}

// days counts from a to b; false when either date is missing.
func days(a, b string) (int, bool) {
	n, err := calc.Between(a, b)
	return n, err == nil
}

func open(r core.Record) bool { return !core.IsClosed(r.Kind, r.Status) }

func shift(date string, n int) string {
	out, err := calc.Add(date, n, "calendar", calc.Calendar{})
	if err != nil {
		return date
	}
	return out
}

// Damages reports whether delay damages run from this milestone.
func Damages(r core.Record) bool {
	var extra struct {
		Damages bool `json:"damages"`
	}
	_ = json.Unmarshal(r.Extra, &extra)
	return extra.Damages
}

// Health applies the rule of section 4 and returns every reason for it, the red
// ones first. Grey means there is nothing to judge: no milestone has a date.
func Health(records []core.Record, today string) (string, []core.Reason) {
	red, amber := []core.Reason{}, []core.Reason{}
	var lateTasks []core.Reason
	dated := false
	money := newMoney(records)
	for _, r := range records {
		date := Deadline(r)
		if r.Kind == "payment" {
			date, _ = money.late(r, today)
		}
		left, known := days(today, date)
		late := known && left < 0
		why := func(code string) core.Reason {
			n := left
			if n < 0 {
				n = -n
			}
			return core.Reason{Code: code, RecordID: r.ID, Title: r.Title, Date: date, Days: n}
		}
		if r.Kind == "milestone" && Date(r) != "" {
			dated = true
		}
		if slices.Contains(r.Warnings, "unsigned_change_work") {
			amber = append(amber, core.Reason{Code: "unsigned_change", RecordID: r.ID, Title: r.Title})
		}
		if !open(r) {
			continue
		}
		slip, slipped := days(r.Baseline, r.Due)
		slipped = slipped && slip > 0
		slipReason := func(code string) core.Reason {
			return core.Reason{Code: code, RecordID: r.ID, Title: r.Title, Date: r.Due, Days: slip}
		}
		if r.Kind == "obligation" && r.Repeat != nil && date == "" {
			amber = append(amber, core.Reason{Code: "repeat_no_date", RecordID: r.ID, Title: r.Title})
		}
		switch r.Kind {
		case "milestone":
			contract := r.Baseline
			if contract == "" {
				contract = r.Due
			}
			passed, ok := days(today, contract)
			switch {
			case ok && passed < 0:
				red = append(red, core.Reason{Code: "contract_date_passed", RecordID: r.ID, Title: r.Title, Date: contract, Days: -passed})
			case slipped && Damages(r):
				red = append(red, slipReason("damages_slip"))
			case slipped:
				amber = append(amber, slipReason("slip"))
			case late:
				amber = append(amber, why("late"))
			case r.Status == "at_risk":
				amber = append(amber, why("at_risk"))
			}
			continue
		case "obligation":
			notice := r.NoticeDays
			switch {
			case r.LosesRight && r.Side != "them" && known && left <= 3:
				code := "right_due"
				if late {
					code = "right_late"
				}
				red = append(red, why(code))
			case late && r.Side == "them":
				amber = append(amber, why("duty_late_them"))
			case late && r.Side == "":
				amber = append(amber, why("duty_late_unknown"))
			case late:
				amber = append(amber, why("duty_late"))
			case r.LosesRight && known && left <= notice:
				amber = append(amber, why("notice_due"))
			case slipped:
				amber = append(amber, slipReason("slip"))
			}
			continue
		case "payment":
			if late && r.Direction != "out" {
				amber = append(amber, why("payment_late"))
			} else if money.date(r).TermUnknown && r.Direction != "out" {
				since, _ := days(r.InvoicedOn, today)
				amber = append(amber, core.Reason{Code: "payment_term_unknown", RecordID: r.ID, Title: r.Title, Date: r.InvoicedOn, Days: since})
			} else if slipped {
				amber = append(amber, slipReason("slip"))
			}
			continue
		case "deliverable":
			if late {
				amber = append(amber, why("late"))
			} else if slipped {
				amber = append(amber, slipReason("slip"))
			}
			continue
		case "task":
			if late {
				lateTasks = append(lateTasks, why("late_task"))
				if r.Status == "blocked" {
					amber = append(amber, why("blocked"))
				}
				continue
			}
		case "risk":
			if r.Probability*r.Impact >= HighRisk {
				amber = append(amber, why("high_risk"))
			}
		}
		if r.Status == "blocked" {
			amber = append(amber, why("blocked"))
		}
	}
	if len(lateTasks) >= 3 {
		red = append(red, lateTasks...)
	} else {
		amber = append(amber, lateTasks...)
	}
	reasons := append(slices.Clone(red), amber...)
	switch {
	case len(red) > 0:
		return "red", reasons
	case len(amber) > 0:
		return "amber", reasons
	case !dated:
		return "grey", reasons
	}
	return "green", reasons
}

// NextMilestone is the first open milestone dated today or later.
func NextMilestone(records []core.Record, today string) (next core.Record) {
	for _, r := range records {
		d := Date(r)
		if r.Kind != "milestone" || !open(r) || d < today {
			continue
		}
		if next.ID == 0 || d < Date(next) || d == Date(next) && r.ID < next.ID {
			next = r
		}
	}
	return next
}

// Term returns the first active term with the key.
func Term(records []core.Record, key string) (core.Record, bool) {
	for _, r := range records {
		if r.Kind == "term" && open(r) && strings.EqualFold(r.TermKey, key) {
			return r, true
		}
	}
	return core.Record{}, false
}
