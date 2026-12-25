package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"projectmanager/internal/agent"
	"projectmanager/internal/agent/fakeclaude"
	"projectmanager/internal/core"
	"projectmanager/internal/rc"
	"projectmanager/internal/server/fakestore"
	"projectmanager/internal/store"
)

func TestMain(m *testing.M) {
	fakeclaude.Main()
	os.Exit(m.Run())
}

type ingestor struct {
	mu   sync.Mutex
	asks []string
	busy bool
}

func (i *ingestor) Run(context.Context) error { return nil }
func (i *ingestor) Request(id int64, force bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.asks = append(i.asks, fmt.Sprintf("%d %v", id, force))
}
func (i *ingestor) Status(int64) core.IngestStatus { return core.IngestStatus{Total: 2, Done: 2} }
func (i *ingestor) Busy() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.busy
}
func (i *ingestor) count() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return len(i.asks)
}

type vault struct {
	mu    sync.Mutex
	synct int
}

func (v *vault) Sync(context.Context, int64) (core.VaultResult, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.synct++
	return core.VaultResult{Written: 3}, nil
}
func (v *vault) count() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.synct
}

type env struct {
	t      *testing.T
	s      *fakestore.Store
	srv    *Server
	ing    *ingestor
	vault  *vault
	base   string
	client *http.Client
	home   string
	dir    string // parent of project folders
	plans  []rc.Plan
}

type handlerTransport struct{ http.Handler }

func (h handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.RemoteAddr = "127.0.0.1:32000"
	if r.Host == "" {
		r.Host = r.URL.Host
	}
	if r.Body != nil {
		defer r.Body.Close()
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	res := w.Result()
	res.Request = r
	return res, nil
}

func newEnv(t *testing.T) *env {
	t.Helper()
	path, _ := fakeclaude.Setup(t)
	s := fakestore.New()
	s.SetSetting(context.Background(), "claude_path", path)
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, s: s, ing: &ingestor{}, vault: &vault{}, home: filepath.Join(tmp, "data"), dir: filepath.Join(tmp, "projects")}
	os.MkdirAll(e.home, 0o700)
	m := agent.NewManager(agent.Config{Store: s, Home: e.home, PMPath: "/opt/pm", KillDelay: 200 * time.Millisecond})
	sync := NewSyncer(e.vault, 20*time.Millisecond)
	e.srv = New(Options{Store: s, Ingestor: e.ing, Vault: sync, Agent: m, Home: e.home, ProjectsDir: e.dir,
		UserHome: filepath.Join(tmp, "user"), PMPath: "/opt/pm", Version: "test", Token: "secret-token",
		OCR:    core.OCRInfo{Engine: "vision", Arabic: true},
		Launch: func(p rc.Plan) error { e.plans = append(e.plans, p); return nil },
		Today:  func() string { return "2026-06-10" }})
	e.srv.SetPort(18180)
	e.base = "http://127.0.0.1:18180"
	jar, _ := cookiejar.New(nil)
	e.client = &http.Client{Jar: jar, Timeout: 20 * time.Second, Transport: handlerTransport{e.srv.Handler()}}
	t.Cleanup(func() {
		e.srv.Stop()
		m.Close()
		sync.Close()
	})
	res, err := e.client.Get(e.base + "/?t=secret-token")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.Request.URL.RawQuery != "" || res.StatusCode != 200 {
		t.Fatalf("token redirect: %d %s", res.StatusCode, res.Request.URL)
	}
	return e
}

func (e *env) do(method, path, body string) (int, []byte, http.Header) {
	e.t.Helper()
	req, err := http.NewRequest(method, e.base+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	if method != "GET" {
		req.Header.Set("Origin", e.base)
	}
	res, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b, res.Header
}

// want checks the status and decodes the reply into out when given.
func (e *env) want(status int, method, path, body string, out any) []byte {
	e.t.Helper()
	got, b, _ := e.do(method, path, body)
	if got != status {
		e.t.Fatalf("%s %s: %d, want %d: %s", method, path, got, status, b)
	}
	if status >= 400 {
		var fail struct {
			Error struct{ Code, Message string }
		}
		codes := map[int]string{400: "invalid", 401: "unauthorized", 403: "forbidden", 404: "not_found", 409: "conflict", 500: "internal", 503: "agent_unavailable"}
		if err := json.Unmarshal(b, &fail); err != nil || fail.Error.Code != codes[status] || fail.Error.Message == "" {
			e.t.Fatalf("%s %s: error body %s", method, path, b)
		}
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			e.t.Fatalf("%s %s: %v: %s", method, path, err, b)
		}
	}
	return b
}

