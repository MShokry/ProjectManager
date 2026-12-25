package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"projectmanager/internal/core"
	"projectmanager/internal/ground"
	"projectmanager/internal/store"
)

type realEnv struct {
	db  *store.DB
	cfg Config
	pid int64
}

func newReal(t *testing.T) realEnv {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "pm.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	p, err := db.CreateProject(context.Background(), core.Project{Slug: "c", Name: "C", RootDir: filepath.Join(t.TempDir(), "c")})
	if err != nil {
		t.Fatal(err)
	}
	return realEnv{db, Config{Store: db, ProjectID: p.ID, SessionID: "s", TurnID: "t", Today: func() string { return "2026-12-25" }}, p.ID}
}

// add indexes one document and returns the ref of its only part.
func (e realEnv) add(t *testing.T, name, body string) string {
	t.Helper()
	ctx := context.Background()
	err := e.db.ReplaceFile(ctx, store.FileState{}, store.FileState{Document: core.Document{ProjectID: e.pid, Source: "docs", RelPath: name,
		Title: strings.TrimSuffix(name, ".txt"), Ext: ".txt", Status: "ready"}, Hash: name}, []core.Chunk{{Body: body, Locator: "part 1", Clause: "intro"}})
	if err != nil {
		t.Fatal(err)
	}
	lines, err := e.db.ListDocumentLines(ctx, e.pid, nil, strings.ToLower(strings.TrimSuffix(name, ".txt")), "", 0, 1)
	if err != nil || len(lines) != 1 {
		t.Fatal(lines, err)
	}
	return lines[0].Ref
}

func (e realEnv) shown(t *testing.T, ref, text string) {
	t.Helper()
	if err := e.db.LogRetrievals(context.Background(), []core.Retrieval{{SessionID: "s", ProjectID: e.pid, Ref: ref, Text: text}}); err != nil {
		t.Fatal(err)
	}
}

func calcResult(t *testing.T, e realEnv, args string) (string, string) {
	t.Helper()
	out, isErr := call(t, e.cfg, "calc", args)
	var v struct{ Ref, Result, Evidence string }
	if isErr || json.Unmarshal([]byte(out), &v) != nil {
		t.Fatalf("calc %s: %s", args, out)
	}
	return v.Ref, v.Result
}

