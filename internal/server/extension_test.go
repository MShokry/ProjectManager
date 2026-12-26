package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"projectmanager/internal/agent"
	"projectmanager/internal/agent/fakeclaude"
	"projectmanager/internal/core"
	"projectmanager/internal/ingest"
	"projectmanager/internal/mail"
	"projectmanager/internal/store"
)

type realEnv struct {
	t     *testing.T
	db    *store.DB
	url   string
	port  string
	log   string
	token string
	home  string
	p     core.Project
}

// newRealEnv serves with the real store and document worker, and a fake claude.
func newRealEnv(t *testing.T) *realEnv {
	t.Helper()
	path, logFile := fakeclaude.Setup(t)
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "data")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	db, err := store.Open(ctx, filepath.Join(home, "pm.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(ctx, "claude_path", path); err != nil {
		t.Fatal(err)
	}
	worker := ingest.New(db, nil, nil)
	done := make(chan struct{})
	go func() { defer close(done); _ = worker.Run(ctx) }()
	m := agent.NewManager(agent.Config{Store: db, Home: home, PMPath: "/opt/pm"})
	srv := New(Options{Store: db, Ingestor: worker, Vault: NewSyncer(&vault{}, 0), Agent: m, Home: home,
		ProjectsDir: filepath.Join(tmp, "projects"), UserHome: filepath.Join(tmp, "user"), Token: "secret-token", Version: "test",
		Today: func() string { return "2026-06-10" }})
	web := httptest.NewServer(srv.Handler())
	port := web.URL[strings.LastIndex(web.URL, ":")+1:]
	var n int
	for _, c := range port {
		n = n*10 + int(c-'0')
	}
	srv.SetPort(n)
	t.Cleanup(func() { web.Close(); m.Close(); cancel(); <-done; db.Close() })
	p, err := db.CreateProject(ctx, core.Project{Slug: "tower", Name: "Tower", RootDir: filepath.Join(tmp, "projects", "tower")})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.DocsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return &realEnv{t: t, db: db, url: web.URL, port: port, log: logFile, home: home, p: p}
}

func (e *realEnv) send(method, path, origin, token, cookie, contentType string, body []byte) (int, []byte) {
	e.t.Helper()
	req, err := http.NewRequest(method, e.url+path, bytes.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "pm_" + e.port, Value: cookie})
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out
}

func (e *realEnv) ext(status int, path string, in, out any) []byte {
	e.t.Helper()
	b, _ := json.Marshal(in)
	got, body := e.send("POST", path, extOrigin(), e.token, "", "application/json", b)
	if got != status {
		e.t.Fatalf("%s: %d %s", path, got, body)
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			e.t.Fatalf("%s: %v %s", path, err, body)
		}
	}
	return body
}

func (e *realEnv) pair() {
	e.t.Helper()
	got, body := e.send("POST", "/api/extension/pair", e.url, "", "secret-token", "application/json", []byte("{}"))
	if got != 200 {
		e.t.Fatal(got, string(body))
	}
	var code, token struct{ Code, Token string }
	_ = json.Unmarshal(body, &code)
	e.ext(200, "/ext/pair", map[string]string{"code": strings.ToLower(code.Code)}, &token)
	e.token = token.Token
	// The code works once.
	e.ext(403, "/ext/pair", map[string]string{"code": code.Code}, nil)
}

