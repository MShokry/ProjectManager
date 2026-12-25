package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"projectmanager/internal/core"
)

func openTest(t testing.TB) (*DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pm ? report.db")
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, path
}

func projectTest(t testing.TB, db *DB, slug string) core.Project {
	t.Helper()
	p, err := db.CreateProject(context.Background(), core.Project{Slug: slug, Name: slug, RootDir: filepath.Join(t.TempDir(), slug)})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func requireError(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("got %v, expected %v", err, target)
	}
}

func TestOpenPragmasAndBackup(t *testing.T) {
	ctx := t.Context()
	db, path := openTest(t)
	var conns []*sql.Conn
	for range 4 {
		conn, err := db.db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conns = append(conns, conn)
		for name, want := range map[string]string{
			"journal_mode": "wal", "foreign_keys": "1", "synchronous": "1", "cache_size": "-8000", "busy_timeout": "5000", "user_version": "3",
		} {
			var got string
			if err := conn.QueryRowContext(ctx, "PRAGMA "+name).Scan(&got); err != nil || got != want {
				t.Fatalf("%s = %q (%v), want %s", name, got, err, want)
			}
		}
		if _, err := conn.ExecContext(ctx, "INSERT INTO records(project_id,kind,title,status,created_at,updated_at) VALUES(-1,'task','a','todo','','')"); err == nil {
			t.Fatal("foreign keys were not enforced")
		}
	}
	for _, conn := range conns {
		_ = conn.Close()
	}

	p := projectTest(t, db, "scheduling")
	if _, err := db.CreateProject(ctx, p); !errors.Is(err, core.ErrConflict) {
		t.Fatal(err)
	}
	nested := core.Project{Slug: "nested", Name: "Nested", RootDir: filepath.Join(p.RootDir, "nested")}
	if _, err := db.CreateProject(ctx, nested); !errors.Is(err, core.ErrInvalid) {
		t.Fatal(err)
	}
	p.Name, p.Archived = "Updated", true
	updated, err := db.UpdateProject(ctx, p)
	if err != nil || updated.Name != p.Name || !updated.Archived || updated.RootDir != p.RootDir {
		t.Fatalf("update: %#v %v", updated, err)
	}
	if projects, err := db.Projects(ctx, false); err != nil || len(projects) != 0 {
		t.Fatalf("archived listing: %v %v", projects, err)
	}
	if err := db.SetSetting(ctx, "language", "ar"); err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(t.TempDir(), "backup.db")
	if err := db.Backup(ctx, copyPath); err != nil {
		t.Fatal(err)
	}
	requireError(t, db.Backup(ctx, copyPath), core.ErrConflict)
	for _, file := range []string{path, copyPath} {
		reopened, err := Open(ctx, file)
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		if value, err := reopened.Setting(ctx, "language"); err != nil || value != "ar" {
			t.Fatalf("setting: %s %v", value, err)
		}
		if got, err := reopened.Project(ctx, p.ID); err != nil || got.Name != p.Name {
			t.Fatalf("project: %v %v", got, err)
		}
	}
}