// The calculations behind the evaluation questions pass the answer check.
func TestCalcIsAcceptedByTheAnswerCheck(t *testing.T) {
	e := newReal(t)
	ref := e.add(t, "Contract.txt", "Go-Live within 150 days, completion within 180 days after 24 September 2026. 10 Business Days before 23 March 2027. Submitted 22 November 2026. Price EGP 18,400,000; damages 8%; EGP 92,000 per full week.")
	e.shown(t, ref, "Contract\nGo-Live within 150 days, completion within 180 days after 24 September 2026. 10 Business Days before 23 March 2027. Submitted 22 November 2026. Price EGP 18,400,000; damages 8%; EGP 92,000 per full week.")
	in := func(values ...string) string {
		var parts []string
		for _, v := range values {
			parts = append(parts, fmt.Sprintf(`{"value":%q,"ref":%q}`, v, ref))
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	for _, c := range []struct{ args, result, answer string }{
		{`{"op":"add","unit":"calendar","inputs":` + in("2026-09-24", "180") + `}`, "2027-03-23", "Practical Completion is due on 23 March 2027, 180 days after 24 September 2026"},
		{`{"op":"add","unit":"business","inputs":` + in("2026-11-22", "10") + `}`, "2026-12-06", "The comments were due on 6 December 2026"},
		{`{"op":"subtract","unit":"business","inputs":` + in("2027-03-23", "10") + `}`, "2027-03-09", "Request the inspection by 9 March 2027"},
		{`{"op":"percent","inputs":` + in("18400000", "8") + `}`, "1472000", "The damages limit is EGP 1,472,000"},
		{`{"op":"multiply","inputs":` + in("92000", "10") + `}`, "920000", "Ten weeks cost EGP 920,000"},
		{`{"op":"days_between","inputs":[{"value":"2026-12-25","ref":"k:today"},{"value":"2027-03-23","ref":"k:1"}]}`, "88", "There are 88 days left"},
	} {
		k, result := calcResult(t, e, c.args)
		if result != c.result {
			t.Fatalf("%s = %s, want %s", c.args, result, c.result)
		}
		checked, err := ground.Check(context.Background(), e.db, "s", []int64{e.pid}, false, false, "q", c.answer+" ["+k+"].")
		if err != nil || checked.Removed != 0 || len(checked.Citations) != 1 || checked.Citations[0].Warning != "" || !strings.Contains(checked.Citations[0].Text, "Inputs:") {
			t.Fatalf("%s: %+v %v", c.answer, checked, err)
		}
	}
	// A value that the source does not hold is refused.
	for _, bad := range []string{`{"op":"add","unit":"calendar","inputs":` + in("2026-09-25", "180") + `}`,
		`{"op":"percent","inputs":` + in("18400000", "11") + `}`,
		`{"op":"sum","inputs":[{"value":"92000","question":true},{"value":"1","question":true}]}`,
		`{"op":"sum","inputs":[{"value":"92000","ref":"c:999"},{"value":"92000","ref":"c:999"}]}`} {
		if out, isErr := call(t, e.cfg, "calc", bad); !isErr {
			t.Error("accepted", bad, out)
		}
	}
}

func TestListAndSumManyDocuments(t *testing.T) {
	e := newReal(t)
	for i := range 250 {
		status := "Paid"
		if i%2 == 0 {
			status = "Unpaid"
		}
		e.add(t, fmt.Sprintf("Invoice %04d.txt", i), fmt.Sprintf("Invoice number %d\nAmount: EGP %d,000.50\nStatus: %s", i, i+1, status))
	}
	var refs []string
	after := int64(0)
	calls := 0
	for {
		out, isErr := call(t, e.cfg, "kb_list", fmt.Sprintf(`{"type":"payment","pattern":"status unpaid","after":%d}`, after))
		var v struct {
			Documents []string `json:"documents"`
			Next      int64    `json:"next_after"`
		}
		if isErr || json.Unmarshal([]byte(out), &v) != nil || len([]rune(out)) > 12000 {
			t.Fatal(out)
		}
		calls++
		for _, line := range v.Documents {
			ref, _, _ := strings.Cut(line, " | ")
			refs = append(refs, ref)
		}
		if after = v.Next; after == 0 {
			break
		}
	}
	if len(refs) != 125 || calls > 3 {
		t.Fatal(len(refs), "documents in", calls, "calls")
	}
	list, _ := json.Marshal(refs)
	k, result := calcResult(t, e, fmt.Sprintf(`{"op":"sum","label":"Amount","refs":%s}`, list))
	// 1+3+...+249 thousands, and 125 halves.
	if result != "15625062.5" {
		t.Fatal(result)
	}
	checked, err := ground.Check(context.Background(), e.db, "s", []int64{e.pid}, false, false, "q", "125 unpaid invoices total EGP 15,625,062.5 ["+k+"].")
	if err != nil || len(checked.Citations) != 1 || checked.Citations[0].Warning != "" {
		t.Fatalf("%+v %v", checked, err)
	}
	if _, count := calcResult(t, e, fmt.Sprintf(`{"op":"count","refs":%s}`, list)); count != "125" {
		t.Fatal(count)
	}
	two := e.add(t, "Invoice two.txt", "Amount: EGP 5\nAmount: EGP 7")
	dollars := e.add(t, "Invoice usd.txt", "Amount: USD 5")
	for _, ref := range []string{two, dollars} {
		call(t, e.cfg, "kb_list", `{"type":"payment","filter":"invoice"}`)
		e.shown(t, ref, "Listed document: x\nAmount")
		if out, isErr := call(t, e.cfg, "calc", fmt.Sprintf(`{"op":"sum","label":"Amount","refs":[%q,%q]}`, refs[0], ref)); !isErr {
			t.Error("summed", ref, out)
		}
	}
}

func TestSuggestedOwnerIsNotSaved(t *testing.T) {
	e := newReal(t)
	ctx := context.Background()
	ref := e.add(t, "Minutes.txt", "Patient data is not delivered. Tarek Samir sends the format. Confirm power supply.")
	e.shown(t, ref, "Patient data is not delivered. Tarek Samir sends the format. Confirm power supply.")
	propose := func(args string) core.Proposal {
		t.Helper()
		if out, isErr := call(t, e.cfg, "propose_change", args); isErr {
			t.Fatal(out)
		}
		list, err := e.db.Proposals(ctx, e.pid, "pending")
		if err != nil {
			t.Fatal(err)
		}
		return list[0]
	}
	p := propose(fmt.Sprintf(`{"action":"create","fields":{"kind":"issue","title":"Data","owner":"Salma Adel"},"source_refs":[%q]}`, ref))
	if p.Fields.Owner != nil || !strings.Contains(p.Reason, "Suggested owner: Salma Adel") {
		t.Fatalf("%+v", p)
	}
	p = propose(fmt.Sprintf(`{"action":"create","fields":{"kind":"issue","title":"Format","owner":"Tarek Samir"},"source_refs":[%q]}`, ref))
	if p.Fields.Owner == nil || *p.Fields.Owner != "Tarek Samir" {
		t.Fatalf("%+v", p)
	}
	// An unsupported suggestion never erases the owner a record already has.
	owner, title, kind := "Omar Nabil", "Power", "issue"
	r, err := e.db.CreateRecord(ctx, e.pid, core.RecordPatch{Kind: &kind, Title: &title, Owner: &owner})
	if err != nil {
		t.Fatal(err)
	}
	p = propose(fmt.Sprintf(`{"action":"update","ref":"r:%d","fields":{"owner":"Salma Adel"}}`, r.ID))
	if _, got, err := e.db.DecideProposal(ctx, e.pid, p.ID, true); err != nil || got.Owner != "Omar Nabil" {
		t.Fatal(got.Owner, err)
	}
}
