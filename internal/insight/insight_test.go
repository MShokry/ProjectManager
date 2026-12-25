package insight

import (
	"encoding/json"
	"testing"

	"projectmanager/internal/core"
)

const today = "2026-12-25"

func TestHealthStates(t *testing.T) {
	milestone := func(baseline, due string) core.Record {
		return core.Record{ID: 1, Kind: "milestone", Status: "planned", Title: "M", Baseline: baseline, Due: due}
	}
	damaged := milestone("2027-03-23", "2027-04-13")
	damaged.Extra = json.RawMessage(`{"damages":true}`)
	right := core.Record{ID: 2, Kind: "obligation", Status: "open", Side: "us", LosesRight: true, NoticeDays: 14, Due: "2026-12-28"}
	later := right
	later.Due = "2027-01-03"
	late := core.Record{ID: 3, Kind: "task", Status: "todo", Due: "2026-12-01"}
	for name, c := range map[string]struct {
		records []core.Record
		want    string
	}{
		"empty":                     {nil, "grey"},
		"undated milestone":         {[]core.Record{milestone("", "")}, "grey"},
		"green":                     {[]core.Record{milestone("2027-02-01", "")}, "green"},
		"passed":                    {[]core.Record{milestone("2026-12-01", "")}, "red"},
		"slip":                      {[]core.Record{milestone("2027-02-01", "2027-02-05")}, "amber"},
		"slip with damages":         {[]core.Record{damaged}, "red"},
		"right due in 3 days":       {[]core.Record{right}, "red"},
		"right due within notice":   {[]core.Record{later}, "amber"},
		"one late task":             {[]core.Record{late}, "amber"},
		"three late tasks":          {[]core.Record{late, late, late}, "red"},
		"unsigned change work":      {[]core.Record{{Kind: "change", Status: "implemented", Warnings: []string{"unsigned_change_work"}}}, "amber"},
		"expected money is not due": {[]core.Record{milestone("2027-01-01", ""), {ID: 4, Kind: "payment", Status: "planned", Trigger: "r:1"}}, "green"},
	} {
		got, reasons := Health(c.records, today)
		if got != c.want {
			t.Errorf("%s: %s %+v, want %s", name, got, reasons, c.want)
		}
		if (got == "red" || got == "amber") && len(reasons) == 0 {
			t.Errorf("%s: a colour without a reason", name)
		}
	}
}

func TestTodayAndChartEdges(t *testing.T) {
	if got := LastMonday(today); got != "2026-12-21" {
		t.Fatal(got)
	}
	if got := LastMonday("2026-12-21"); got != "2026-12-14" {
		t.Fatal(got)
	}
	records := []core.Record{
		{ID: 1, Kind: "milestone", Status: "planned", Title: "one", Baseline: "2027-01-01"},
		{ID: 2, Kind: "payment", Status: "paid", Amount: "10", Currency: "USD"},
		{ID: 3, Kind: "payment", Status: "planned", Amount: "5", Currency: "EGP"},
	}
	charts := BuildCharts(core.Project{}, records, today)
	if charts.Milestones.Show || len(charts.Payments) != 2 || charts.Payments[0].Waiting != "5" || charts.Payments[1].Paid != "10" {
		t.Fatalf("%+v", charts)
	}
	documents := []core.Document{{DocumentMeta: core.DocumentMeta{Type: "risk_register"}, Status: "ready"}}
	got := BuildToday(records, documents, []core.HistoryEntry{
		{RecordID: 1, Field: "due", Old: "2027-01-01", New: "2027-01-05", ChangedAt: "2026-12-22T10:00:00Z"},
		{RecordID: 1, Field: "due", Old: "2027-01-05", New: "2027-01-09", ChangedAt: "2026-12-23T10:00:00Z"},
	}, today)
	if len(got.NotListed) != 1 || len(got.Changes.Records) != 1 || got.Changes.Records[0].New != "2027-01-09" || got.Changes.Records[0].Old != "2027-01-01" {
		t.Fatalf("%+v", got)
	}
}

func TestPassedDatesAreAskedOnce(t *testing.T) {
	open := core.Record{ID: 1, Kind: "obligation", Status: "open", Title: "Data format", Baseline: "2026-10-15"}
	answered := open
	answered.ID, answered.ReviewedOn = 2, "2026-12-01"
	got := BuildToday([]core.Record{open, answered}, nil, nil, "2026-12-25")
	if len(got.Passed) != 1 || got.Passed[0].Record.ID != 1 {
		t.Fatalf("passed: %+v", got.Passed)
	}
	_, reasons := Health([]core.Record{open}, "2026-12-25")
	if len(reasons) != 1 || reasons[0].Code != "duty_late_unknown" {
		t.Fatalf("a duty of an unknown side must not be called ours: %+v", reasons)
	}
}
