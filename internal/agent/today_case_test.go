package agent

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"unicode/utf8"

	"projectmanager/internal/core"
	"projectmanager/internal/insight"
)

// The accepted-when lines of sections 4, 5 and 7.1 on the case, on 25 December.
func TestCaseTodayHealthAndChartsAfterSetup(t *testing.T) {
	ctx := context.Background()
	const today = "2026-12-25"
	e := newSetupEnv(t, caseItems())
	run, _ := e.run(t, "01", "02", "06", "07")
	items, err := e.db.DecideSetup(ctx, e.pid, run.ID, core.SetupDecision{Action: "accept_all", OurParty: us})
	if err != nil {
		t.Fatal(err)
	}
	items, err = e.db.DecideSetup(ctx, e.pid, run.ID, core.SetupDecision{Action: "accept", ItemID: live(items, "records").ID})
	if err != nil {
		t.Fatal(err)
	}
	forecast := func(key, due string) {
		t.Helper()
		patch := core.RecordPatch{Due: &due}
		id := live(items, key).RecordID
		preview, err := e.db.PreviewRecordDates(ctx, e.pid, id, patch)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.db.ApplyRecordDates(ctx, e.pid, id, patch, preview.Token); err != nil {
			t.Fatal(err)
		}
	}
	forecast("completion", "2027-04-13")
	forecast("go_live", "2027-03-04")
	kind, title, due, side, yes := "obligation", "Notice: late patient data", "2027-01-03", "us", true
	notice, err := e.db.CreateRecord(ctx, e.pid, core.RecordPatch{Kind: &kind, Title: &title, Due: &due, Side: &side, LosesRight: &yes})
	if err != nil {
		t.Fatal(err)
	}
	records, err := e.db.AllRecords(ctx, e.pid)
	if err != nil {
		t.Fatal(err)
	}
	documents, err := e.db.Documents(ctx, e.pid)
	if err != nil {
		t.Fatal(err)
	}

	got := insight.BuildToday(records, documents, nil, today)
	if len(got.Deadlines) == 0 || got.Deadlines[0].Record.ID != notice.ID || *got.Deadlines[0].Days != 9 {
		t.Fatalf("first deadline: %+v", got.Deadlines)
	}
	p1, data := live(items, "p1").RecordID, live(items, "patient_data").RecordID
	if !slices.ContainsFunc(got.Money, func(i insight.Item) bool { return i.Record.ID == p1 && *i.Days == -7 }) {
		t.Errorf("P1 is not 7 days late: %+v", got.Money)
	}
	// A later forecast gives the client no more time under the contract.
	if !slices.ContainsFunc(got.Owed, func(i insight.Item) bool { return i.Record.ID == data && *i.Days == -2 }) {
		t.Errorf("patient data is not late from the client: %+v", got.Owed)
	}

	state, reasons := insight.Health(records, today)
	has := func(id int64) bool {
		return slices.ContainsFunc(reasons, func(r core.Reason) bool { return r.RecordID == id })
	}
	if state != "red" || !has(p1) || !has(data) || !has(live(items, "go_live").RecordID) {
		t.Errorf("health %s: %+v", state, reasons)
	}

	charts := insight.BuildCharts(core.Project{}, records, today)
	rows := map[int64]insight.ChartRow{}
	for _, r := range charts.Milestones.Rows {
		rows[r.RecordID] = r
	}
	done, live_ := rows[live(items, "completion").RecordID], rows[live(items, "go_live").RecordID]
	if !charts.Milestones.Show || done.Slip == nil || *done.Slip != 21 || done.Cost != "276000" {
		t.Errorf("completion: %+v %+v", done, live(items, "completion").Fields)
	}
	if live_.Slip == nil || *live_.Slip != 11 || live_.Cost != "" {
		t.Errorf("go-live: %+v", live_)
	}
	if len(charts.Payments) != 1 {
		t.Fatalf("payments: %+v", charts.Payments)
	}
	pay := charts.Payments[0]
	if pay.Paid != "3680000" || pay.Late != "2760000" || pay.Price != "18400000" {
		t.Errorf("paid %s late %s price %s", pay.Paid, pay.Late, pay.Price)
	}
	p2 := live(items, "p2").RecordID
	if !slices.ContainsFunc(pay.Lines, func(l insight.PaymentLine) bool { return l.RecordID == p2 && l.State == "waiting" && l.Waiting != "" }) {
		t.Errorf("P2 is not waiting: %+v", pay.Lines)
	}

	project, err := e.db.Project(ctx, e.pid)
	if err != nil {
		t.Fatal(err)
	}
	text, lines := insight.ProjectMap(project, records, documents, today)
	if utf8.RuneCountInString(text) > 1500 || len(lines) < 5 {
		t.Errorf("map %d characters:\n%s", utf8.RuneCountInString(text), text)
	}
	for _, l := range lines {
		if l.Ref != "" && l.Text[:len(l.Ref)+2] != fmt.Sprintf("[%s]", l.Ref) {
			t.Error("ref not shown:", l.Text)
		}
	}

	// Running setup again adds nothing: the items are shown as already recorded.
	again, second := e.run(t, "01", "02", "06", "07")
	for _, it := range second {
		if it.State != "superseded" && it.Decision != "recorded" {
			t.Errorf("would be added again: %s %s %s %s clause %s %+v", it.Key, it.Decision, it.State, *it.Fields.Title, it.Clause, it.Warnings)
		}
	}
	if _, err := e.db.DecideSetup(ctx, e.pid, again.ID, core.SetupDecision{Action: "accept_all"}); err != nil {
		t.Fatal(err)
	}
	after, err := e.db.AllRecords(ctx, e.pid)
	if err != nil || len(after) != len(records) {
		t.Fatalf("records %d, then %d: %v", len(records), len(after), err)
	}
}