func TestExtensionAccess(t *testing.T) {
	e := newRealEnv(t)
	call := func(method, path, origin, token, cookie string) int {
		status, _ := e.send(method, path, origin, token, cookie, "application/json", []byte("{}"))
		return status
	}
	// Nothing is paired: no token works.
	if got := call("POST", "/ext/projects", extOrigin(), "anything", ""); got != 401 {
		t.Fatal(got)
	}
	e.pair()
	for name, c := range map[string]struct {
		got, want int
	}{
		"paired":           {call("POST", "/ext/projects", extOrigin(), e.token, ""), 200},
		"web page":         {call("POST", "/ext/projects", "https://evil.example", e.token, ""), 403},
		"other extension":  {call("POST", "/ext/projects", "chrome-extension://aaaa", e.token, ""), 403},
		"dashboard origin": {call("POST", "/ext/projects", e.url, e.token, "secret-token"), 403},
		"no origin":        {call("POST", "/ext/projects", "", e.token, ""), 403},
		"get":              {call("GET", "/ext/projects", extOrigin(), e.token, ""), 403},
		"options":          {call("OPTIONS", "/ext/projects", extOrigin(), "", ""), 403},
		"wrong token":      {call("POST", "/ext/projects", extOrigin(), "x"+e.token, ""), 401},
		"cookie on ext":    {call("POST", "/ext/projects", extOrigin(), "", "secret-token"), 401},
		"token on api":     {call("GET", "/api/projects", "", e.token, ""), 401},
		"extension on api": {call("POST", "/api/projects", extOrigin(), e.token, "secret-token"), 403},
		"unknown ext":      {call("POST", "/ext/settings", extOrigin(), e.token, ""), 404},
	} {
		if c.got != c.want {
			t.Errorf("%s: %d, want %d", name, c.got, c.want)
		}
	}
	// The proof shows that pm holds the token.
	var hello struct{ Proof string }
	e.ext(200, "/ext/hello", map[string]string{"nonce": "n1"}, &hello)
	mac := hmac.New(sha256.New, []byte(digest(e.token)))
	mac.Write([]byte("n1"))
	if hello.Proof != hex.EncodeToString(mac.Sum(nil)) {
		t.Fatal("proof", hello.Proof)
	}
	// Five wrong tries end a code.
	_, body := e.send("POST", "/api/extension/pair", e.url, "", "secret-token", "application/json", []byte("{}"))
	var code struct{ Code string }
	_ = json.Unmarshal(body, &code)
	for range pairTries {
		e.ext(403, "/ext/pair", map[string]string{"code": "1-WRONG234"}, nil)
	}
	e.ext(403, "/ext/pair", map[string]string{"code": code.Code}, nil)
	if got, _ := e.send("POST", "/api/extension/disconnect", e.url, "", "secret-token", "application/json", []byte("{}")); got != 204 {
		t.Fatal(got)
	}
	if got := call("POST", "/ext/projects", extOrigin(), e.token, ""); got != 401 {
		t.Fatal("still paired", got)
	}
}

type view struct {
	ThreadID    string      `json:"thread_id"`
	Messages    int         `json:"messages"`
	Unread      int         `json:"unread"`
	Items       []mail.Item `json:"items"`
	Attachments []struct {
		Name  string
		Saved bool
	} `json:"attachments"`
}

