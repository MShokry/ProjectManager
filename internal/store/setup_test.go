package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"projectmanager/internal/core"
)

// addDoc indexes one document with one part per body and returns its id.
func addDoc(t *testing.T, db *DB, pid int64, name string, bodies ...string) int64 {
	t.Helper()
	var chunks []core.Chunk
	for i, body := range bodies {
		clause, _, _ := strings.Cut(body, " ")
		chunks = append(chunks, core.Chunk{Body: body, Locator: fmt.Sprint("part ", i), Clause: clause})
	}
	err := db.ReplaceFile(context.Background(), FileState{}, FileState{Document: core.Document{ProjectID: pid, Source: "docs", RelPath: name,
		Title: strings.TrimSuffix(name, ".txt"), Ext: ".txt", Status: "ready"}, Hash: name}, chunks)
	if err != nil {
		t.Fatal(err)
	}
	docs, err := db.Documents(context.Background(), pid)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range docs {
		if d.RelPath == name {
			return d.ID
		}
	}
	t.Fatal("not indexed")
	return 0
}

func has(it core.SetupItem, code string) bool {
	return slices.ContainsFunc(it.Warnings, func(w core.SetupWarning) bool { return w.Code == code })
}

func TestSetupChecksStopWrongDatesAndAmounts(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	p := projectTest(t, db, "checks")
	body := "1 This Contract is signed on 1 March 2026. The price is EGP 1,000. Warranty 12 months after signature. " +
		"Pay 50% (EGP 500) within 10 days after signature. Ahmed Ali delivers the plan within 5 days after signature. Test within 3 Business Days after signature."
	doc := addDoc(t, db, p.ID, "Contract.txt", body)
	run, err := db.StartSetup(ctx, p.ID, []int64{doc}, "s")
	if err != nil {
		t.Fatal(err)
	}
	batch, err := db.SetupBatch(ctx, p.ID, run.ID, "s", 1)
	if err != nil || len(batch) != 1 {
		t.Fatal(batch, err)
	}
	ref := batch[0].Ref
	item := func(key, group, fields, quote, more string) core.SetupInput {
		in := core.SetupInput{Key: key, Group: group, Ref: ref, Quote: quote, Fields: patch(t, fields)}
		if more != "" {
			p := patch(t, `{"date_rule":`+more+`}`)
			in.Rule = p.DateRule
		}
		return in
	}
	after := func(n int, unit string) string {
		return fmt.Sprintf(`{"after":"2026-03-01","n":%d,"unit":%q,"dir":"after"}`, n, unit)
	}
	signed := "This Contract is signed on 1 March 2026. The price is EGP 1,000. Warranty 12 months after signature."
	inputs := []core.SetupInput{
		item("a", "dates", `{"title":"Wrong unit"}`, signed, after(12, "calendar")),
		item("b", "terms", `{"title":"Wrong amount","amount":"2000"}`, "The price is EGP 1,000.", ""),
		item("c", "terms", `{"title":"Invented quote","value":"7"}`, "Damages are 7 percent", ""),
		item("d", "dates", `{"title":"Wrong date","baseline":"2026-03-02"}`, "This Contract is signed on 1 March 2026.", ""),
		item("e", "duties", `{"title":"Plan","owner":"Mona Said"}`, "Ahmed Ali delivers the plan within 5 days after signature.", ""),
		item("f", "duties", `{"title":"Named","owner":"Ahmed Ali"}`, "Ahmed Ali delivers the plan within 5 days after signature.", ""),
		item("g", "duties", `{"title":"Calendar for business"}`, "Test within 3 Business Days after signature.", after(3, "calendar")),
		item("h", "duties", `{"title":"Backwards"}`, "Ahmed Ali delivers the plan within 5 days after signature.", `{"after":"2026-03-01","n":5,"unit":"calendar","dir":"before"}`),
		item("i", "terms", `{"title":"Penalty EGP 9,000"}`, "The price is EGP 1,000.", ""),
		item("j", "payments", `{"title":"Half","amount":"500"}`, "Pay 50% (EGP 500) within 10 days after signature.", ""),
		item("price", "terms", `{"title":"Price","term_key":"price","amount":"1000"}`, "The price is EGP 1,000.", ""),
	}
	inputs[9].Percent = "50"
	if n, err := db.SubmitSetup(ctx, p.ID, run.ID, "s", 1, inputs); err != nil || n != len(inputs) {
		t.Fatal(n, err)
	}
	if n, err := db.SubmitSetup(ctx, p.ID, run.ID, "s", 1, inputs[:2]); err != nil || n != 0 {
		t.Fatal("repeated items were saved again", n, err)
	}
	for _, bad := range [][]core.SetupInput{nil, make([]core.SetupInput, 41)} {
		if _, err := db.SubmitSetup(ctx, p.ID, run.ID, "s", 1, bad); err == nil {
			t.Fatal("accepted", len(bad))
		}
	}
	if _, err := db.SubmitSetup(ctx, p.ID, run.ID, "other", 1, inputs[:1]); err == nil {
		t.Fatal("another session submitted")
	}
	if _, err := db.DecideSetup(ctx, p.ID, run.ID, core.SetupDecision{Action: "accept_all", OurParty: "Us"}); err == nil {
		t.Fatal("decided while running")
	}
	// Everything survives a restart.
	if err := db.RecoverSetupRuns(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := db.SetupStatus(ctx, p.ID, run.ID)
	if err != nil || got.State != "error" || len(got.Unread) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	items, err := db.SetupItems(ctx, p.ID, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]core.SetupItem{}
	for _, it := range items {
		byKey[it.Key] = it
	}
	for key, code := range map[string]string{"a": "check_unit", "b": "check_number", "c": "quote_not_found", "d": "check_number",
		"e": "suggested_owner", "g": "check_unit", "h": "check_unit", "i": "check_number", "j": "payment_amount_difference"} {
		if !has(byKey[key], code) {
			t.Errorf("%s: want %s, got %+v", key, code, byKey[key].Warnings)
		}
	}
	if !has(byKey["j"], "payment_percent_difference") || len(byKey["f"].Warnings) != 0 || *byKey["e"].Fields.Owner != "" {
		t.Error(byKey["j"].Warnings, byKey["f"].Warnings)
	}
	items, err = db.DecideSetup(ctx, p.ID, run.ID, core.SetupDecision{Action: "accept_all", OurParty: "Us"})
	if err != nil {
		t.Fatal(err)
	}
	records, err := db.Records(ctx, core.RecordFilter{ProjectID: p.ID})
	if err != nil || len(records) != 2 {
		t.Fatalf("only the two clean rows may be accepted: %+v %v", records, err)
	}
	// A rejected row stays rejected; an edited date is the user's and is kept.
	if _, err := db.DecideSetup(ctx, p.ID, run.ID, core.SetupDecision{Action: "reject", ItemID: byKey["b"].ID}); err != nil {
		t.Fatal(err)
	}
	items, err = db.DecideSetup(ctx, p.ID, run.ID, core.SetupDecision{Action: "edit", ItemID: byKey["a"].ID, Fields: patch(t, `{"baseline":"2027-03-01"}`)})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Key == "a" {
			r := record(t, db, p.ID, it.RecordID)
			if r.Baseline != "2027-03-01" || r.DateRule != nil {
				t.Fatalf("edited: %+v", r)
			}
		}
	}
	if _, err := db.DecideSetup(ctx, p.ID, run.ID, core.SetupDecision{Action: "accept", ItemID: byKey["b"].ID}); err == nil {
		t.Fatal("accepted a rejected row")
	}
}

