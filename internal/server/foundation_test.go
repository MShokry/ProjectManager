package server

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"projectmanager/internal/core"
	"projectmanager/internal/store"
)

func TestV2Routes(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	db, err := store.Open(ctx, filepath.Join(e.home, "v2.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	e.srv.Store = db
	p := e.newProject("Clinic")
	e.want(200, "PATCH", fmt.Sprintf("/api/projects/%d", p.ID), `{"our_party":"Delta","currency":"EGP","weekend":[5,6],"holidays":["2027-01-07"]}`, &p)
	if p.OurParty != "Delta" || p.Currency != "EGP" || len(p.Holidays) != 1 {
		t.Fatalf("%+v", p)
	}
	base := fmt.Sprintf("/api/projects/%d", p.ID)
	var a, b core.Record
	e.want(201, "POST", base+"/records", `{"kind":"milestone","title":"Start"}`, &a)
	e.want(201, "POST", base+"/records", fmt.Sprintf(`{"kind":"milestone","title":"End","date_rule":{"after":"r:%d","n":10,"unit":"calendar","dir":"after"}}`, a.ID), &b)
	rec := fmt.Sprintf("%s/records/%d", base, a.ID)
	change := `{"status":"done","done_on":"2026-06-01"}`
	e.want(409, "PATCH", rec, change, nil)
	var preview core.DatePreview
	e.want(200, "POST", rec+"/dates/preview", change, &preview)
	if len(preview.Moves) != 1 || preview.Moves[0].New != "2026-06-11" || preview.Token == "" {
		t.Fatalf("%+v", preview)
	}
	e.want(400, "POST", rec+"/dates/apply", `{"fields":`+change+`}`, nil)
	e.want(409, "POST", rec+"/dates/apply", `{"fields":`+change+`,"token":"old"}`, nil)
	e.want(200, "POST", rec+"/dates/apply", fmt.Sprintf(`{"fields":%s,"token":%q}`, change, preview.Token), &a)
	var history struct {
		History []core.HistoryEntry `json:"history"`
	}
	e.want(200, "GET", base+"/record-history", "", &history)
	e.want(200, "GET", fmt.Sprintf("%s/records/%d/history", base, b.ID), "", &history)
	if a.DoneOn != "2026-06-01" || len(history.History) == 0 {
		t.Fatal(a, history)
	}

	err = db.ReplaceFile(ctx, store.FileState{}, store.FileState{Document: core.Document{ProjectID: p.ID, Source: "docs", RelPath: "Contract.txt",
		Title: "Contract", Ext: ".txt", Status: "ready"}, Hash: "h"}, []core.Chunk{{Body: "1 Draft agreement. The price is EGP 100.", Clause: "1"}})
	if err != nil {
		t.Fatal(err)
	}
	var docs struct {
		Documents []core.Document `json:"documents"`
	}
	e.want(200, "GET", base+"/documents", "", &docs)
	d := docs.Documents[0]
	if d.Type != "contract" || !d.Current {
		t.Fatalf("%+v", d)
	}
	path := fmt.Sprintf("%s/documents/%d/type", base, d.ID)
	e.want(400, "POST", path, `{"type":"nonsense"}`, nil)
	e.want(200, "POST", path, `{"type":"scope"}`, &d)
	if d.Type != "scope" || d.TypeOverride != "scope" {
		t.Fatalf("%+v", d)
	}
	e.want(200, "POST", path, `{"type":""}`, &d)

	ids := fmt.Sprintf(`{"document_ids":[%d]}`, d.ID)
	var estimate core.SetupEstimate
	e.want(200, "POST", base+"/setup/estimate", ids, &estimate)
	if !estimate.LooksUnsigned || estimate.BudgetUSD != 1 || estimate.Batches != 1 {
		t.Fatalf("%+v", estimate)
	}
	run, err := db.StartSetup(ctx, p.ID, []int64{d.ID}, "s")
	if err != nil {
		t.Fatal(err)
	}
	clauses, err := db.SetupBatch(ctx, p.ID, run.ID, "s", 1)
	if err != nil {
		t.Fatal(err)
	}
	in := core.SetupInput{Key: "price", Group: "terms", Ref: clauses[0].Ref, Quote: "The price is EGP 100."}
	if err := json.Unmarshal([]byte(`{"title":"Price","amount":"100"}`), &in.Fields); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SubmitSetup(ctx, p.ID, run.ID, "s", 1, []core.SetupInput{in}); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishSetup(ctx, p.ID, run.ID, "s", "review", ""); err != nil {
		t.Fatal(err)
	}
	setup := fmt.Sprintf("%s/setup/%d", base, run.ID)
	e.want(200, "GET", setup, "", &run)
	var items struct {
		Items []core.SetupItem `json:"items"`
	}
	e.want(200, "GET", setup+"/items", "", &items)
	var clause core.SetupClause
	e.want(200, "GET", setup+"/clauses/"+clauses[0].Ref, "", &clause)
	e.want(404, "GET", base+"/setup/999", "", nil)
	e.want(200, "POST", setup+"/decide", `{"action":"accept_all","our_party":"Delta"}`, &items)
	if run.State != "review" || clause.Text == "" || len(items.Items) != 1 || items.Items[0].RecordID == 0 {
		t.Fatalf("%+v %+v", run, items)
	}
}