func (e *env) newProject(name string) core.Project {
	e.t.Helper()
	var p core.Project
	e.want(201, "POST", "/api/projects", `{"name":`+fmt.Sprintf("%q", name)+`}`, &p)
	return p
}

func TestSecurity(t *testing.T) {
	e := newEnv(t)
	req := func(method, path, host, origin string, cookie bool) int {
		r, _ := http.NewRequest(method, e.base+path, strings.NewReader(`{}`))
		if host != "" {
			r.Host = host
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		c := &http.Client{Transport: e.client.Transport}
		if cookie {
			c = e.client
		}
		res, err := c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	port := strings.TrimPrefix(e.base, "http://127.0.0.1:")
	for _, tt := range []struct {
		method, path, host, origin string
		cookie                     bool
		want                       int
	}{
		{"GET", "/api/projects", "", "", true, 200},
		{"GET", "/api/projects", "localhost:" + port, "", false, 401},
		{"GET", "/api/projects", "evil.test:" + port, "", true, 403},
		{"GET", "/api/projects", "127.0.0.1:1", "", true, 403},
		{"GET", "/", "evil.test", "", false, 403},
		{"GET", "/api/projects", "", "", false, 401},
		{"PUT", "/api/settings", "", "", true, 403},
		{"PUT", "/api/settings", "", "http://evil.test", true, 403},
		{"PUT", "/api/settings", "", "http://127.0.0.1:1", true, 403},
		{"PUT", "/api/settings", "", e.base, false, 401},
		{"PUT", "/api/settings", "", e.base, true, 200},
		{"OPTIONS", "/api/settings", "", "http://evil.test", false, 403},
	} {
		if got := req(tt.method, tt.path, tt.host, tt.origin, tt.cookie); got != tt.want {
			t.Errorf("%+v: got %d", tt, got)
		}
	}
	// A wrong token sets no cookie.
	c := &http.Client{Transport: e.client.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, _ := c.Get(e.base + "/?t=wrong")
	if res.StatusCode != 303 || len(res.Cookies()) != 0 {
		t.Error("wrong token:", res.StatusCode, res.Cookies())
	}
	res, _ = c.Get(e.base + "/?t=secret-token")
	ck := res.Cookies()[0]
	if ck.Name != "pm_"+port || !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode {
		t.Errorf("cookie: %+v", ck)
	}
	_, _, h := e.do("GET", "/api/settings", "")
	if !strings.Contains(h.Get("Content-Security-Policy"), "default-src 'self'") || h.Get("Cache-Control") != "no-store" ||
		h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" || h.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("headers: %v", h)
	}
	big := `{"name":"` + strings.Repeat("a", 2<<20) + `"}`
	e.want(400, "POST", "/api/projects", big, nil)
	e.want(404, "GET", "/api/nothing", "", nil)
}

func TestProjectsAndSettings(t *testing.T) {
	e := newEnv(t)
	b := e.want(200, "GET", "/api/projects", "", nil)
	if strings.TrimSpace(string(b)) != `{"projects":[]}` {
		t.Errorf("empty list: %s", b)
	}
	db, err := store.Open(t.Context(), filepath.Join(e.home, "projects-test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	fake, err := e.s.Setting(t.Context(), "claude_path")
	if err != nil || fake == "" {
		t.Fatalf("test CLI is not configured: %v", err)
	}
	if err := db.SetSetting(t.Context(), "claude_path", fake); err != nil {
		t.Fatal(err)
	}
	e.srv.Store = db
	p := e.newProject("Tower Build")
	if p.Slug != "tower-build" || p.RootDir != filepath.Join(e.dir, "tower-build") || p.DocsDir != filepath.Join(p.RootDir, "docs") {
		t.Fatalf("project: %+v", p)
	}
	for _, d := range []string{p.DocsDir, filepath.Join(p.RootDir, "vault", "Notes")} {
		if st, err := os.Stat(d); err != nil || !st.IsDir() {
			t.Error("missing folder", d)
		}
	}
	if q := e.newProject("Tower Build"); q.Slug != "tower-build-2" {
		t.Error(q.Slug)
	}
	if q := e.newProject("مشروع"); q.Slug != "project" {
		t.Error(q.Slug)
	}
	ext := t.TempDir()
	var x core.Project
	e.want(201, "POST", "/api/projects", `{"name":"Ext","docs_dir":`+fmt.Sprintf("%q", ext)+`}`, &x)

	for _, body := range []string{
		`{}`, `{"name":"  "}`, `not json`, `{"name":"a","extra":1}`,
		`{"name":"a","root_dir":"relative"}`, `{"name":"a","root_dir":"/"}`,
		fmt.Sprintf(`{"name":"a","root_dir":%q}`, e.srv.UserHome),
		fmt.Sprintf(`{"name":"a","root_dir":%q}`, filepath.Dir(e.srv.UserHome)),
		fmt.Sprintf(`{"name":"a","root_dir":%q}`, filepath.Join(p.RootDir, "sub")),
		fmt.Sprintf(`{"name":"a","root_dir":%q}`, e.dir),
		fmt.Sprintf(`{"name":"a","root_dir":%q}`, e.home),
		fmt.Sprintf(`{"name":"a","docs_dir":%q}`, filepath.Join(ext, "nope")),
		fmt.Sprintf(`{"name":"a","docs_dir":%q}`, p.DocsDir),
	} {
		e.want(400, "POST", "/api/projects", body, nil)
	}

	P := fmt.Sprintf("/api/projects/%d", p.ID)
	e.want(200, "GET", P, "", nil)
	e.want(404, "GET", "/api/projects/999", "", nil)
	e.want(404, "GET", "/api/projects/abc", "", nil)
	var up core.Project
	e.want(200, "PATCH", P, `{"status":"on_hold","name":"Tower"}`, &up)
	if up.Status != "on_hold" || up.Name != "Tower" {
		t.Error(up)
	}
	e.want(400, "PATCH", P, `{"status":"gone"}`, nil)
	e.want(400, "PATCH", P, `{"name":""}`, nil)
	e.want(400, "PATCH", P, `{"slug":"x"}`, nil)
	e.want(200, "PATCH", P, `{"archived":true}`, nil)
	b = e.want(200, "GET", "/api/projects", "", nil)
	if strings.Contains(string(b), `"tower-build"`) {
		t.Error("archived project listed")
	}
	b = e.want(200, "GET", "/api/projects?archived=1", "", nil)
	if !strings.Contains(string(b), `"tower-build"`) {
		t.Error("archived project not listed with archived=1")
	}

	var st settings
	e.want(200, "GET", "/api/settings", "", &st)
	if st != (settings{1.00, "on", "sonnet", "low", 0.5, "en", 0, filepath.Join(e.dir, "example-project"), filepath.Join(e.srv.UserHome, "Documents", "Project files")}) {
		t.Errorf("defaults: %+v", st)
	}
	n := e.ing.count()
	e.want(200, "PUT", "/api/settings", fmt.Sprintf(`{"language":"ar","focused_project":%d,"model":"haiku","effort":"medium","max_budget_usd":1.25}`, p.ID), &st)
	if st != (settings{1.00, "on", "haiku", "medium", 1.25, "ar", p.ID, filepath.Join(e.dir, "example-project"), filepath.Join(e.srv.UserHome, "Documents", "Project files")}) || e.ing.count() != n+1 {
		t.Errorf("saved: %+v", st)
	}
	for _, body := range []string{`{"language":"fr"}`, `{"effort":"max"}`, `{"max_budget_usd":0}`, `{"max_budget_usd":100}`, `{"model":"a b"}`, `{"claude_path":"/x"}`} {
		e.want(400, "PUT", "/api/settings", body, nil)
	}
	e.want(404, "PUT", "/api/settings", `{"focused_project":999}`, nil)

	var health struct {
		Version string
		Agent   agent.Health
		OCR     core.OCRInfo
	}
	e.want(200, "GET", "/api/health", "", &health)
	if health.Version != "test" || !health.Agent.LoggedIn || health.Agent.Plan != "pro" || health.OCR.Engine != "vision" {
		t.Errorf("health: %+v", health)
	}

	e.want(400, "DELETE", P, `{"confirm":"wrong"}`, nil)
	e.want(204, "DELETE", P, `{"confirm":"tower-build"}`, nil)
	e.want(404, "GET", P, "", nil)
	e.want(404, "DELETE", P, `{"confirm":"tower-build"}`, nil)
	if _, err := os.Stat(p.DocsDir); err != nil {
		t.Error("delete removed files")
	}
	e.want(200, "GET", "/api/settings", "", &st)
	if st.Focused != 0 {
		t.Error("focus kept after delete")
	}
}

func multipartBody(t *testing.T, names ...string) (string, *bytes.Buffer) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for _, n := range names {
		h := textproto.MIMEHeader{}
		esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(n)
		h.Set("Content-Disposition", `form-data; name="file"; filename="`+esc+`"`)
		part, err := w.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}
		part.Write([]byte("content of " + n))
	}
	w.Close()
	return w.FormDataContentType(), &b
}

func (e *env) upload(p core.Project, names ...string) (int, string) {
	ct, body := multipartBody(e.t, names...)
	req, _ := http.NewRequest("POST", fmt.Sprintf("%s/api/projects/%d/documents", e.base, p.ID), body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Origin", e.base)
	res, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestDocuments(t *testing.T) {
	e := newEnv(t)
	p := e.newProject("Docs")
	P := fmt.Sprintf("/api/projects/%d", p.ID)

	names := []string{"plan.pdf", "خطة.docx", "../escape.txt", `..\win.txt`, "/etc/passwd.txt", "con.txt", "COM1.pdf", ".hidden.md", "a:b.txt", "run.exe", "noext", "trail.txt.", ".."}
	code, body := e.upload(p, names...)
	var res struct {
		Saved    []string
		Rejected []rejected
	}
	if err := json.Unmarshal([]byte(body), &res); err != nil || code != 201 {
		t.Fatal(code, body)
	}
	if len(res.Saved) != 2 || len(res.Rejected) != len(names)-2 {
		t.Fatalf("saved %v rejected %v", res.Saved, res.Rejected)
	}
	if _, err := os.Stat(filepath.Join(p.RootDir, "escape.txt")); err == nil {
		t.Fatal("upload escaped the documents folder")
	}
	code, body = e.upload(p, "plan.pdf", "plan.pdf")
	if code != 201 || !strings.Contains(body, "plan (2).pdf") || !strings.Contains(body, "plan (3).pdf") {
		t.Error("overwrite:", body)
	}
	left, _ := os.ReadDir(p.DocsDir)
	if len(left) != 4 {
		t.Errorf("files: %v", left)
	}
	if b, _ := os.ReadFile(filepath.Join(p.DocsDir, "plan.pdf")); string(b) != "content of plan.pdf" {
		t.Error("content", string(b))
	}
	e.want(400, "POST", P+"/documents", `{}`, nil)
	e.want(404, "POST", "/api/projects/999/documents", ``, nil)

	// A symlinked documents folder that leads elsewhere is not written to.
	q := e.newProject("Link")
	outside := t.TempDir()
	os.Remove(q.DocsDir)
	if err := os.Symlink(outside, q.DocsDir); err == nil {
		if code, _ := e.upload(q, "a.txt"); code != 409 {
			t.Error("symlinked folder:", code)
		}
	}
	var x core.Project
	e.want(201, "POST", "/api/projects", fmt.Sprintf(`{"name":"Ext","docs_dir":%q}`, outside), &x)
	if code, _ := e.upload(x, "a.txt"); code != 409 {
		t.Error("external folder:", code)
	}

	e.s.Docs = []core.Document{{ID: 7, ProjectID: p.ID, Title: "plan", Status: "ready", Warning: "1 attachment not read: a.zip", Meta: json.RawMessage(`{}`)}}
	b := e.want(200, "GET", P+"/documents", "", nil)
	if !strings.Contains(string(b), `"ingest":{`) || !strings.Contains(string(b), `"title":"plan"`) ||
		!strings.Contains(string(b), `"warning":"1 attachment not read: a.zip"`) {
		t.Error(string(b))
	}
	var d core.Document
	e.want(400, "POST", P+"/documents/7/main", `{}`, nil)
	e.want(404, "POST", P+"/documents/8/main", `{"main":true}`, nil)
	e.want(404, "POST", fmt.Sprintf("/api/projects/%d/documents/7/main", q.ID), `{"main":true}`, nil)
	e.want(200, "POST", P+"/documents/7/main", `{"main":true}`, &d)
	if !d.Main {
		t.Fatal(d)
	}
	e.want(200, "POST", P+"/documents/7/main", `{"main":false}`, &d)
	if d.Main {
		t.Fatal(d)
	}

	e.want(200, "POST", P+"/documents/7/exclude", `{"excluded":true}`, &d)
	if d.Status != "excluded" || d.Warning != "" {
		t.Error(d)
	}
	e.want(200, "POST", P+"/documents/7/exclude", `{"excluded":false}`, nil)
	e.want(400, "POST", P+"/documents/7/exclude", `{}`, nil)
	e.want(404, "POST", P+"/documents/8/exclude", `{"excluded":true}`, nil)
	e.want(202, "POST", P+"/scan", `{"force":true}`, nil)
	if e.ing.asks[len(e.ing.asks)-1] != fmt.Sprintf("%d true", p.ID) {
		t.Error(e.ing.asks)
	}
	e.want(400, "POST", P+"/scan", `x`, nil)

	id := e.s.AddChunk(p.ID, "Plan", "p. 1", "the budget")
	b = e.want(200, "GET", P+"/search?q=budget", "", nil)
	if !strings.Contains(string(b), `"excerpt":"the budget"`) {
		t.Error(string(b))
	}
	if b = e.want(200, "GET", P+"/search?q=", "", nil); strings.TrimSpace(string(b)) != `{"hits":[]}` {
		t.Error(string(b))
	}
	e.want(400, "GET", P+"/search?q=a&limit=99", "", nil)
	e.want(200, "GET", fmt.Sprintf("%s/chunks/%d?around=1", P, id), "", nil)
	e.want(404, "GET", fmt.Sprintf("/api/projects/%d/chunks/%d", q.ID, id), "", nil)
	e.want(400, "GET", fmt.Sprintf("%s/chunks/%d?around=9", P, id), "", nil)
}

func TestRecordsProposalsViews(t *testing.T) {
	e := newEnv(t)
	p := e.newProject("Alpha")
	P := fmt.Sprintf("/api/projects/%d", p.ID)
	var rec core.Record
	e.want(201, "POST", P+"/records", `{"kind":"task","title":"Old task","due":"2026-06-01"}`, &rec)
	e.want(201, "POST", P+"/records", `{"kind":"task","title":"Soon","due":"2026-06-12","status":"blocked"}`, nil)
	e.want(201, "POST", P+"/records", `{"kind":"risk","title":"Big risk","probability":4,"impact":4}`, nil)
	e.want(201, "POST", P+"/records", `{"kind":"risk","title":"Small risk","probability":1,"impact":2}`, nil)
	e.want(400, "POST", P+"/records", `{"kind":"thing","title":"x"}`, nil)
	e.want(400, "POST", P+"/records", `{"kind":"task"}`, nil)
	e.want(400, "POST", P+"/records", `{"kind":"task","title":"x","id":3}`, nil)

	R := fmt.Sprintf("%s/records/%d", P, rec.ID)
	e.want(200, "GET", R, "", nil)
	e.want(200, "PATCH", R, `{"owner":"Sara"}`, &rec)
	e.want(400, "PATCH", R, `{"status":"nope"}`, nil)
	e.want(404, "PATCH", P+"/records/999", `{"owner":"x"}`, nil)
	e.want(404, "GET", P+"/records/x", "", nil)
	other := e.newProject("Beta")
	e.want(404, "GET", fmt.Sprintf("/api/projects/%d/records/%d", other.ID, rec.ID), "", nil)
	b := e.want(200, "GET", P+"/records?kind=task&status=open&owner=sara&due_before=2026-06-05&q=old", "", nil)
	if !strings.Contains(string(b), "Old task") || strings.Contains(string(b), "Soon") {
		t.Error(string(b))
	}
	e.want(400, "GET", P+"/records?kind=zz", "", nil)
	e.want(400, "GET", P+"/records?due_before=soon", "", nil)

	title, kind := "From minutes", "task"
	prop, _ := e.s.CreateProposal(context.Background(), core.Proposal{ProjectID: p.ID, Action: "create", Fields: core.RecordPatch{Kind: &kind, Title: &title}})
	rej, _ := e.s.CreateProposal(context.Background(), core.Proposal{ProjectID: p.ID, Action: "create", Fields: core.RecordPatch{Kind: &kind, Title: &title}})
	b = e.want(200, "GET", P+"/proposals?status=pending", "", nil)
	if !strings.Contains(string(b), "From minutes") {
		t.Error(string(b))
	}
	e.want(400, "GET", P+"/proposals?status=zz", "", nil)

	var today struct {
		Summary   core.ProjectSummary
		Overdue   []core.Record
		DueSoon   []core.Record `json:"due_soon"`
		Blocked   []core.Record
		HighRisks []core.Record `json:"high_risks"`
		Proposals []core.Proposal
	}
	e.want(200, "GET", P+"/today", "", &today)
	if len(today.Overdue) != 1 || len(today.DueSoon) != 1 || len(today.Blocked) != 1 || len(today.HighRisks) != 1 || len(today.Proposals) != 2 || today.Summary.Project.ID != p.ID {
		t.Errorf("today: %+v", today)
	}

	var decided struct {
		Proposal core.Proposal
		Record   *core.Record
	}
	url := fmt.Sprintf("%s/proposals/%d", P, prop.ID)
	e.want(200, "POST", url, `{"accept":true}`, &decided)
	if decided.Record == nil || decided.Record.Title != "From minutes" || decided.Proposal.Status != "accepted" {
		t.Errorf("accept: %+v", decided)
	}
	e.want(409, "POST", url, `{"accept":true}`, nil)
	b = e.want(200, "POST", fmt.Sprintf("%s/proposals/%d", P, rej.ID), `{"accept":false}`, nil)
	if !strings.Contains(string(b), `"record":null`) {
		t.Error(string(b))
	}
	e.want(400, "POST", url, `{}`, nil)
	e.want(404, "POST", P+"/proposals/999", `{"accept":true}`, nil)

	b = e.want(200, "GET", "/api/portfolio", "", nil)
	for _, s := range []string{`"Alpha"`, `"Beta"`, "Old task", "Big risk"} {
		if !strings.Contains(string(b), s) {
			t.Error("portfolio lacks", s)
		}
	}
	code, body, h := e.do("GET", P+"/report?days=30", "")
	if code != 200 || !strings.HasPrefix(h.Get("Content-Type"), "text/markdown") || !strings.Contains(h.Get("Content-Disposition"), "alpha-status-2026-06-10.md") || !strings.Contains(string(body), "Old task") {
		t.Error(code, h, string(body))
	}
	e.want(400, "GET", P+"/report?days=0", "", nil)
	var vr core.VaultResult
	e.want(200, "POST", P+"/vault/sync", "", &vr)
	if vr.Written != 3 || vr.Kept == nil {
		t.Error(vr)
	}
	e.want(204, "DELETE", R, "", nil)
	e.want(404, "DELETE", R, "", nil)
	e.want(200, "GET", "/api/usage?days=7", "", nil)
	e.want(400, "GET", "/api/usage?days=x", "", nil)

	// Record changes are merged into few vault syncs.
	before := e.vault.count()
	for range 5 {
		e.srv.Vault.Request(p.ID)
	}
	time.Sleep(200 * time.Millisecond)
	if n := e.vault.count() - before; n < 1 || n > 2 {
		t.Errorf("%d syncs for 5 requests", n)
	}
}

func TestRemoteControl(t *testing.T) {
	e := newEnv(t)
	p := e.newProject("Phone")
	P := fmt.Sprintf("/api/projects/%d", p.ID)
	for _, tt := range []struct{ key, value, message string }{
		{"FAKE_VERSION", "2.1.276", "too old"},
		{"FAKE_SIGNED_OUT", "1", "not signed in"},
		{"FAKE_AUTH_METHOD", "api_key", "Claude subscription"},
	} {
		t.Run(tt.key, func(t *testing.T) {
			t.Setenv(tt.key, tt.value)
			b := e.want(503, "POST", P+"/rc", "", nil)
			if !strings.Contains(string(b), tt.message) || len(e.plans) != 0 {
				t.Fatalf("preflight: %s; launches: %d", b, len(e.plans))
			}
			for _, path := range []string{filepath.Join(p.RootDir, "CLAUDE.md"), filepath.Join(p.RootDir, ".mcp.json"), filepath.Join(e.home, "rc")} {
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("wrote files before preflight: %s: %v", path, err)
				}
			}
		})
	}
	var out struct {
		TerminalOpened  bool `json:"terminal_opened"`
		Command, Folder string
	}
	e.want(200, "POST", P+"/rc", "", &out)
	if !out.TerminalOpened || out.Folder != p.RootDir || len(e.plans) != 1 || !strings.Contains(out.Command, "remote-control") {
		t.Errorf("%+v", out)
	}
	os.WriteFile(filepath.Join(p.RootDir, "CLAUDE.md"), []byte("mine"), 0o600)
	b := e.want(409, "POST", P+"/rc", "", nil)
	if !strings.Contains(string(b), "CLAUDE.md") {
		t.Error(string(b))
	}
	e.s.SetSetting(context.Background(), "claude_path", "/nowhere")
	e.want(503, "POST", P+"/rc", "", nil)
}

// sse reads events until "done".
func (e *env) sse(turn string) (names []string, done core.Turn) {
	e.t.Helper()
	res, err := e.client.Get(e.base + "/api/turns/" + url.PathEscape(turn) + "/events")
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
		e.t.Fatal(res.Status, res.Header)
	}
	sc := bufio.NewScanner(res.Body)
	name := ""
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
			name = v
			names = append(names, v)
		}
		if v, ok := strings.CutPrefix(sc.Text(), "data: "); ok && name == "done" {
			if err := json.Unmarshal([]byte(v), &done); err != nil {
				e.t.Fatal(err)
			}
			return names, done
		}
	}
	e.t.Fatal("stream ended without done", names)
	return
}

