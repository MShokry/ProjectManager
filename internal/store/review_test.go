package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"projectmanager/internal/core"
	"projectmanager/internal/insight"
)

type setupRun struct {
	t   *testing.T
	db  *DB
	pid int64
	id  int64
	ref map[string]string // clause number+title -> ref
}

func startReview(t *testing.T, db *DB, pid int64, docs ...int64) setupRun {
	t.Helper()
	run, err := db.StartSetup(context.Background(), pid, docs, "s")
	if err != nil {
		t.Fatal(err)
	}
	z := setupRun{t, db, pid, run.ID, map[string]string{}}
	for _, c := range run.Unread {
		z.ref[c.Title+"/"+c.Number] = c.Ref
	}
	return z
}
func (z setupRun) submit(in ...core.SetupInput) {
	z.t.Helper()
	if _, err := z.db.SubmitSetup(context.Background(), z.pid, z.id, "s", 1, in); err != nil {
		z.t.Fatal(err)
	}
}
func (z setupRun) finish() {
	z.t.Helper()
	ctx := context.Background()
	if err := z.db.FinishSetupBatch(ctx, z.pid, z.id, "s", 1, 0.1, true); err != nil {
		z.t.Fatal(err)
	}
	if err := z.db.FinishSetup(ctx, z.pid, z.id, "s", "review", ""); err != nil {
		z.t.Fatal(err)
	}
}
func (z setupRun) acceptAll() {
	z.t.Helper()
	if _, err := z.db.DecideSetup(context.Background(), z.pid, z.id, core.SetupDecision{Action: "accept_all", OurParty: "Us"}); err != nil {
		z.t.Fatal(err)
	}
}
func setupInput(t *testing.T, key, group, fields, ref, quote string) core.SetupInput {
	return core.SetupInput{Key: key, Group: group, Fields: patch(t, fields), Ref: ref, Quote: quote}
}

func (z setupRun) items() map[string]core.SetupItem {
	z.t.Helper()
	list, err := z.db.SetupItems(context.Background(), z.pid, z.id)
	if err != nil {
		z.t.Fatal(err)
	}
	out := map[string]core.SetupItem{}
	for _, it := range list {
		out[it.Key] = it
	}
	return out
}