func TestThreadToProject(t *testing.T) {
	e := newRealEnv(t)
	e.pair()
	thread := mail.Thread{ID: "t1", Subject: "Chiller delivery", Messages: []mail.Message{
		{ID: "a", From: "Client <c@example.com>", Date: "Mon, 8 Jun 2026 10:00:00 +0300",
			Text: "We approve the alternative chiller. Please send the shop drawings by 15 June 2026.", Attachments: []string{"specs.txt"}},
	}}
	in := map[string]any{"project_id": e.p.ID, "thread": thread, "lang": "en"}
	t.Setenv("FAKE_PLAIN", `Here it is: {"items":[
		{"kind":"decision","text":"The client approved the alternative chiller","lines":["m1.1"],"status":"agreed",
		 "record":{"kind":"decision","title":"Alternative chiller approved"}},
		{"kind":"action","text":"Send the shop drawings by 15 June","lines":["m1.2"],"side":"us",
		 "record":{"kind":"task","title":"Send shop drawings","due":"2026-06-20","owner":"Ahmed"},
		 "effects":[{"type":"contradicts","ref":"r:999","text":"invented"}]},
		{"kind":"money","text":"Invented","lines":["m9.9"]}],
		"attachments":[{"name":"specs.txt","why":"new specification"},{"name":"invented.pdf","why":"x"}]}`)

	var got view
	e.ext(200, "/ext/mail/thread", in, &got)
	if got.ThreadID != "" || got.Unread != 1 || len(fakeclaude.Calls(e.log)) != 0 {
		t.Fatalf("looking is free: %+v", got)
	}
	e.ext(200, "/ext/mail/read", in, &got)
	if got.Unread != 0 || len(got.Items) != 2 || got.Items[0].Lines[0].Text != "We approve the alternative chiller." {
		t.Fatalf("%+v", got)
	}
	action := got.Items[1]
	if action.Record.Due != "" || action.Record.Owner != "" || len(action.Effects) != 0 || strings.Join(action.Warnings, ",") != "check_date" {
		t.Fatalf("unsupported date, owner and ref must go: %+v %+v", action, action.Record)
	}
	calls := fakeclaude.Calls(e.log)
	last := calls[len(calls)-1]
	if last.Flag("--tools") != "" || last.Flag("--allowedTools") != "" || last.Flag("--max-turns") != "1" || !strings.Contains(last.Stdin, "[m1.1] We approve") {
		t.Fatalf("%v", last.Args)
	}
	records, _ := e.db.AllRecords(t.Context(), e.p.ID)
	if len(records) != 0 {
		t.Fatal("a record without a click", records)
	}

	// Add: a clean item becomes a record; one with a warning stays a proposal.
	item := func(id string) mail.Item {
		var it mail.Item
		e.ext(200, "/ext/mail/item", map[string]any{"project_id": e.p.ID, "thread_id": got.ThreadID, "item_id": id, "action": "add"}, &it)
		return it
	}
	added := item("i1")
	if added.Decision != "added" || added.RecordID == 0 {
		t.Fatalf("%+v", added)
	}
	record, err := e.db.Record(t.Context(), e.p.ID, added.RecordID)
	if err != nil || record.Title != "Alternative chiller approved" || len(record.Sources) != 1 || !strings.HasPrefix(record.Sources[0].Ref, "c:") {
		t.Fatalf("%+v %v", record, err)
	}
	if pending := item("i2"); pending.Decision != "proposed" || pending.RecordID != 0 {
		t.Fatalf("%+v", pending)
	}
	e.ext(409, "/ext/mail/item", map[string]any{"project_id": e.p.ID, "thread_id": got.ThreadID, "item_id": "i1", "action": "add"}, nil)

	// A saved attachment is read with the next round, together with what is new.
	var form bytes.Buffer
	w := multipart.NewWriter(&form)
	_ = w.WriteField("project_id", "1")
	_ = w.WriteField("thread_id", got.ThreadID)
	_ = w.WriteField("name", "specs.txt")
	f, _ := w.CreateFormFile("file", "specs.txt")
	_, _ = f.Write([]byte("Cooling capacity is 500 TR."))
	w.Close()
	if status, body := e.send("POST", "/ext/mail/attachment", extOrigin(), e.token, "", w.FormDataContentType(), form.Bytes()); status != 201 {
		t.Fatal(status, string(body))
	}
	waitFor(t, func() bool {
		docs, _ := e.db.Documents(t.Context(), e.p.ID)
		for _, d := range docs {
			if d.RelPath == "Mail/specs.txt" && d.Status == "ready" {
				return true
			}
		}
		return false
	})
	t.Setenv("FAKE_PLAIN", `{"updates":[{"id":"i1","state":"changed","text":"Delivery moved","lines":["m2.1"]}]}`)
	thread.Messages = append(thread.Messages, mail.Message{ID: "b", From: "Client", Text: "Delivery moves one week.\n> We approve the alternative chiller."})
	in["thread"] = thread
	e.ext(200, "/ext/mail/read", in, &got)
	if got.Messages != 3 || got.Unread != 0 || len(got.Attachments) != 1 || !got.Attachments[0].Saved || len(got.Items) != 2 || len(got.Items[0].Later) != 1 {
		t.Fatalf("%+v", got)
	}
	// The added record learns of the later change only through a proposal.
	var told mail.Item
	e.ext(200, "/ext/mail/item", map[string]any{"project_id": e.p.ID, "thread_id": got.ThreadID, "item_id": "i1", "action": "update"}, &told)
	e.ext(409, "/ext/mail/item", map[string]any{"project_id": e.p.ID, "thread_id": got.ThreadID, "item_id": "i1", "action": "update"}, nil)
	if after, _ := e.db.Record(t.Context(), e.p.ID, added.RecordID); after.Body != record.Body || told.Told != 1 {
		t.Fatalf("changed without approval: %+v", after)
	}
	proposals, err := e.db.Proposals(t.Context(), e.p.ID, "pending")
	if err != nil || !slices.ContainsFunc(proposals, func(x core.Proposal) bool {
		return x.Action == "update" && x.RecordID == added.RecordID && strings.Contains(*x.Fields.Body, "Delivery moved")
	}) {
		t.Fatal(proposals, err)
	}
	calls = fakeclaude.Calls(e.log)
	stdin := calls[len(calls)-1].Stdin
	_, messages, _ := strings.Cut(stdin, "\nMESSAGES")
	if strings.Contains(messages, "shop drawings") || !strings.Contains(messages, "500 TR") || strings.Contains(messages, "alternative chiller") {
		t.Fatalf("only what is new goes to the agent:\n%s", messages)
	}

	// An answer needs a sentence that exists.
	var answer struct {
		Answer string
		Lines  []mail.Line
	}
	ask := map[string]any{"project_id": e.p.ID, "thread_id": got.ThreadID, "question": "capacity?"}
	t.Setenv("FAKE_PLAIN", `{"answer":"It is 700 TR","lines":["m2.1"]}`)
	e.ext(200, "/ext/mail/ask", ask, &answer)
	if answer.Answer != "" {
		t.Fatal("invented number shown", answer)
	}
	t.Setenv("FAKE_PLAIN", `{"answer":"Delivery moves one week","lines":["m2.1"]}`)
	e.ext(200, "/ext/mail/ask", ask, &answer)
	if answer.Answer == "" || len(answer.Lines) != 1 {
		t.Fatal(answer)
	}

	// A tool call stops the run.
	t.Setenv("FAKE_PLAIN_TOOL", "1")
	e.ext(502, "/ext/mail/ask", ask, nil)

	// Another project cannot open the thread.
	other, err := e.db.CreateProject(t.Context(), core.Project{Slug: "two", Name: "Two", RootDir: filepath.Join(t.TempDir(), "two")})
	if err != nil {
		t.Fatal(err)
	}
	e.ext(404, "/ext/mail/forget", map[string]any{"project_id": other.ID, "thread_id": got.ThreadID}, nil)
	e.ext(204, "/ext/mail/forget", map[string]any{"project_id": e.p.ID, "thread_id": got.ThreadID}, nil)
}

func TestEMLDrop(t *testing.T) {
	e := newRealEnv(t)
	e.pair()
	var form bytes.Buffer
	w := multipart.NewWriter(&form)
	f, _ := w.CreateFormFile("file", "m.eml")
	_, _ = f.Write([]byte("From: a@example.com\r\nSubject: =?utf-8?q?=D9=85=D8=AD=D8=B6=D8=B1?=\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nتم اعتماد المخطط.\r\n"))
	w.Close()
	status, body := e.send("POST", "/ext/mail/eml", extOrigin(), e.token, "", w.FormDataContentType(), form.Bytes())
	var thread mail.Thread
	_ = json.Unmarshal(body, &thread)
	if status != 200 || thread.Subject != "محضر" || !strings.Contains(thread.Messages[0].Text, "تم اعتماد المخطط") {
		t.Fatal(status, string(body))
	}
}

func waitFor(t *testing.T, ready func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ready(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not ready in time")
		}
	}
}