func TestConcurrentProcessWriter(t *testing.T) {
	const writesPerProcess = 360
	if path := os.Getenv("PM_TEST_WRITER_DB"); path != "" {
		db, err := Open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for range writesPerProcess {
			err := db.write(t.Context(), func(tx *sql.Tx) error {
				// A deferred transaction would occasionally fail upgrading this
				// read snapshot to a writer when the other process commits.
				var n string
				err := tx.QueryRow("SELECT value FROM settings WHERE key='count'").Scan(&n)
				if err != nil && err != sql.ErrNoRows {
					return err
				}
				_, err = tx.Exec("INSERT INTO settings VALUES ('count','1') ON CONFLICT(key) DO UPDATE SET value=CAST(value AS INTEGER)+1")
				if err == nil {
					time.Sleep(4 * time.Millisecond)
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	path := filepath.Join(t.TempDir(), "shared.db")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	results := make(chan error, 2)
	for range 2 {
		go func() {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConcurrentProcessWriter$")
			cmd.Env = append(os.Environ(), "PM_TEST_WRITER_DB="+path)
			out, err := cmd.CombinedOutput()
			if err != nil {
				err = fmt.Errorf("%w: %s", err, out)
			}
			results <- err
		}()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if t.Failed() {
		return
	}
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if n, err := db.Setting(ctx, "count"); err != nil || n != strconv.Itoa(2*writesPerProcess) {
		t.Fatalf("count %q: %v", n, err)
	}
}

func TestRecordsProposalsAndSummaries(t *testing.T) {
	db, _ := openTest(t)
	ctx := t.Context()
	amber := projectTest(t, db, "amber")
	green := projectTest(t, db, "green")
	red := projectTest(t, db, "red")
	task, risk, milestone, title := "task", "risk", "milestone", "أحمد delays"
	blank := ""
	badDate, badStatus, badKind, badRange := "2025-02-29", "closed", "other", 6
	for _, patch := range []core.RecordPatch{
		{Title: &title, Kind: &badKind}, {Title: &title, Kind: &task, Status: &badStatus},
		{Title: &title, Kind: &task, Due: &badDate}, {Title: &title, Kind: &task, Impact: &badRange},
		{Title: &blank, Kind: &task},
	} {
		_, err := db.CreateRecord(ctx, amber.ID, patch)
		requireError(t, err, core.ErrInvalid)
	}
	for kind, statuses := range core.Statuses {
		r, err := db.CreateRecord(ctx, green.ID, core.RecordPatch{Kind: &kind, Title: &kind})
		if err != nil || r.Status != statuses[0] {
			t.Fatalf("%s: %v %v", kind, r, err)
		}
		st := statuses[len(statuses)-1]
		if _, err := db.UpdateRecord(ctx, green.ID, r.ID, core.RecordPatch{Status: &st}); err != nil {
			t.Fatal(err)
		}
		if err := db.DeleteRecord(ctx, green.ID, r.ID); err != nil {
			t.Fatal(err)
		}
	}
	due, owner := "2026-12-22", "Élodie"
	r, err := db.CreateRecord(ctx, amber.ID, core.RecordPatch{Kind: &task, Title: &title, Due: &due, Owner: &owner})
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.UpdateRecord(ctx, green.ID, r.ID, core.RecordPatch{Title: &title})
	requireError(t, err, core.ErrNotFound)
	if records, err := db.Records(ctx, core.RecordFilter{Kind: task, Status: "open", Owner: "éLODIE", Text: "احمد delays"}); err != nil || len(records) != 1 {
		t.Fatalf("records: %v %v", records, err)
	}
	p, err := db.CreateProposal(ctx, core.Proposal{ProjectID: amber.ID, Action: "update", RecordID: r.ID, Fields: core.RecordPatch{Body: &title}})
	if err != nil {
		t.Fatal(err)
	}
	if unchanged, err := db.Record(ctx, amber.ID, r.ID); err != nil || unchanged.Body != "" {
		t.Fatal("proposal applied early", err)
	}
	_, _, err = db.DecideProposal(ctx, red.ID, p.ID, true)
	requireError(t, err, core.ErrNotFound)
	decision, updated, err := db.DecideProposal(ctx, amber.ID, p.ID, true)
	if err != nil || decision.Status != "accepted" || updated.Body != title {
		t.Fatalf("decide: %v %v %v", decision, updated, err)
	}
	_, _, err = db.DecideProposal(ctx, amber.ID, p.ID, true)
	requireError(t, err, core.ErrConflict)
	_, err = db.CreateRecord(ctx, red.ID, core.RecordPatch{Kind: &milestone, Title: &title, Due: &due})
	if err != nil {
		t.Fatal(err)
	}
	score := 4
	_, err = db.CreateRecord(ctx, red.ID, core.RecordPatch{Kind: &risk, Title: &title, Probability: &score, Impact: &score})
	if err != nil {
		t.Fatal(err)
	}
	s, err := db.Summaries(ctx, "2026-12-24")
	if err != nil || len(s) != 3 || s[0].Health != "amber" || s[0].Overdue != 1 || s[1].Health != "grey" || s[2].Health != "red" || s[2].HighRisks != 1 || s[2].Overdue != 1 {
		t.Fatalf("summaries: %#v %v", s, err)
	}
}

func TestSessionsTurnsAndRetention(t *testing.T) {
	db, path := openTest(t)
	ctx := t.Context()
	p := projectTest(t, db, "sessions")
	for _, s := range []core.Session{{ID: "old", Scope: p.ID}, {ID: "active", Scope: p.ID}, {ID: "portfolio"}} {
		if err := db.StartSession(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	active, err := db.ActiveSession(ctx, p.ID)
	if err != nil || active.ID != "active" {
		t.Fatalf("active: %#v %v", active, err)
	}
	turn := core.Turn{ID: "turn", SessionID: active.ID, Scope: p.ID, Question: "question", Status: "grounded", RawAnswer: "raw",
		Answer: "checked", InputTokens: 100, CacheReadTokens: 50, OutputTokens: 20, CostUSD: 0.002,
		Citations: []core.Citation{{Text: "snapshot"}}}
	if err := db.CreateTurn(ctx, turn); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec("CREATE TRIGGER fail_session_update BEFORE UPDATE ON sessions BEGIN SELECT RAISE(ABORT,'forced rollback'); END"); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishTurn(ctx, turn, 170, .002); err == nil {
		t.Fatal("expected failed session update")
	}
	if stored, err := db.Turn(ctx, turn.ID); err != nil || stored.Status != "running" || stored.Answer != "" {
		t.Fatalf("rollback: %#v %v", stored, err)
	}
	if _, err := db.db.Exec("DROP TRIGGER fail_session_update"); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishTurn(ctx, turn, 170, .002); err != nil {
		t.Fatal(err)
	}
	requireError(t, db.FinishTurn(ctx, turn, 170, .002), core.ErrConflict)
	if got, err := db.ActiveSession(ctx, p.ID); err != nil || got.Turns != 1 || got.ContextTokens != 170 || got.CostTotal != .002 {
		t.Fatalf("totals: %#v %v", got, err)
	}
	if got, err := db.Turns(ctx, p.ID, 1); err != nil || len(got) != 1 || got[0].Citations[0].Text != "snapshot" {
		t.Fatalf("turns: %#v %v", got, err)
	}
	if got, err := db.UsageByScope(ctx, ""); err != nil || len(got) != 1 || got[0].InputTokens != 100 || got[0].CostUSD != .002 {
		t.Fatalf("usage: %#v %v", got, err)
	}
	if err := db.LogRetrievals(ctx, []core.Retrieval{
		{SessionID: active.ID, TurnID: turn.ID, ProjectID: p.ID, Ref: "c:7", Text: "first"},
		{SessionID: active.ID, TurnID: turn.ID, ProjectID: p.ID, Ref: "c:7", Text: "second"},
		{SessionID: active.ID, TurnID: turn.ID, ProjectID: p.ID, Ref: "c:8", Text: "old"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec("UPDATE retrievals SET created_at=? WHERE ref='c:8'", stamp(time.Now().AddDate(0, 0, -31))); err != nil {
		t.Fatal(err)
	}
	reopen, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopen.Close()
	if got, err := reopen.Retrieved(ctx, active.ID); err != nil || len(got) != 2 || got["k:today"] == "" || got["c:7"] != "first\nsecond" {
		t.Fatalf("retrievals: %#v %v", got, err)
	}
	if err := reopen.DeleteProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	_, err = reopen.Turn(ctx, turn.ID)
	requireError(t, err, core.ErrNotFound)
	_, err = reopen.ActiveSession(ctx, p.ID)
	requireError(t, err, core.ErrNotFound)
	if got, err := reopen.ActiveSession(ctx, 0); err != nil || got.ID != "portfolio" {
		t.Fatal(got, err)
	}
}

func seedDoc(t testing.TB, db *DB, id int64, title string, bodies []string) {
	t.Helper()
	chunks := make([]core.Chunk, len(bodies))
	for i, s := range bodies {
		chunks[i] = core.Chunk{Locator: fmt.Sprintf("part %d", i+1), Body: s}
	}
	err := db.ReplaceFile(context.Background(), FileState{}, FileState{Document: core.Document{ProjectID: id, Source: "docs", RelPath: title + ".txt", Title: title, Ext: ".txt", Status: "ready"}}, chunks)
	if err != nil {
		t.Fatal(err)
	}
}

func TestSearchNormalizationExcerptScopeAndDiversity(t *testing.T) {
	db, _ := openTest(t)
	ctx := t.Context()
	a := projectTest(t, db, "a")
	b := projectTest(t, db, "b")
	body := strings.Repeat("مقدمة ", 115) + "أَحْمَد يفحص مَشْرُوع ۱۲٣ delay. " + strings.Repeat("خاتمة ", 115)
	seedDoc(t, db, a.ID, "one", []string{body, body, body, body, body})
	seedDoc(t, db, a.ID, "two", []string{"المشروع يشمل أحمد 123 delay"})
	seedDoc(t, db, a.ID, "three", []string{"delay only"})
	seedDoc(t, db, b.ID, "other", []string{"confidential unicorn"})
	for _, query := range []string{"احمد", "المشروع", "١٢٣", "delays", `" * OR NEAR( delays`} {
		hits, err := db.Search(ctx, a.ID, query, 4)
		if err != nil || len(hits) != 4 || !slices.ContainsFunc(hits, func(h core.Hit) bool { return h.DocTitle == "two" }) {
			t.Fatalf("%q: hits %d; %v", query, len(hits), err)
		}
		for _, h := range hits {
			if h.DocTitle != "one" {
				continue
			}
			if n := len([]rune(h.Excerpt)); n != 500 || !strings.Contains(h.Excerpt, "أَحْمَد") {
				t.Fatalf("excerpt length %d: %s", n, h.Excerpt)
			}
		}
	}
	if got, err := db.Search(ctx, a.ID, "unicorn", 20); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if got, err := db.Search(ctx, a.ID, `"*"`, 20); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	hits, err := db.Search(ctx, a.ID, "احمد delays", 8)
	if err != nil || len(hits) != 7 {
		t.Fatalf("%d hits: %v", len(hits), err)
	}
	if around, err := db.Chunks(ctx, a.ID, hits[0].ID, 2); err != nil || len(around) == 0 {
		t.Fatal(around, err)
	}
	_, err = db.Chunks(ctx, b.ID, hits[0].ID, 2)
	requireError(t, err, core.ErrNotFound)
}

func BenchmarkSearch20000(b *testing.B) {
	db, _ := openTest(b)
	p := projectTest(b, db, "bench")
	for i := range 200 {
		bodies := make([]string, 100)
		for j := range bodies {
			bodies[j] = fmt.Sprintf("Project schedule engineering risk budget مَشْرُوع أحمد %d %d %s", i, j,
				strings.Repeat("Weekly progress on construction and delivery milestones. ", 18))
			if j%20 == 0 {
				bodies[j] += " Procurement delays."
			}
		}
		seedDoc(b, db, p.ID, fmt.Sprintf("Document %d", i), bodies)
	}
	docs, err := db.Documents(b.Context(), p.ID)
	if err != nil {
		b.Fatal(err)
	}
	for i, d := range docs {
		if i%5 == 0 {
			if _, err := db.SetDocumentMain(b.Context(), p.ID, d.ID, true); err != nil {
				b.Fatal(err)
			}
		}
	}
	samples := make([]time.Duration, 0, 100000)
	b.ResetTimer()
	for i := range b.N {
		query := "schedule engineering المشروع"
		if i%2 == 0 {
			query = "procurement delays احمد"
		}
		start := time.Now()
		hits, err := db.Search(context.Background(), p.ID, query, 8)
		if err != nil || len(hits) != 8 {
			b.Fatalf("search returned %d hits: %v", len(hits), err)
		}
		if len(samples) < cap(samples) {
			samples = append(samples, time.Since(start))
		}
	}
	b.StopTimer()
	slices.Sort(samples)
	p95 := samples[(95*len(samples)+99)/100-1]
	b.ReportMetric(float64(p95)/float64(time.Millisecond), "p95-ms")
}

func TestProjectTreeOverlap(t *testing.T) {
	for _, tc := range []struct {
		name, root, docs string
		shared           bool
	}{
		{"root inside docs", "shared/inner", "", false},
		{"root above docs", ".", "", false},
		{"docs inside root", "elsewhere", "alpha/sub", false},
		{"docs above root", "elsewhere", ".", false},
		{"docs inside docs", "elsewhere", "shared/inner", false},
		{"same external docs", "elsewhere", "shared", true},
		{"prefix sibling allowed", "alpha-a", "shared-a", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, _ := openTest(t)
			base := t.TempDir()
			a, err := db.CreateProject(t.Context(), core.Project{Slug: "a", Name: "Alpha", RootDir: filepath.Join(base, "alpha"), DocsDir: filepath.Join(base, "shared")})
			if err != nil {
				t.Fatal(err)
			}
			b := core.Project{Slug: "b", Name: "Beta", RootDir: filepath.Join(base, tc.root)}
			if tc.docs != "" {
				b.DocsDir = filepath.Join(base, tc.docs)
			}
			_, err = db.CreateProject(t.Context(), b)
			if tc.name == "prefix sibling allowed" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			requireError(t, err, core.ErrInvalid)
			if tc.shared && !strings.Contains(err.Error(), "documents folder is already used by project \"Alpha\"") {
				t.Fatalf("unclear conflict: %v", err)
			}
			projects, err := db.Projects(t.Context(), true)
			if err != nil || len(projects) != 1 || projects[0].ID != a.ID {
				t.Fatal(projects, err)
			}
		})
	}
	t.Run("symlinked default docs", func(t *testing.T) {
		db, _ := openTest(t)
		base := t.TempDir()
		first, second, docs := filepath.Join(base, "first"), filepath.Join(base, "second"), filepath.Join(base, "shared")
		for _, d := range []string{first, second, docs} {
			if err := os.Mkdir(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(docs, filepath.Join(second, "docs")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if _, err := db.CreateProject(t.Context(), core.Project{Slug: "a", Name: "Alpha", RootDir: first, DocsDir: docs}); err != nil {
			t.Fatal(err)
		}
		_, err := db.CreateProject(t.Context(), core.Project{Slug: "b", Name: "Beta", RootDir: second})
		requireError(t, err, core.ErrInvalid)
	})
	t.Run("concurrent inserts", func(t *testing.T) {
		db, _ := openTest(t)
		base := t.TempDir()
		results := make(chan error, 2)
		start := make(chan struct{})
		for _, slug := range []string{"a", "b"} {
			go func() {
				<-start
				_, err := db.CreateProject(t.Context(), core.Project{Slug: slug, Name: slug, RootDir: filepath.Join(base, slug), DocsDir: filepath.Join(base, "docs")})
				results <- err
			}()
		}
		close(start)
		first, second := <-results, <-results
		if first == nil {
			first, second = second, first
		}
		if !errors.Is(first, core.ErrInvalid) || second != nil {
			t.Fatal(first, second)
		}
	})
}

func TestReplaceTurnSessionIsAtomic(t *testing.T) {
	db, _ := openTest(t)
	ctx := t.Context()
	old := core.Session{ID: "old", Model: "test", PromptVersion: 2, Turns: 8, ContextTokens: 500, CostTotal: 1}
	if err := db.StartSession(ctx, old); err != nil {
		t.Fatal(err)
	}
	turn := core.Turn{ID: "turn", SessionID: old.ID, Question: "question"}
	if err := db.CreateTurn(ctx, turn); err != nil {
		t.Fatal(err)
	}
	next := core.Session{ID: "new", Model: old.Model, PromptVersion: old.PromptVersion}
	bad := turn
	bad.SessionID = "different"
	requireError(t, db.ReplaceTurnSession(ctx, bad, next), core.ErrNotFound)
	if have, _ := db.ActiveSession(ctx, 0); have.ID != old.ID || have.Turns != 8 {
		t.Fatal(have)
	}
	if err := db.ReplaceTurnSession(ctx, turn, next); err != nil {
		t.Fatal(err)
	}
	have, err := db.Turn(ctx, turn.ID)
	if err != nil || have.ID != turn.ID || have.SessionID != next.ID || have.Status != "running" {
		t.Fatal(have, err)
	}
	if active, _ := db.ActiveSession(ctx, 0); active.ID != next.ID || active.Turns != 0 || active.ContextTokens != 0 || active.CostTotal != 0 {
		t.Fatal(active)
	}
}

func TestClosedAtAndUncappedReportSections(t *testing.T) {
	db, _ := openTest(t)
	ctx := t.Context()
	p := projectTest(t, db, "report")
	task, todo, done, title := "task", "todo", "done", "Finished"
	rec, err := db.CreateRecord(ctx, p.ID, core.RecordPatch{Kind: &task, Title: &title})
	if err != nil || rec.ClosedAt != "" {
		t.Fatal(rec, err)
	}
	rec, err = db.UpdateRecord(ctx, p.ID, rec.ID, core.RecordPatch{Status: &done})
	if err != nil || rec.ClosedAt == "" {
		t.Fatal(rec, err)
	}
	if _, err := db.db.ExecContext(ctx, "UPDATE records SET closed_at='2026-01-01T12:00:00Z' WHERE id=?", rec.ID); err != nil {
		t.Fatal(err)
	}
	owner := "Updated owner"
	rec, err = db.UpdateRecord(ctx, p.ID, rec.ID, core.RecordPatch{Owner: &owner})
	if err != nil || rec.ClosedAt != "2026-01-01T12:00:00Z" {
		t.Fatal(rec, err)
	}
	rec, err = db.UpdateRecord(ctx, p.ID, rec.ID, core.RecordPatch{Status: &todo})
	if err != nil || rec.ClosedAt != "" {
		t.Fatal(rec, err)
	}
	doneOn := "2026-12-25"
	rec, err = db.UpdateRecord(ctx, p.ID, rec.ID, core.RecordPatch{Status: &done, DoneOn: &doneOn})
	if err != nil || rec.ClosedAt == "" || strings.HasPrefix(rec.ClosedAt, "2026-01-01") {
		t.Fatal(rec, err)
	}
	localMidnight := time.Date(2026, 12, 25, 0, 0, 1, 0, time.Local)
	if _, err := db.db.ExecContext(ctx, `UPDATE records SET closed_at=? WHERE id=?`, stamp(localMidnight), rec.ID); err != nil {
		t.Fatal(err)
	}
	_, err = db.db.ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<501)
		INSERT INTO records(project_id,kind,title,status,created_at,updated_at) SELECT ?, 'task','Open','todo','','' FROM n`, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.db.ExecContext(ctx, `INSERT INTO records(project_id,kind,title,status,created_at,updated_at,closed_at)
		VALUES (?, 'task','Old completion', 'done', '', '2026-12-25T00:00:00Z', '2025-12-25T00:00:00Z')`, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	report, err := db.ReportSections(ctx, p.ID, "2026-12-25", "2026-12-19")
	if err != nil || report.OpenTasks != 501 || len(report.Completed) != 1 || report.Completed[0].ID != rec.ID || len(report.CompletedUnknown) != 1 || report.CompletedUnknown[0].Title != "Old completion" {
		t.Fatalf("report: %+v %v", report, err)
	}
}

func TestExcerptDistinctRareTermsAndBodyFallback(t *testing.T) {
	db, _ := openTest(t)
	p := projectTest(t, db, "excerpt")
	sep := strings.Repeat("background ", 60)
	start := "Owner decided. " + strings.Repeat("what is the في على ", 35)
	body := start + " penalty " + sep + " delivery delivery " + sep + " penalty " + sep + " waivers expire on Friday."
	doc := core.Document{ProjectID: p.ID, Source: "docs", RelPath: "contract.txt", Title: "Contract overview", Status: "ready"}
	err := db.ReplaceFile(t.Context(), FileState{}, FileState{Document: doc}, []core.Chunk{
		{Body: body, Heading: "Budget"},
		{Body: start + sep + " Delivery and late penalty apply." + sep + " delivery " + sep + " penalty"},
		{Body: start + " the penalty " + sep + " Late delivery carries a penalty." + sep + " penalty " + sep + " penalty"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"what is the penalty for late delivery في على", "waiver penalty delivery", "contract", "budget"} {
		hits, err := db.Search(t.Context(), p.ID, query, 10)
		if err != nil || len(hits) == 0 {
			t.Fatal(query, hits, err)
		}
		for _, h := range hits {
			var want []string
			switch query {
			case "contract", "budget":
				want = []string{"Owner decided."}
			case "what is the penalty for late delivery في على":
				if h.Ord == 0 {
					continue
				}
				want = []string{"delivery", "penalty", "late"}
			default:
				if h.Ord != 0 {
					continue
				}
				want = []string{"waivers"}
			}
			if !strings.Contains(h.Body, h.Excerpt) || len([]rune(h.Excerpt)) > 500 {
				t.Fatalf("%q invalid excerpt %q", query, h.Excerpt)
			}
			for _, word := range want {
				if !strings.Contains(strings.ToLower(h.Excerpt), strings.ToLower(word)) {
					t.Fatalf("%q ord %d missing %q in %q", query, h.Ord, word, h.Excerpt)
				}
			}
			if (query == "contract" || query == "budget") && !strings.HasPrefix(h.Excerpt, start[:len("Owner decided.")]) {
				t.Fatalf("heading or title match did not use body start: %q", h.Excerpt)
			}
		}
	}
}

func TestExcerptArabicOriginalOffsets(t *testing.T) {
	db, _ := openTest(t)
	p := projectTest(t, db, "arabic")
	const phrase = "تَـسْلِـيمُ المَـشْـرُوعِ"
	body := strings.Repeat("مقدمة تجريبية ", 60) + phrase + strings.Repeat(" متابعة ", 85)
	seedDoc(t, db, p.ID, "جدول", []string{body})
	hits, err := db.Search(t.Context(), p.ID, "متى تسليم المشروع", 1)
	if err != nil || len(hits) != 1 || !strings.Contains(hits[0].Excerpt, phrase) ||
		!strings.Contains(body, hits[0].Excerpt) || len([]rune(hits[0].Excerpt)) != 500 {
		t.Fatalf("Arabic excerpt: %#v %v", hits, err)
	}
}