// Minutes can report what happened, never change what was agreed.
func TestSetupReportsDoNotChangeTheContract(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	p := projectTest(t, db, "sources")
	contract := addDoc(t, db, p.ID, "Contract.txt", "1 Signed on 1 March 2026. The price is EGP 1,000.")
	second := addDoc(t, db, p.ID, "Contract annex.txt", "2 Signed on 2 March 2026. The price is EGP 3,000.")
	minutes := addDoc(t, db, p.ID, "Minutes.txt", "3 The price was said to be EGP 2,000.")
	run, err := db.StartSetup(ctx, p.ID, []int64{contract, second, minutes}, "s")
	if err != nil {
		t.Fatal(err)
	}
	batch, err := db.SetupBatch(ctx, p.ID, run.ID, "s", 1)
	if err != nil || len(batch) != 3 || batch[2].Type != "minutes" {
		t.Fatalf("%+v %v", batch, err)
	}
	price := func(c core.SetupClause, amount, quote string) core.SetupInput {
		return core.SetupInput{Key: "price", Group: "terms", Ref: c.Ref, Quote: quote, Fields: patch(t, `{"title":"Price","amount":"`+amount+`"}`)}
	}
	submit := func(in ...core.SetupInput) []core.SetupItem {
		t.Helper()
		if _, err := db.SubmitSetup(ctx, p.ID, run.ID, "s", 1, in); err != nil {
			t.Fatal(err)
		}
		items, err := db.SetupItems(ctx, p.ID, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	items := submit(price(batch[2], "2000", "The price was said to be EGP 2,000."), price(batch[0], "1000", "The price is EGP 1,000."))
	if items[0].State != "superseded" || items[1].State != "ready" || !has(items[1], "other_source_differs") || *items[1].Fields.Amount != "1000" {
		t.Fatalf("%+v", items)
	}
	// Two contract values conflict; the user chooses and the other is kept in the text.
	items = submit(price(batch[1], "3000", "The price is EGP 3,000."))
	if items[1].State != "conflict" || items[2].State != "conflict" || len(items[2].Alternatives) != 1 {
		t.Fatalf("%+v", items)
	}
	if err := db.FinishSetup(ctx, p.ID, run.ID, "s", "review", ""); err != nil {
		t.Fatal(err)
	}
	items, err = db.DecideSetup(ctx, p.ID, run.ID, core.SetupDecision{Action: "accept", ItemID: items[2].ID, OurParty: "Us"})
	if err != nil {
		t.Fatal(err)
	}
	r := record(t, db, p.ID, items[2].RecordID)
	if r.Amount != "3000" || !strings.Contains(r.Body, "EGP 1,000") || items[1].Decision != "rejected" {
		t.Fatalf("%+v %s", r, items[1].Decision)
	}
}

func TestSetupReadsAtMost96000Characters(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t)
	p := projectTest(t, db, "long")
	var bodies []string
	for i := range 200 {
		text := fmt.Sprintf("%d.1 Background wording. ", i+1)
		if i%5 == 0 {
			text = fmt.Sprintf("%d.1 Payment of 10%% within 30 days. ", i+1)
		}
		bodies = append(bodies, text+strings.Repeat("general text ", 75))
	}
	doc := addDoc(t, db, p.ID, "Contract.txt", bodies...)
	e, err := db.EstimateSetup(ctx, p.ID, []int64{doc})
	if err != nil {
		t.Fatal(err)
	}
	if e.Characters < 200000 || e.SendCharacters > 96000 || e.SendCharacters < 90000 || e.Batches != 4 || !e.LooksUnsigned || e.ClauseList == "" || len([]rune(e.ClauseList)) > 4000 {
		t.Fatalf("%d %d %d %v %d", e.Characters, e.SendCharacters, e.Batches, e.LooksUnsigned, len(e.ClauseList))
	}
	run, err := db.StartSetup(ctx, p.ID, []int64{doc}, "s")
	if err != nil {
		t.Fatal(err)
	}
	sent := map[string]bool{}
	for batch := 1; batch <= 4; batch++ {
		clauses, err := db.SetupBatch(ctx, p.ID, run.ID, "s", batch)
		if err != nil {
			t.Fatal(err)
		}
		size := 0
		for _, c := range clauses {
			size += c.Chars
			sent[c.Ref] = true
		}
		if size > 24000 {
			t.Fatal("batch too large", size)
		}
		if err := db.FinishSetupBatch(ctx, p.ID, run.ID, "s", batch, 0.1, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.FinishSetup(ctx, p.ID, run.ID, "s", "review", ""); err != nil {
		t.Fatal(err)
	}
	got, err := db.SetupStatus(ctx, p.ID, run.ID)
	if err != nil || len(got.Unread)+len(sent) != 200 || len(got.Unread) < 100 {
		t.Fatal(len(got.Unread), len(sent), err)
	}
	// Every clause with a payment in it was among those chosen.
	for _, c := range got.Unread {
		full, err := db.SetupClause(ctx, p.ID, run.ID, c.Ref)
		if err != nil || strings.Contains(full.Text, "Payment of") {
			t.Fatal("unread payment clause", c.Number, err)
		}
	}
	more, err := db.ReadMoreSetup(ctx, p.ID, run.ID, []string{got.Unread[0].Ref}, "s2")
	if err != nil || more.State != "running" {
		t.Fatal(more.State, err)
	}
	clauses, err := db.SetupBatch(ctx, p.ID, run.ID, "s2", 1)
	if err != nil || len(clauses) != 1 {
		t.Fatal(len(clauses), err)
	}
}

func TestSetupUnsigned(t *testing.T) {
	for text, signed := range map[string]bool{
		"1 This Contract is signed on 6 September 2026.":          true,
		"1 وقع هذا العقد يوم 6 سبتمبر 2026.":                      true,
		"1 DRAFT. This Contract is signed on 6 September 2026.":   false,
		"1 مسودة. وقع هذا العقد يوم 6 سبتمبر 2026.":               false,
		"1 يبدأ العمل في الموقع يوم 6 سبتمبر 2026.":               false,
		"1 To be signed on 6 September 2026.":                     false,
		"1 Signed by both parties.\nSignature date: ____________": false,
	} {
		if got := setupSigned(core.Document{Title: "Contract"}, []core.Chunk{{Body: text}}); got != signed {
			t.Errorf("%q signed = %v", text, got)
		}
	}
}
