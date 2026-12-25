package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"projectmanager/internal/core"
	"projectmanager/internal/ground"
	"projectmanager/internal/server/fakestore"
)

func ptr(s string) *string { return &s }

type reply struct {
	ID     any             `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

func run(t *testing.T, cfg Config, lines ...string) []reply {
	t.Helper()
	var out bytes.Buffer
	if err := Serve(context.Background(), cfg, strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var rs []reply
	d := json.NewDecoder(&out)
	for d.More() {
		var r reply
		if err := d.Decode(&r); err != nil {
			t.Fatal(err)
		}
		rs = append(rs, r)
	}
	return rs
}

func call(t *testing.T, cfg Config, name, args string) (string, bool) {
	t.Helper()
	r := run(t, cfg, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, args))
	if len(r) != 1 {
		t.Fatalf("replies: %d", len(r))
	}
	if r[0].Error != nil {
		return r[0].Error.Message, true
	}
	var res struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(r[0].Result, &res); err != nil {
		t.Fatal(err)
	}
	return res.Content[0].Text, res.IsError
}

func setup(t *testing.T) (*fakestore.Store, core.Project, core.Project, int64, core.Record) {
	ctx := context.Background()
	s := fakestore.New()
	a, _ := s.CreateProject(ctx, core.Project{Slug: "alpha", Name: "Alpha", RootDir: "/a"})
	b, _ := s.CreateProject(ctx, core.Project{Slug: "beta", Name: "Beta", RootDir: "/b"})
	c := s.AddChunk(a.ID, "Plan", "p. 1", "The budget is 500 and the vendor is Acme.")
	s.AddChunk(b.ID, "Secret", "p. 1", "zebra budget")
	r, err := s.CreateRecord(ctx, a.ID, core.RecordPatch{Kind: ptr("task"), Title: ptr("Sign contract"), Body: ptr(strings.Repeat("long ", 2000))})
	if err != nil {
		t.Fatal(err)
	}
	s.Docs = []core.Document{{ProjectID: a.ID, Title: "Plan", Ext: ".pdf", Pages: 3, Status: "ready"}}
	return s, a, b, c, r
}

func TestProtocol(t *testing.T) {
	s, a, _, _, _ := setup(t)
	cfg := Config{Store: s, ProjectID: a.ID, SessionID: "s", TurnID: "t", Version: "1"}
	rs := run(t, cfg,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"resources/list"}`,
		`not json`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{}}`,
	)
	if len(rs) != 6 {
		t.Fatalf("replies: %d", len(rs))
	}
	if !strings.Contains(string(rs[0].Result), `"2025-06-18"`) || !strings.Contains(string(rs[0].Result), `"tools"`) {
		t.Errorf("initialize: %s", rs[0].Result)
	}
	list := string(rs[2].Result)
	for _, n := range ToolNames(false) {
		if !strings.Contains(list, `"name":"`+n+`"`) {
			t.Errorf("missing tool %s", n)
		}
	}
	if strings.Contains(list, "apply_proposal") || strings.Contains(list, "portfolio_overview") || strings.Contains(list, `"project":`) {
		t.Errorf("tool list too wide: %s", list)
	}
	if rs[3].Error.Code != -32601 || rs[4].Error.Code != -32700 || rs[5].Error.Code != -32602 {
		t.Errorf("error codes: %+v %+v %+v", rs[3].Error, rs[4].Error, rs[5].Error)
	}
	cfg.RC = true
	rs = run(t, cfg, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if !strings.Contains(string(rs[0].Result), "apply_proposal") {
		t.Error("apply_proposal hidden with rc")
	}
}

func TestTools(t *testing.T) {
	s, a, _, c, r := setup(t)
	cfg := Config{Store: s, ProjectID: a.ID, SessionID: "s", TurnID: "t", Today: func() string { return "2026-01-10" }}
	cref, rref := fmt.Sprintf("c:%d", c), fmt.Sprintf("r:%d", r.ID)

	ok := func(name, args, want string) string {
		t.Helper()
		out, isErr := call(t, cfg, name, args)
		if isErr || !strings.Contains(out, want) {
			t.Fatalf("%s: err=%v %s", name, isErr, out)
		}
		if n := utf8.RuneCountInString(out); n > MaxResult {
			t.Fatalf("%s returned %d characters", name, n)
		}
		return out
	}
	bad := func(name, args string) {
		t.Helper()
		if out, isErr := call(t, cfg, name, args); !isErr {
			t.Errorf("%s %s should fail: %s", name, args, out)
		}
	}

	if out := ok("kb_search", `{"query":"budget"}`, cref); strings.Contains(out, "zebra") {
		t.Error("search crossed projects")
	}
	seen, _ := s.Retrieved(context.Background(), "s")
	if !strings.Contains(seen[cref], "Acme") || seen["k:today"] != "Today = 2026-01-10" {
		t.Errorf("retrieval not logged: %v", seen)
	}
	ok("kb_read", `{"ref":"`+cref+`","around":2}`, "Acme")
	ok("list_documents", `{}`, `"ext":"pdf"`)
	ok("list_records", `{"status":"open"}`, `"count":1`)
	ok("get_record", `{"ref":"`+rref+`"}`, `"truncated":true`)
	ok("propose_change", `{"action":"create","fields":{"kind":"task","title":"Call Acme"},"source_refs":["`+cref+`"],"reason":"minutes"}`, `"pending"`)
	ok("propose_change", `{"action":"update","ref":"`+rref+`","fields":{"status":"done"}}`, `"pending"`)
	props, _ := s.Proposals(context.Background(), a.ID, "pending")
	if len(props) != 2 || props[0].Sources[0].DocTitle != "Plan" || props[0].Fields.Sources == nil {
		t.Fatalf("proposals: %+v", props)
	}
	if got, _ := s.Record(context.Background(), a.ID, r.ID); got.Status != "todo" {
		t.Error("propose_change changed the record")
	}

	bad("kb_search", `{}`)
	bad("kb_search", `{"query":"x","project":"beta"}`)
	bad("kb_search", `{"query":"x","nope":1}`)
	bad("kb_read", `{"ref":"c:99999"}`)
	bad("kb_read", `{"ref":"r:1"}`)
	bad("get_record", `{"ref":"x"}`)
	bad("propose_change", `{"action":"delete","fields":{}}`)
	bad("propose_change", `{"action":"create","fields":{"kind":"task"}}`)
	bad("propose_change", `{"action":"create","fields":{"kind":"task","title":"x"},"source_refs":["c:424242"]}`)
	bad("apply_proposal", fmt.Sprintf(`{"proposal_id":%d}`, props[0].ID))
	bad("portfolio_overview", `{}`)

	rc := cfg
	rc.RC, rc.SessionID, rc.TurnID = true, "", ""
	if out, isErr := call(t, rc, "apply_proposal", fmt.Sprintf(`{"proposal_id":%d}`, props[0].ID)); isErr {
		t.Fatalf("apply: %s", out)
	}
	call(t, rc, "kb_search", `{"query":"budget"}`)
	if seen, _ := s.Retrieved(context.Background(), SessionForRC(a.ID)); len(seen) == 0 {
		t.Error("rc retrievals not logged under rc session")
	}

	s.LogErr = errors.New("disk full")
	if out, isErr := call(t, cfg, "kb_search", `{"query":"budget"}`); !isErr || strings.Contains(out, "Acme") {
		t.Errorf("text returned although logging failed: %s", out)
	}
}

func TestOutputLimit(t *testing.T) {
	s, a, _, _, _ := setup(t)
	ctx := context.Background()
	var id int64
	for range 30 {
		id = s.AddChunk(a.ID, "Big", "p. 2", strings.Repeat("مشروع \"x\" ", 200))
		s.CreateRecord(ctx, a.ID, core.RecordPatch{Kind: ptr("task"), Title: ptr("مشروع"), Body: ptr(strings.Repeat("ن", 400))})
	}
	for i := range s.ChunkList {
		s.ChunkList[i].Ord = i
	}
	cfg := Config{Store: s, ProjectID: a.ID, SessionID: "s", TurnID: "t"}
	for name, args := range map[string]string{
		"kb_search":    `{"query":"مشروع","limit":50}`,
		"kb_read":      fmt.Sprintf(`{"ref":"c:%d","around":2}`, id),
		"list_records": `{}`,
	} {
		out, isErr := call(t, cfg, name, args)
		if isErr || utf8.RuneCountInString(out) > MaxResult || !json.Valid([]byte(out)) {
			t.Errorf("%s: err=%v length %d", name, isErr, utf8.RuneCountInString(out))
		}
		if name == "kb_read" && !strings.Contains(out, fmt.Sprintf(`"c:%d"`, id)) {
			t.Error("requested chunk was dropped")
		}
	}
}

func TestPortfolio(t *testing.T) {
	s, _, b, _, _ := setup(t)
	cfg := Config{Store: s, Portfolio: true, SessionID: "p", TurnID: "t"}
	if out, isErr := call(t, cfg, "portfolio_overview", `{}`); isErr || !strings.Contains(out, "beta") {
		t.Fatalf("overview: %s", out)
	}
	if _, isErr := call(t, cfg, "kb_search", `{"query":"zebra"}`); !isErr {
		t.Error("search without slug accepted")
	}
	out, isErr := call(t, cfg, "kb_search", `{"query":"zebra","project":"beta"}`)
	if isErr || !strings.Contains(out, "zebra") {
		t.Fatalf("search: %s", out)
	}
	if s.Retrievals[len(s.Retrievals)-1].ProjectID != b.ID {
		t.Error("wrong project logged")
	}
	if _, isErr := call(t, cfg, "propose_change", `{"project":"beta","action":"create","fields":{"kind":"task","title":"x"}}`); !isErr {
		t.Error("portfolio can propose")
	}
	rs := run(t, cfg, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if !strings.Contains(string(rs[0].Result), `"required":["project","query"]`) {
		t.Errorf("schema: %s", rs[0].Result)
	}
}

func TestServeEndsOnEOFOrCancellation(t *testing.T) {
	for _, mode := range []string{"EOF", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			in, writer := io.Pipe()
			defer in.Close()
			defer writer.Close()
			done := make(chan error, 1)
			go func() { done <- Serve(ctx, Config{}, in, io.Discard) }()
			if _, err := io.WriteString(writer, "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}\n"); err != nil {
				t.Fatal(err)
			}
			if mode == "cancel" {
				cancel()
			} else {
				writer.Close()
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("MCP did not stop")
			}
		})
	}
}

func TestRecordRetrievalMatchesClippedPayload(t *testing.T) {
	s, a, _, _, r := setup(t)
	ctx := t.Context()
	if _, err := s.UpdateRecord(ctx, a.ID, r.ID, core.RecordPatch{
		Title: ptr(strings.Repeat("T", 380) + "4738"), Owner: ptr(strings.Repeat("O", 140) + "9258"), Body: ptr("Observed 77"),
	}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"list_records", "get_record"} {
		t.Run(name, func(t *testing.T) {
			cfg := Config{Store: s, ProjectID: a.ID, SessionID: name, TurnID: "t"}
			ref := fmt.Sprintf("r:%d", r.ID)
			out, failed := call(t, cfg, name, fmt.Sprintf(`{"ref":%q}`, ref))
			shown, err := s.Retrieved(ctx, name)
			if failed || err != nil || strings.Contains(shown[ref], "4738") || strings.Contains(shown[ref], "9258") || !strings.Contains(shown[ref], "Observed 77") {
				t.Fatal(out, shown, err)
			}
			checked, err := ground.Check(ctx, s, name, []int64{a.ID}, false, false, "", "Observed 9258 ["+ref+"].")
			if err != nil || checked.Status != ground.Partial || checked.Citations[0].Text != shown[ref] {
				t.Fatalf("checked: %+v %v", checked, err)
			}
		})
	}
}

type excerptStore struct {
	*fakestore.Store
	hits []core.Hit
}

func (s excerptStore) Search(context.Context, int64, string, int) ([]core.Hit, error) {
	return s.hits, nil
}

func TestSearchCitationShowsReturnedExcerpt(t *testing.T) {
	s, a, _, id, _ := setup(t)
	chunk := s.ChunkList[0]
	chunk.Main = true
	chunk.Body = strings.Repeat("padding ", 400) + "Relevant passage"
	s.ChunkList[0] = chunk
	cfg := Config{Store: excerptStore{s, []core.Hit{{Chunk: chunk, Excerpt: "Relevant passage"}}}, ProjectID: a.ID, SessionID: "s", TurnID: "t"}
	if out, failed := call(t, cfg, "kb_search", `{"query":"relevant"}`); failed || !strings.Contains(out, "Relevant passage") || !strings.Contains(out, `"main":true`) {
		t.Fatal(out)
	}
	checked, err := ground.Check(t.Context(), s, "s", []int64{a.ID}, false, false, "", fmt.Sprintf("Relevant [c:%d].", id))
	if err != nil || checked.Status != ground.Grounded || checked.Citations[0].Text != "Plan | p. 1\nRelevant passage" || !checked.Citations[0].Main {
		t.Fatalf("checked: %+v %v", checked, err)
	}
	if out, failed := call(t, cfg, "kb_read", fmt.Sprintf(`{"ref":"c:%d","around":0}`, id)); failed || !strings.Contains(out, `"main":true`) {
		t.Fatal(out)
	}
}

func TestPortfolioSummaryCitesZeroCountsOnlyInPortfolio(t *testing.T) {
	s, a, _, _, _ := setup(t)
	cfg := Config{Store: s, Portfolio: true, SessionID: "s", TurnID: "t"}
	ref := fmt.Sprintf("p:%d", a.ID)
	out, failed := call(t, cfg, "portfolio_overview", `{}`)
	if failed || !strings.Contains(out, `"overdue_tasks":0`) || !strings.Contains(out, ref) {
		t.Fatal(out)
	}
	raw := "Alpha has 0 overdue tasks [" + ref + "]."
	got, err := ground.Check(t.Context(), s, "s", []int64{a.ID}, true, false, "", raw)
	if err != nil || got.Status != ground.Grounded || len(got.Citations) != 1 ||
		got.Citations[0].Title != a.Name || got.Citations[0].Locator != "project summary" {
		t.Fatalf("portfolio: %+v %v", got, err)
	}
	got, err = ground.Check(t.Context(), s, "s", []int64{a.ID}, false, false, "", raw)
	if err != nil || got.Status != ground.Refused {
		t.Fatalf("project scope: %+v %v", got, err)
	}
}

func TestListDocumentsShowsExtractionWarnings(t *testing.T) {
	s, p, _, _, _ := setup(t)
	s.Docs[0].Main = true
	s.Docs[0].Warning = "1 attachment not read: a.zip"
	cfg := Config{Store: s, ProjectID: p.ID}
	out, isErr := call(t, cfg, "list_documents", `{}`)
	if isErr || !strings.Contains(out, `"warning":"1 attachment not read: a.zip"`) ||
		!strings.Contains(out, `"status":"ready"`) || strings.Count(out, `"main":true`) != 1 || strings.Contains(out, `"main":false`) {
		t.Fatal(out, isErr)
	}
}