func records(t *testing.T, db *DB, pid int64) []core.Record {
	t.Helper()
	rs, err := db.AllRecords(context.Background(), pid)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

func newRecord(t *testing.T, db *DB, pid int64, js string) core.Record {
	t.Helper()
	r, err := db.CreateRecord(context.Background(), pid, patch(t, js))
	if err != nil {
		t.Fatal(js, err)
	}
	return r
}

func TestSetupUncheckedValuesAreWarned(t *testing.T) {
	db, _ := openTest(t)
	p := projectTest(t, db, "u")
	lines := []string{
		"1 This Contract is signed on 6 September 2026.",
		"2 The price is EGP 18.4 million.",
		"3 The Contractor shall give notice within 14 days after the Commencement Date 6 September 2026.",
		"4 Payment within 6 weeks of the invoice.",
		"5 Damages are USD 5,000 per day.",
		"6 The Contractor sends a report on the last Thursday of each month.",
		"7 Warranty is 2 years.",
		"8 Payment within 30 Business Days of the invoice.",
	}
	d := addDoc(t, db, p.ID, "Contract.txt", lines...)
	z := startReview(t, db, p.ID, d)
	r := func(n string) string { return z.ref["Contract/"+n] }
	q := func(i int) string { return lines[i-1][2:] }
	zero := setupInput(t, "zero", "duties", `{"title":"Give notice N=0"}`, r("3"), q(3))
	zero.Rule = &core.DateRule{After: "2026-09-06", N: 0, Unit: "calendar", Dir: "after"}
	back := setupInput(t, "back", "duties", `{"title":"Give notice backwards"}`, r("3"), q(3))
	back.Rule = &core.DateRule{After: "2026-09-06", N: 14, Unit: "calendar", Dir: "before"}
	z.submit(
		setupInput(t, "price", "terms", `{"title":"Price","term_key":"price","amount":"18.4","currency":"EGP"}`, r("2"), q(2)),
		zero, back,
		setupInput(t, "weeks", "terms", `{"title":"Term","term_key":"payment_days","value":"6","unit":"days"}`, r("4"), q(4)),
		setupInput(t, "business", "terms", `{"title":"Term b","term_key":"payment_days","value":"30","unit":"days"}`, r("8"), q(8)),
		setupInput(t, "usd", "terms", `{"title":"Damages","term_key":"ld_amount","amount":"5000","currency":"EGP"}`, r("5"), q(5)),
		setupInput(t, "report", "duties", `{"title":"Report","repeat":{"mode":"monthly_last_weekday","weekday":0}}`, r("6"), q(6)),
		setupInput(t, "weekly", "duties", `{"title":"Weekly report","repeat":{"mode":"weekly"}}`, r("6"), q(6)),
		setupInput(t, "warranty", "terms", `{"title":"Warranty","term_key":"warranty_months","value":"2","unit":"months"}`, r("7"), q(7)),
	)
	z.finish()
	items := z.items()
	for key, code := range map[string]string{"price": "check_number", "zero": "check_number", "back": "check_", "weeks": "check_unit",
		"business": "check_unit", "usd": "check_currency", "report": "check_weekday", "weekly": "needs_first_date", "warranty": "check_unit"} {
		if !slices.ContainsFunc(items[key].Warnings, func(w core.SetupWarning) bool { return strings.HasPrefix(w.Code, code) }) {
			t.Errorf("%s: warnings %v, want %s", key, items[key].Warnings, code)
		}
	}
	z.acceptAll()
	if rs := records(t, db, p.ID); len(rs) != 0 {
		t.Errorf("accept all saved unsure values: %+v", rs)
	}
}

func TestSetupKeepsThePercent(t *testing.T) {
	db, _ := openTest(t)
	p := projectTest(t, db, "pc")
	d := addDoc(t, db, p.ID, "Contract.txt", "1 Contract signed on 6 September 2026.", "2 Damages are limited to 8% of the Contract Price.")
	z := startReview(t, db, p.ID, d)
	it := setupInput(t, "ld_cap", "terms", `{"title":"Damages limit","term_key":"ld_cap"}`, z.ref["Contract/2"], "Damages are limited to 8% of the Contract Price.")
	it.Percent = "8"
	z.submit(it)
	z.finish()
	z.acceptAll()
	if rs := records(t, db, p.ID); len(rs) != 1 || rs[0].Value != "8" || rs[0].Unit != "%" {
		t.Errorf("records %+v", rs)
	}
}

func TestSetupOneTermForAKnownKey(t *testing.T) {
	db, _ := openTest(t)
	p := projectTest(t, db, "dk")
	c := addDoc(t, db, p.ID, "Contract.txt", "1 Contract signed on 6 September 2026.", "2 Damages are limited to 10%.")
	a := addDoc(t, db, p.ID, "Amendment 1.txt", "1 Amendment signed on 6 October 2026.", "2 Clause 2 is replaced: damages are limited to 8%.")
	z := startReview(t, db, p.ID, c, a)
	z.submit(setupInput(t, "ld_cap", "terms", `{"title":"Damages limit","term_key":"ld_cap","value":"10","unit":"%"}`, z.ref["Contract/2"], "Damages are limited to 10%."),
		setupInput(t, "damages_limit", "terms", `{"title":"Damages limit","term_key":"ld_cap","value":"8","unit":"%"}`, z.ref["Amendment 1/2"], "damages are limited to 8%."))
	z.finish()
	z.acceptAll()
	rs := records(t, db, p.ID)
	if term, _ := insight.Term(rs, "ld_cap"); len(rs) != 1 || term.Value != "8" {
		t.Errorf("records %+v", rs)
	}
}

func TestSetupAmendmentReadLater(t *testing.T) {
	for _, only := range []bool{false, true} {
		db, _ := openTest(t)
		p := projectTest(t, db, "al")
		c := addDoc(t, db, p.ID, "Contract.txt", "1 Contract signed on 6 September 2026.", "2 Damages are limited to 10%.")
		contract := func(z setupRun) core.SetupInput {
			return setupInput(t, "ld_cap", "terms", `{"title":"Damages limit","term_key":"ld_cap","value":"10","unit":"%"}`, z.ref["Contract/2"], "Damages are limited to 10%.")
		}
		z := startReview(t, db, p.ID, c)
		z.submit(contract(z))
		z.finish()
		z.acceptAll()
		a := addDoc(t, db, p.ID, "Amendment 1.txt", "1 Amendment signed on 6 October 2026.", "2 Clause 2 is replaced: damages are limited to 8%.")
		docs := []int64{c, a}
		if only {
			docs = docs[1:]
		}
		z = startReview(t, db, p.ID, docs...)
		items := []core.SetupInput{setupInput(t, "cap_new", "terms", `{"title":"Damages limit","term_key":"ld_cap","value":"8","unit":"%"}`, z.ref["Amendment 1/2"], "damages are limited to 8%.")}
		if !only {
			items = append(items, contract(z))
		}
		z.submit(items...)
		z.finish()
		change := z.items()["cap_new"]
		if change.State == "superseded" || !has(change, "differs_from_record") {
			t.Fatalf("only=%v: the change is hidden: %+v", only, change)
		}
		if _, err := db.DecideSetup(context.Background(), p.ID, z.id, core.SetupDecision{Action: "accept", ItemID: change.ID, OurParty: "Us"}); err != nil {
			t.Fatal(err)
		}
		if term, _ := insight.Term(records(t, db, p.ID), "ld_cap"); term.Value != "8" {
			t.Errorf("only=%v: the app uses %q", only, term.Value)
		}
	}
}

func TestSetupEditedForecastKeepsTheContractDate(t *testing.T) {
	db, _ := openTest(t)
	p := projectTest(t, db, "ef")
	d := addDoc(t, db, p.ID, "Contract.txt", "1 Contract signed on 6 September 2026.", "2 Completion within 180 days after 24 September 2026.")
	z := startReview(t, db, p.ID, d)
	it := setupInput(t, "completion", "dates", `{"title":"Completion"}`, z.ref["Contract/2"], "Completion within 180 days after 24 September 2026.")
	it.Rule = &core.DateRule{After: "2026-09-24", N: 180, Unit: "calendar", Dir: "after"}
	z.submit(it)
	z.finish()
	due := "2027-04-13"
	if _, err := db.DecideSetup(context.Background(), p.ID, z.id, core.SetupDecision{Action: "edit", ItemID: z.items()["completion"].ID, OurParty: "Us", Fields: core.RecordPatch{Due: &due}}); err != nil {
		t.Fatal(err)
	}
	if rs := records(t, db, p.ID); len(rs) != 1 || rs[0].Baseline != "2027-03-23" || rs[0].Due != due || rs[0].DateRule == nil {
		t.Errorf("records %+v", rs)
	}
}

func TestSetupUnsignedAmendmentAddsNothingByItself(t *testing.T) {
	db, _ := openTest(t)
	p := projectTest(t, db, "ua")
	c := addDoc(t, db, p.ID, "Contract.txt", "1 Contract signed on 6 September 2026.")
	a := addDoc(t, db, p.ID, "Amendment 2 DRAFT.txt", "1 Draft amendment, not signed.", "2 Extra payment of EGP 900,000 on 1 March 2027.")
	z := startReview(t, db, p.ID, c, a)
	z.submit(setupInput(t, "extra", "payments", `{"title":"Extra payment","amount":"900000","currency":"EGP","direction":"in","baseline":"2027-03-01"}`, z.ref["Amendment 2 DRAFT/2"], "Extra payment of EGP 900,000 on 1 March 2027."))
	z.finish()
	if it := z.items()["extra"]; !has(it, "looks_unsigned") {
		t.Errorf("warnings %v", it.Warnings)
	}
	z.acceptAll()
	if rs := records(t, db, p.ID); len(rs) != 0 {
		t.Errorf("records %+v", rs)
	}
}

func TestSetupLooksForTheSignatureAtTheEnd(t *testing.T) {
	db, _ := openTest(t)
	p := projectTest(t, db, "lc")
	filler := strings.Repeat("The parties agree on many ordinary words here. ", 60)
	bodies := []string{"1 This Contract is dated 1 September 2026."}
	for range 14 {
		bodies = append(bodies, "2 "+filler)
	}
	bodies = append(bodies, "3 Signed by both parties on 6 September 2026.")
	for _, c := range []struct {
		name, first, last string
		unsigned          bool
	}{
		{"Contract.txt", bodies[0], bodies[len(bodies)-1], false},
		{"Contract B.txt", "1 This Contract was signed on 1 September 2026 by the parties named below.", "3 Signature date: ____", true},
	} {
		bodies[0], bodies[len(bodies)-1] = c.first, c.last
		d := addDoc(t, db, p.ID, c.name, bodies...)
		e, err := db.EstimateSetup(context.Background(), p.ID, []int64{d})
		if err != nil || e.LooksUnsigned != c.unsigned {
			t.Errorf("%s: looks unsigned %v %v", c.name, e.LooksUnsigned, err)
		}
	}
}

func TestSetupSecondRunWithOtherNames(t *testing.T) {
	db, _ := openTest(t)
	p := projectTest(t, db, "sr")
	d := addDoc(t, db, p.ID, "Contract.txt", "1 Contract signed on 6 September 2026.", "2 Two instalments of EGP 500 each, on Go-Live and on Completion.")
	read := func(a, b string) setupRun {
		z := startReview(t, db, p.ID, d)
		f := func(key, title string) core.SetupInput {
			return setupInput(t, key, "payments", `{"title":"`+title+`","amount":"500","currency":"EGP","direction":"in"}`, z.ref["Contract/2"], "Two instalments of EGP 500 each, on Go-Live and on Completion.")
		}
		z.submit(f("p1", a), f("p2", b))
		z.finish()
		z.acceptAll()
		return z
	}
	read("Payment on Go-Live", "Payment on Completion")
	z := read("Go-Live instalment", "Completion instalment")
	for key, it := range z.items() {
		if !has(it, "maybe_recorded") {
			t.Errorf("%s: warnings %v", key, it.Warnings)
		}
	}
	if n := len(records(t, db, p.ID)); n != 2 {
		t.Errorf("%d records", n)
	}
}

func TestSetupReadMoreShowsAConflict(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	p := projectTest(t, db, "rm")
	d := addDoc(t, db, p.ID, "Contract.txt", "1 Contract signed on 6 September 2026.", "2 Payment within 30 days.", "3 Special conditions: payment within 60 days.")
	z := startReview(t, db, p.ID, d)
	// The first pass leaves clause 3 unread.
	if _, err := db.db.Exec("UPDATE setup_clauses SET batch=0 WHERE run_id=? AND ref=?", z.id, z.ref["Contract/3"]); err != nil {
		t.Fatal(err)
	}
	z.submit(setupInput(t, "payment_days", "terms", `{"title":"Payment term","term_key":"payment_days","value":"30","unit":"days"}`, z.ref["Contract/2"], "Payment within 30 days."))
	z.finish()
	z.acceptAll()
	if _, err := db.ReadMoreSetup(ctx, p.ID, z.id, nil, "s"); err != nil {
		t.Fatal(err)
	}
	z.submit(setupInput(t, "payment_days_special", "terms", `{"title":"Payment term","term_key":"payment_days","value":"60","unit":"days"}`, z.ref["Contract/3"], "payment within 60 days."))
	z.finish()
	if it := z.items()["payment_days_special"]; it.State == "superseded" || it.Decision != "pending" || len(it.Warnings) == 0 {
		t.Errorf("the conflict is hidden: %+v", it)
	}
	if run, err := db.SetupStatus(ctx, p.ID, z.id); err != nil || run.CostUSD < 0.19 {
		t.Errorf("cost %v %v", run.CostUSD, err)
	}
}

func TestNewHolidaysMoveRuleDates(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	p := projectTest(t, db, "hol")
	newRecord(t, db, p.ID, `{"kind":"milestone","title":"Base","baseline":"2026-11-22"}`)
	o := newRecord(t, db, p.ID, `{"kind":"obligation","title":"Duty","date_rule":{"after":"r:1","n":10,"unit":"business","dir":"after"}}`)
	p.Holidays = []string{"2026-11-24", "2026-11-25"}
	preview, err := db.PreviewCalendar(ctx, p)
	if err != nil || len(preview.Moves) == 0 {
		t.Fatal(preview, err)
	}
	if _, err := db.UpdateProject(ctx, p); err == nil {
		t.Error("dates moved without the preview")
	}
	if _, err := db.ApplyCalendar(ctx, p, preview.Token); err != nil {
		t.Fatal(err)
	}
	if after, err := db.Record(ctx, p.ID, o.ID); err != nil || after.Baseline <= o.Baseline {
		t.Errorf("before %s after %s %v", o.Baseline, after.Baseline, err)
	}
}

func TestRuleCannotMoveABaselineWithoutASource(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	p := projectTest(t, db, "byp")
	m := newRecord(t, db, p.ID, `{"kind":"milestone","title":"Completion","baseline":"2026-12-01"}`)
	_, err := db.UpdateRecord(ctx, p.ID, m.ID, patch(t, `{"date_rule":{"after":"2027-06-01","n":0,"unit":"calendar","dir":"after"}}`))
	if got, _ := db.Record(ctx, p.ID, m.ID); err == nil || got.Baseline != "2026-12-01" {
		t.Errorf("baseline %s error %v", got.Baseline, err)
	}
}

func TestLateRepeatDoesNotSkipAMonth(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	p := projectTest(t, db, "rep")
	o := newRecord(t, db, p.ID, `{"kind":"obligation","title":"Monthly report","baseline":"2026-10-31","repeat":{"mode":"monthly_day","day":31}}`)
	for _, js := range []string{`{"due":"2026-11-03"}`, `{"status":"met","done_on":"2026-11-03"}`} {
		if _, err := db.UpdateRecord(ctx, p.ID, o.ID, patch(t, js)); err != nil {
			t.Fatal(err)
		}
	}
	rs := records(t, db, p.ID)
	if len(rs) != 2 || !slices.ContainsFunc(rs, func(r core.Record) bool { return r.ID != o.ID && r.Baseline == "2026-11-30" }) {
		t.Errorf("records %+v", rs)
	}
}

func TestSundayIsKeptInARepeat(t *testing.T) {
	b, err := json.Marshal(core.Repeat{Mode: "monthly_last_weekday", Weekday: 0})
	if err != nil || !strings.Contains(string(b), `"weekday":0`) {
		t.Errorf("%s %v", b, err)
	}
}

func TestInvoicedPaymentsAgreeEverywhere(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	p := projectTest(t, db, "inv")
	for _, js := range []string{
		`{"kind":"term","title":"Payment term","term_key":"payment_days","value":"30","unit":"days"}`,
		`{"kind":"payment","title":"INV late","amount":"100","currency":"EGP","direction":"in","status":"invoiced","invoiced_on":"2026-11-01"}`,
		`{"kind":"payment","title":"INV not late","amount":"200","currency":"EGP","direction":"in","status":"invoiced","baseline":"2026-12-01","invoiced_on":"2026-12-15"}`,
		`{"kind":"payment","title":"INV old forecast later","amount":"300","currency":"EGP","direction":"in","status":"invoiced","baseline":"2026-11-10","due":"2027-02-01","invoiced_on":"2026-10-11"}`,
	} {
		newRecord(t, db, p.ID, js)
	}
	want := []string{"INV late", "INV old forecast later"}
	if sums, err := db.Summaries(ctx, "2026-12-25"); err != nil || sums[0].Overdue != len(want) {
		t.Errorf("summary %+v %v", sums, err)
	}
	report, err := db.ReportSections(ctx, p.ID, "2026-12-25", "2026-12-18")
	var titles []string
	for _, r := range report.Overdue {
		titles = append(titles, r.Title)
	}
	slices.Sort(titles)
	if err != nil || !slices.Equal(titles, want) {
		t.Errorf("report %v %v", titles, err)
	}
	for _, l := range insight.BuildCharts(p, records(t, db, p.ID), "2026-12-25").Payments[0].Lines {
		if (l.Date < "2026-12-25") != (l.Title != "INV not late") {
			t.Errorf("chart %+v", l)
		}
	}
}

func TestEveryUpgradeKeepsItsOwnCopy(t *testing.T) {
	ctx := context.Background()
	path := oldDatabase(t, 2)
	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	open := func() {
		db, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		db.Close()
	}
	open()
	// The old database is restored and used with the old program for a while.
	os.Remove(path + "-wal")
	os.Remove(path + "-shm")
	if err := os.WriteFile(path, old, 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", databaseURL(path, "rw", true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("UPDATE records SET title='written after rollback' WHERE id=31"); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	open()
	kept, err := sql.Open("sqlite", databaseURL(UpgradeCopy(path), "ro", false))
	if err != nil {
		t.Fatal(err)
	}
	defer kept.Close()
	var title string
	if err := kept.QueryRow("SELECT title FROM records WHERE id=31").Scan(&title); err != nil || title != "written after rollback" {
		t.Errorf("copy %s holds %q %v", UpgradeCopy(path), title, err)
	}
}

func TestOpensAtTheSameTimeKeepTheOldCopy(t *testing.T) {
	ctx := context.Background()
	for round := range 10 {
		path := oldDatabase(t, 2)
		start, done := make(chan struct{}), make(chan error, 4)
		for range 4 {
			go func() {
				<-start
				db, err := Open(ctx, path)
				if err == nil {
					db.Close()
				}
				done <- err
			}()
		}
		close(start)
		for range 4 {
			if err := <-done; err != nil {
				t.Log("open:", err)
			}
		}
		if v, err := InspectSchema(ctx, UpgradeCopy(path)); err != nil || v != 2 {
			t.Fatalf("round %d: copy schema %d %v", round, v, err)
		}
		if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".upgrade-*")); len(left) > 0 {
			t.Errorf("left %v", left)
		}
	}
}
