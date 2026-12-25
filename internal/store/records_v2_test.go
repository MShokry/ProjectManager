package store

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"projectmanager/internal/core"
)

func patch(t *testing.T, fields string) core.RecordPatch {
	t.Helper()
	var p core.RecordPatch
	if err := json.Unmarshal([]byte(fields), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func addRecord(t *testing.T, db *DB, pid int64, fields string) core.Record {
	t.Helper()
	r, err := db.CreateRecord(context.Background(), pid, patch(t, fields))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func record(t *testing.T, db *DB, pid, id int64) core.Record {
	t.Helper()
	r, err := db.Record(context.Background(), pid, id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// The chain of the contract case: nothing is dated until the advance arrives.
func TestDateRulesMoveAfterOneConfirmation(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	p := projectTest(t, db, "dates")
	advance := addRecord(t, db, p.ID, `{"kind":"milestone","title":"Advance Payment received"}`)
	rule := func(after int64, n int, unit, dir string) string {
		return fmt.Sprintf(`"date_rule":{"after":"r:%d","n":%d,"unit":%q,"dir":%q}`, after, n, unit, dir)
	}
	start := addRecord(t, db, p.ID, `{"kind":"milestone","title":"Commencement",`+rule(advance.ID, 14, "calendar", "after")+`}`)
	live := addRecord(t, db, p.ID, `{"kind":"milestone","title":"Go-Live",`+rule(start.ID, 150, "calendar", "after")+`}`)
	done := addRecord(t, db, p.ID, `{"kind":"milestone","title":"Completion",`+rule(start.ID, 180, "calendar", "after")+`}`)
	inspect := addRecord(t, db, p.ID, `{"kind":"obligation","title":"Request inspection",`+rule(done.ID, 10, "business", "before")+`}`)
	for _, r := range []core.Record{start, live, done, inspect} {
		if r.Baseline != "" || r.Due != "" {
			t.Fatal("a date was filled in:", r.Title, r.Baseline, r.Due)
		}
	}
	change := patch(t, `{"status":"done","done_on":"2026-09-10"}`)
	if _, err := db.UpdateRecord(ctx, p.ID, advance.ID, change); err == nil {
		t.Fatal("dependent dates moved without confirmation")
	}
	preview, err := db.PreviewRecordDates(ctx, p.ID, advance.ID, change)
	if err != nil || len(preview.Moves) != 4 {
		t.Fatalf("preview: %+v %v", preview, err)
	}
	if record(t, db, p.ID, start.ID).Baseline != "" || record(t, db, p.ID, advance.ID).DoneOn != "" {
		t.Fatal("preview changed the data")
	}
	if _, err := db.ApplyRecordDates(ctx, p.ID, advance.ID, change, "stale"); err == nil {
		t.Fatal("stale token accepted")
	}
	if _, err := db.ApplyRecordDates(ctx, p.ID, advance.ID, change, preview.Token); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]string{start.ID: "2026-09-24", live.ID: "2027-02-21", done.ID: "2027-03-23", inspect.ID: "2027-03-09"} {
		if got := record(t, db, p.ID, id); got.Baseline != want || got.Due != "" {
			t.Errorf("%s: baseline %q due %q, want %s", got.Title, got.Baseline, got.Due, want)
		}
	}
	// A forecast moves forecasts only, never a contract date.
	late := patch(t, `{"due":"2026-10-04"}`)
	preview, err = db.PreviewRecordDates(ctx, p.ID, start.ID, late)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range preview.Moves {
		if m.Field != "due" {
			t.Fatal("a forecast moved a contract date:", m)
		}
	}
	// A contract date cannot be changed without an accepted change.
	if _, err := db.UpdateRecord(ctx, p.ID, done.ID, patch(t, `{"baseline":"2027-05-01"}`)); err == nil {
		t.Fatal("baseline changed with no reference")
	}
	variation := addRecord(t, db, p.ID, `{"kind":"change","title":"VO 1","status":"accepted"}`)
	moved := patch(t, fmt.Sprintf(`{"baseline":"2027-05-01","baseline_source":"r:%d"}`, variation.ID))
	preview, err = db.PreviewRecordDates(ctx, p.ID, done.ID, moved)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ApplyRecordDates(ctx, p.ID, done.ID, moved, preview.Token); err != nil {
		t.Fatal(err)
	}
	history, err := db.RecordHistory(ctx, p.ID, done.ID)
	found := false
	for _, h := range history {
		found = found || h.Field == "baseline" && h.Old == "2027-03-23" && h.New == "2027-05-01" && h.Source == fmt.Sprintf("r:%d", variation.ID)
	}
	if err != nil || !found {
		t.Fatalf("history: %+v %v", history, err)
	}
}

func TestNewRuleWithUnknownBaseKeepsDates(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	p := projectTest(t, db, "keep")
	r := addRecord(t, db, p.ID, `{"kind":"milestone","title":"M","baseline":"2027-01-01","due":"2027-02-01"}`)
	got, err := db.UpdateRecord(ctx, p.ID, r.ID, patch(t, `{"date_rule":{"after":"event:Go-Live","n":5,"unit":"calendar","dir":"after"}}`))
	if err != nil || got.Baseline != "2027-01-01" || got.Due != "2027-02-01" {
		t.Fatal(got.Baseline, got.Due, err)
	}
}

func TestDateRuleCircleIsRefused(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	p := projectTest(t, db, "circle")
	a := addRecord(t, db, p.ID, `{"kind":"milestone","title":"A"}`)
	b := addRecord(t, db, p.ID, fmt.Sprintf(`{"kind":"milestone","title":"B","date_rule":{"after":"r:%d","n":1,"unit":"week","dir":"after"}}`, a.ID))
	if _, err := db.UpdateRecord(ctx, p.ID, a.ID, patch(t, fmt.Sprintf(`{"date_rule":{"after":"r:%d","n":1,"unit":"month","dir":"after"}}`, b.ID))); err == nil {
		t.Fatal("circle accepted")
	}
	if err := db.DeleteRecord(ctx, p.ID, a.ID); err == nil {
		t.Fatal("deleted the base of a rule")
	}
}

func TestRepeatingObligationAndClosedStatuses(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	p := projectTest(t, db, "repeat")
	r := addRecord(t, db, p.ID, `{"kind":"obligation","title":"Report","due":"2027-01-05","repeat":{"mode":"monthly_day","day":5}}`)
	if r.NoticeDays != 14 || r.Baseline != "2027-01-05" {
		t.Fatalf("defaults: %+v", r)
	}
	for range 2 {
		if _, err := db.UpdateRecord(ctx, p.ID, r.ID, patch(t, `{"status":"met","done_on":"2027-01-04"}`)); err != nil {
			t.Fatal(err)
		}
		got, err := db.UpdateRecord(ctx, p.ID, r.ID, patch(t, `{"status":"open"}`))
		if err != nil || got.DoneOn != "" || got.ClosedAt != "" {
			t.Fatal("reopen:", got.DoneOn, err)
		}
	}
	list, err := db.Records(ctx, core.RecordFilter{ProjectID: p.ID, Kind: "obligation"})
	if err != nil || len(list) != 2 || list[1].Due != "2027-02-05" || list[1].Status != "open" {
		t.Fatalf("next: %+v %v", list, err)
	}
	// Approved payments are unpaid, so still open; approved deliverables are closed.
	addRecord(t, db, p.ID, `{"kind":"payment","title":"P1","status":"approved","amount":"2760000","direction":"in"}`)
	addRecord(t, db, p.ID, `{"kind":"deliverable","title":"D1","status":"approved"}`)
	open, err := db.Records(ctx, core.RecordFilter{ProjectID: p.ID, Status: "open"})
	if err != nil || len(open) != 3 {
		t.Fatalf("open: %+v %v", open, err)
	}
	for _, bad := range []string{`{"kind":"payment","title":"x","amount":"2,760,000"}`, `{"kind":"payment","title":"x","amount":"1e6"}`,
		`{"kind":"milestone","title":"x","done_on":"2027-01-01"}`, `{"kind":"term","title":"x","status":"paid"}`,
		`{"kind":"task","title":"x","repeat":{"mode":"weekly"}}`, `{"kind":"milestone","title":"x","date_rule":{"after":"r:999","n":1,"unit":"calendar","dir":"after"}}`} {
		if _, err := db.CreateRecord(ctx, p.ID, patch(t, bad)); err == nil {
			t.Error("accepted", bad)
		}
	}
}

// Minutes say the data comes on 10 January. A later Go-Live forecast must move
// computed dates only, never that one.
func TestStatedForecastIsNotRecomputed(t *testing.T) {
	db, _ := openTest(t)
	p := projectTest(t, db, "stated")
	live := addRecord(t, db, p.ID, `{"kind":"milestone","title":"Go-Live","baseline":"2027-02-21"}`)
	rule := fmt.Sprintf(`"date_rule":{"after":"r:%d","n":60,"unit":"calendar","dir":"before"}`, live.ID)
	stated := addRecord(t, db, p.ID, `{"kind":"obligation","title":"Patient data","due":"2027-01-10",`+rule+`}`)
	computed := addRecord(t, db, p.ID, `{"kind":"obligation","title":"Test data",`+rule+`}`)
	for _, step := range []struct{ due, computed string }{{"2027-03-04", "2027-01-03"}, {"2027-03-10", "2027-01-09"}} {
		change := patch(t, `{"due":"`+step.due+`"}`)
		preview, err := db.PreviewRecordDates(context.Background(), p.ID, live.ID, change)
		if err != nil || len(preview.Moves) != 1 || preview.Moves[0].RecordID != computed.ID {
			t.Fatalf("preview: %+v %v", preview, err)
		}
		if _, err := db.ApplyRecordDates(context.Background(), p.ID, live.ID, change, preview.Token); err != nil {
			t.Fatal(err)
		}
		if got := record(t, db, p.ID, stated.ID); got.Due != "2027-01-10" || got.Baseline != "2026-12-23" {
			t.Fatalf("stated forecast changed: baseline %s, due %s", got.Baseline, got.Due)
		}
		if got := record(t, db, p.ID, computed.ID); got.Due != step.computed {
			t.Fatalf("computed forecast: %s, want %s", got.Due, step.computed)
		}
	}
}