func TestChat(t *testing.T) {
	e := newEnv(t)
	p := e.newProject("Alpha")
	id := e.s.AddChunk(p.ID, "Plan", "p. 1", "The budget is 500.")
	ref := fmt.Sprintf("c:%d", id)
	t.Setenv("FAKE_REF", ref)
	C := fmt.Sprintf("/api/chat/%d", p.ID)

	b := e.want(200, "GET", C, "", nil)
	if strings.TrimSpace(string(b)) != `{"session":null,"turns":[]}` {
		t.Error(string(b))
	}
	for _, body := range []string{`{}`, `{"question":"  "}`, `{"question":"` + strings.Repeat("a", 4001) + `"}`, `x`} {
		e.want(400, "POST", C, body, nil)
	}
	e.want(404, "POST", "/api/chat/999", `{"question":"x"}`, nil)
	e.want(404, "GET", "/api/chat/abc", "", nil)
	e.want(404, "GET", "/api/turns/nope/events", "", nil)
	e.want(404, "POST", "/api/turns/nope/cancel", "", nil)

	// A slow turn: busy, streaming and cancel.
	var started struct {
		TurnID string `json:"turn_id"`
	}
	e.want(202, "POST", C, `{"question":"hang"}`, &started)
	if code, b, _ := e.do("POST", "/api/update/apply", `{"version":"0.2.0"}`); code != 409 || !strings.Contains(string(b), "running question") {
		t.Fatal(code, string(b))
	}
	e.want(409, "POST", C, `{"question":"again"}`, nil)
	e.want(409, "POST", C+"/reset", "", nil)
	e.want(409, "DELETE", fmt.Sprintf("/api/projects/%d", p.ID), `{"confirm":"alpha"}`, nil)
	result := make(chan core.Turn)
	go func() {
		_, done := e.sse(started.TurnID)
		result <- done
	}()
	time.Sleep(100 * time.Millisecond)
	e.want(204, "POST", "/api/turns/"+started.TurnID+"/cancel", "", nil)
	select {
	case done := <-result:
		if done.Status != "cancelled" {
			t.Error(done.Status, done.Error)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no done event after cancel")
	}

	// The retrieval the tool server would have logged, for the session in use.
	sess, _ := e.s.ActiveSession(context.Background(), p.ID)
	e.s.LogRetrievals(context.Background(), []core.Retrieval{{SessionID: sess.ID, ProjectID: p.ID, Ref: ref, Text: "The budget is 500."}})
	e.want(202, "POST", C, `{"question":"budget?"}`, &started)
	names, done := e.sse(started.TurnID)
	if done.Status != "grounded" || done.Answer != "The budget is 500 [1]." || len(done.Citations) != 1 || names[len(names)-1] != "done" {
		t.Errorf("done: %+v %v", done, names)
	}
	// Connecting after the end returns done at once.
	names, again := e.sse(started.TurnID)
	if len(names) != 1 || again.Answer != done.Answer {
		t.Error(names, again)
	}
	e.want(204, "POST", "/api/turns/"+started.TurnID+"/cancel", "", nil)
	b = e.want(200, "GET", C+"?limit=1", "", nil)
	if strings.Contains(string(b), "raw_answer") || !strings.Contains(string(b), "budget?") || strings.Contains(string(b), `"session":null`) {
		t.Error(string(b))
	}
	e.want(400, "GET", C+"?limit=0", "", nil)
	e.want(204, "POST", C+"/reset", "", nil)
	e.want(200, "GET", "/api/chat/portfolio", "", nil)
	e.want(204, "POST", "/api/chat/portfolio/reset", "", nil)

	e.s.SetSetting(context.Background(), "claude_path", "/nowhere")
	e.want(503, "POST", C, `{"question":"x"}`, nil)
}

func TestStaticAndInstance(t *testing.T) {
	e := newEnv(t)
	code, body, _ := e.do("GET", "/", "")
	if code != 200 || !strings.Contains(string(body), "<!doctype html>") {
		t.Error(code)
	}
	home := t.TempDir()
	port := e.srv.listenPort()
	me := Instance{Port: port, PID: 1, Token: "secret-token"}
	if _, ok := Running(home); ok {
		t.Error("running without a file")
	}
	// A stale record cannot claim the data folder or survive publication.
	if err := os.WriteFile(instanceFile(home), []byte(`{"port":1,"pid":9,"token":"old"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	lock, err := AcquireInstance(home)
	if err != nil || lock == nil {
		t.Fatal(lock, err)
	}
	if other, err := AcquireInstance(home); other != nil || err != nil {
		t.Fatalf("second acquisition before publication: %v %v", other, err)
	}
	if err := PublishInstance(lock, me); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(instanceFile(home)); err != nil || st.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Fatalf("server.json permissions: %v %v", st, err)
	}
	if got, err := readInstance(home); err != nil || got != me {
		t.Fatalf("published instance: %+v %v", got, err)
	}
	ReleaseInstance(lock)
	if _, err := os.Stat(instanceFile(home)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("record survived release: %v", err)
	}
	next, err := AcquireInstance(home)
	if err != nil || next == nil {
		t.Fatalf("lock survived close: %v %v", next, err)
	}
	ReleaseInstance(next)
}

func TestApprovalReviewShowsPreviousValuesAlongsideClears(t *testing.T) {
	e := newEnv(t)
	p := e.newProject("Proposal review")
	base := fmt.Sprintf("/api/projects/%d", p.ID)
	var rec core.Record
	e.want(201, "POST", base+"/records", `{"kind":"task","title":"Task","owner":"Sam","body":"Original detail","due":"2026-06-12"}`, &rec)
	empty, done := "", "done"
	prop, err := e.s.CreateProposal(t.Context(), core.Proposal{ProjectID: p.ID, Action: "update", RecordID: rec.ID,
		Fields: core.RecordPatch{Owner: &empty, Body: &empty, Due: &empty, Status: &done}})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/today", "/proposals?status=pending"} {
		var result struct{ Proposals []approvalCard }
		e.want(200, "GET", base+path, "", &result)
		if len(result.Proposals) != 1 {
			t.Fatal(result)
		}
		card := result.Proposals[0]
		if card.Previous == nil || card.Previous.Owner != "Sam" || card.Previous.Body != "Original detail" ||
			card.Previous.Due != "2026-06-12" || card.Previous.Status != "todo" ||
			card.Fields.Owner == nil || *card.Fields.Owner != "" || card.Fields.Body == nil || *card.Fields.Body != "" ||
			card.Fields.Due == nil || *card.Fields.Due != "" {
			t.Fatalf("proposal payload: %+v", card)
		}
	}
	e.want(200, "POST", fmt.Sprintf("%s/proposals/%d", base, prop.ID), `{"accept":true}`, nil)
	e.want(200, "GET", fmt.Sprintf("%s/records/%d", base, rec.ID), "", &rec)
	if rec.Owner != "" || rec.Body != "" || rec.Due != "" || rec.Status != done {
		t.Fatal(rec)
	}
}

type blockingVault struct{ started chan context.Context }

func (v blockingVault) Sync(ctx context.Context, _ int64) (core.VaultResult, error) {
	v.started <- ctx
	<-ctx.Done()
	return core.VaultResult{}, ctx.Err()
}

func TestVaultSyncDeadlinesQueueAndShutdown(t *testing.T) {
	v := blockingVault{make(chan context.Context, 2)}
	s := NewSyncer(v, time.Millisecond)
	t.Cleanup(s.Close)
	manual := make(chan error, 1)
	go func() { _, err := s.Now(t.Context(), 1); manual <- err }()
	active := <-v.started
	if at, ok := active.Deadline(); !ok || time.Until(at) > core.VaultSyncTimeout {
		t.Fatal("manual sync missing deadline")
	}
	s.Request(1) // waits behind the manual sync
	wait, cancelWait := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancelWait()
	queued := make(chan error, 1)
	go func() { _, err := s.Now(wait, 1); queued <- err }()
	select {
	case err := <-queued:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("vault queue ignored caller deadline")
	}
	s.Request(2)
	select {
	case ctx := <-v.started:
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("scheduled sync missing deadline")
		}
	case <-time.After(time.Second):
		t.Fatal("scheduled sync never started")
	}

	closed := make(chan struct{})
	go func() { s.Close(); close(closed) }()
	select {
	case <-closed:
		if err := <-manual; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown did not cancel vault waits")
	}
}

func TestInstanceLockAcrossProcessExit(t *testing.T) {
	const testHome = "PM_INSTANCE_LOCK_TEST_HOME"
	if home := os.Getenv(testHome); home != "" {
		lock, err := AcquireInstance(home)
		if err != nil || lock == nil {
			t.Fatal(lock, err)
		}
		if err := PublishInstance(lock, Instance{PID: os.Getpid(), Port: 1, Token: "test"}); err != nil {
			t.Fatal(err)
		}
		fmt.Println("locked")
		_, _ = io.Copy(io.Discard, os.Stdin)
		ReleaseInstance(lock)
		return
	}
	home := t.TempDir()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestInstanceLockAcrossProcessExit$")
	cmd.Env = append(os.Environ(), testHome+"="+home, "PM_HOME="+home, "PM_FAKE_CLAUDE=")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	line := make(chan string, 1)
	go func() {
		value, _ := bufio.NewReader(out).ReadString('\n')
		line <- value
	}()
	select {
	case value := <-line:
		if value != "locked\n" {
			t.Fatalf("test child: %q", value)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("test child did not acquire lock")
	}
	if lock, err := AcquireInstance(home); lock != nil || err != nil {
		t.Fatalf("lock was not exclusive across processes: %v %v", lock, err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if _, err := readInstance(home); err != nil {
		t.Fatalf("unclean exit should leave the stale record: %v", err)
	}
	lock, err := AcquireInstance(home)
	if err != nil || lock == nil {
		t.Fatal(lock, err)
	}
	ReleaseInstance(lock)
}
