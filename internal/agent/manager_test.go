package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"projectmanager/internal/agent/fakeclaude"
	"projectmanager/internal/core"
	"projectmanager/internal/server/fakestore"
)

func TestMain(m *testing.M) {
	fakeSetup()
	fakeclaude.Main()
	os.Exit(m.Run())
}

// seen stands in for what the tool server would have logged.
type seen struct {
	*fakestore.Store
	refs map[string]string
}

func (s seen) Retrieved(context.Context, string) (map[string]string, error) { return s.refs, nil }

type env struct {
	m     *Manager
	s     *fakestore.Store
	pid   int64
	other int64
	log   string
	home  string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	s := fakestore.New()
	a, _ := s.CreateProject(ctx, core.Project{Slug: "a", Name: "A", RootDir: "/a"})
	b, _ := s.CreateProject(ctx, core.Project{Slug: "b", Name: "B", RootDir: "/b"})
	id := s.AddChunk(a.ID, "Plan", "p. 1", "The budget is 500.")
	ref := fmt.Sprintf("c:%d", id)
	path, log := fakeclaude.Setup(t)
	t.Setenv("FAKE_REF", ref)
	s.SetSetting(ctx, "claude_path", path)
	home := t.TempDir()
	m := NewManager(Config{Store: seen{s, map[string]string{ref: "The budget is 500."}}, Home: home,
		PMPath: "/usr/local/bin/pm", KillDelay: 300 * time.Millisecond, Timeout: 20 * time.Second})
	t.Cleanup(m.Close)
	return &env{m: m, s: s, pid: a.ID, other: b.ID, log: log, home: home}
}

func wait(t *testing.T, m *Manager, s core.Store, id string) (core.Turn, []Activity) {
	t.Helper()
	var acts []Activity
	if r, ok := m.Run(id); ok {
		deadline := time.After(20 * time.Second)
		for {
			more, done, ch := r.Next(len(acts))
			acts = append(acts, more...)
			if done != nil {
				return *done, acts
			}
			select {
			case <-ch:
			case <-deadline:
				t.Fatal("turn did not finish")
			}
		}
	}
	turn, err := s.Turn(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return turn, acts
}

func (e *env) ask(t *testing.T, scope int64, q string) (core.Turn, []Activity) {
	t.Helper()
	id, err := e.m.Start(context.Background(), scope, q)
	if err != nil {
		t.Fatal(err)
	}
	return wait(t, e.m, e.s, id)
}

func near(a, b float64) bool { return a-b < 1e-9 && b-a < 1e-9 }

func TestSuccessCostAndArguments(t *testing.T) {
	e := newEnv(t)
	t.Setenv("FAKE_VERSION", "2.1.277")
	turn, _ := e.ask(t, e.pid, "What is the budget?")
	if turn.Status != "grounded" || turn.Answer != "The budget is 500 [1]." || len(turn.Citations) != 1 {
		t.Fatalf("turn: %+v", turn)
	}
	if turn.InputTokens != 150 || turn.CacheReadTokens != 1000 || turn.OutputTokens != 20 || !near(turn.CostUSD, 0.01) {
		t.Errorf("usage: %+v", turn)
	}
	second, _ := e.ask(t, e.pid, "Again?")
	if !near(second.CostUSD, 0.01) {
		t.Errorf("second turn cost %v, want the difference 0.01", second.CostUSD)
	}
	sess, _ := e.s.ActiveSession(context.Background(), e.pid)
	if sess.Turns != 2 || !near(sess.CostTotal, 0.02) || sess.ContextTokens != 1150 {
		t.Errorf("session: %+v", sess)
	}

	calls := fakeclaude.Calls(e.log)
	if len(calls) != 2 {
		t.Fatalf("calls: %d", len(calls))
	}
	c := calls[0]
	if c.Stdin != "What is the budget?" || slices.ContainsFunc(c.Args, func(a string) bool { return strings.Contains(a, "What is") }) {
		t.Errorf("the question must only be on stdin: %q %q", c.Stdin, c.Args)
	}
	want := []string{"-p", "--output-format", "stream-json", "--verbose", "--model", "sonnet", "--effort", "low",
		"--tools", "", "--disable-slash-commands", "--strict-mcp-config", "--mcp-config", c.Flag("--mcp-config"),
		"--allowedTools", "mcp__pm__kb_search,mcp__pm__kb_read,mcp__pm__list_documents,mcp__pm__list_records,mcp__pm__get_record,mcp__pm__propose_change,mcp__pm__kb_list,mcp__pm__calc",
		"--permission-mode", "dontAsk", "--permission-prompts", "none", "--setting-sources", "",
		"--settings", `{"autoMemoryEnabled":false,"enableArtifact":false,"disableClaudeAiConnectors":true}`,
		"--system-prompt-file", c.Flag("--system-prompt-file"), "--max-turns", "20", "--max-budget-usd", "0.50",
		"--session-id", sess.ID}
	if !slices.Equal(c.Args, want) {
		t.Errorf("arguments:\n got %q\nwant %q", c.Args, want)
	}
	if calls[1].Flag("--resume") != sess.ID || calls[1].Flag("--session-id") != "" {
		t.Errorf("second turn must resume: %q", calls[1].Args)
	}
	for _, s := range []string{`"command":"/usr/local/bin/pm"`, `"--project"`, `"PM_SESSION_ID":"` + sess.ID, `"PM_TURN_ID":"` + turn.ID, `"alwaysLoad":true`} {
		if !strings.Contains(c.MCP, s) {
			t.Errorf("mcp config lacks %s: %s", s, c.MCP)
		}
	}
	if c.Prompt != SystemPrompt(false, "") {
		t.Error("wrong system prompt")
	}
	dir, _ := filepath.EvalSymlinks(filepath.Join(e.home, "agent", strconv.FormatInt(e.pid, 10)))
	c.Dir, _ = filepath.EvalSymlinks(c.Dir)
	if c.Dir != dir {
		t.Errorf("working folder %s, want %s", c.Dir, dir)
	}
	if left, _ := os.ReadDir(filepath.Join(e.home, "run")); len(left) != 0 {
		t.Errorf("run files left: %v", left)
	}
}

func TestActivityAndNoise(t *testing.T) {
	e := newEnv(t)
	id, err := e.m.Start(context.Background(), e.pid, "noise")
	if err != nil {
		t.Fatal(err)
	}
	r, ok := e.m.Run(id)
	if !ok {
		t.Fatal("no run")
	}
	turn, _ := wait(t, e.m, e.s, id)
	if turn.Status != "grounded" {
		t.Fatalf("%+v", turn)
	}
	acts, _, _ := r.Next(0)
	if len(acts) != 1 || acts[0] != (Activity{"kb_search", "budget"}) {
		t.Errorf("activities: %+v", acts)
	}
}

func TestFailures(t *testing.T) {
	for q, want := range map[string]string{
		"fail":           "cli|Claude could not complete the request.",
		"too many steps": "max_turns|The question needed too many steps. Ask it in parts.",
		"crash":          "cli|Claude could not complete the request.",
		"limit":          "usage_limit|Your Claude usage limit is reached. It resets at (2026-12-24T18:00:00Z).",
		"nomcp":          "tools|The PM tool server did not connect. Run `pm doctor`.",
	} {
		t.Run(q, func(t *testing.T) {
			e := newEnv(t)
			turn, _ := e.ask(t, e.pid, q)
			if turn.Status != "error" || turn.Error != want || turn.Answer != "" {
				t.Errorf("status %s error %q", turn.Status, turn.Error)
			}
			if e.m.Busy(e.pid) {
				t.Error("still busy")
			}
		})
	}
}

func alive(pid int) bool {
	p, err := os.FindProcess(pid)
	return err == nil && signal0(p)
}

func TestCancelAndTimeoutKillChildren(t *testing.T) {
	for _, mode := range []string{"cancel", "timeout", "close"} {
		t.Run(mode, func(t *testing.T) {
			e := newEnv(t)
			if mode == "timeout" {
				e.m.cfg.Timeout = time.Second
			}
			pidFile := filepath.Join(t.TempDir(), "pid")
			t.Setenv("FAKE_PIDFILE", pidFile)
			id, err := e.m.Start(context.Background(), e.pid, "hang")
			if err != nil {
				t.Fatal(err)
			}
			r, _ := e.m.Run(id)
			var pid int
			for range 500 {
				if b, err := os.ReadFile(pidFile); err == nil && len(b) > 0 {
					pid, _ = strconv.Atoi(string(b))
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if pid == 0 {
				t.Fatal("the fake did not start a child")
			}
			start := time.Now()
			switch mode {
			case "cancel":
				if !e.m.Cancel(id) {
					t.Fatal("nothing to cancel")
				}
			case "close":
				e.m.Close()
			}
			var turn *core.Turn
			for turn == nil {
				_, done, ch := r.Next(0)
				if turn = done; turn == nil {
					<-ch
				}
			}
			want := map[string]string{"cancel": "cancelled", "close": "cancelled", "timeout": "error"}[mode]
			if turn.Status != want || (mode == "timeout" && !strings.HasPrefix(turn.Error, "timeout|")) {
				t.Errorf("status %s %q", turn.Status, turn.Error)
			}
			if d := time.Since(start); d > 6*time.Second {
				t.Errorf("took %s", d)
			}
			for range 200 {
				if !alive(pid) {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Error("child process survived")
		})
	}
}

func TestBusy(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id1, err := e.m.Start(ctx, e.pid, "hang")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Start(ctx, e.pid, "second"); !errors.Is(err, ErrBusy) {
		t.Errorf("same scope: %v", err)
	}
	id2, err := e.m.Start(ctx, e.other, "hang")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Start(ctx, 0, "third"); !errors.Is(err, ErrBusy) {
		t.Errorf("third turn: %v", err)
	}
	if err := e.m.Reset(ctx, e.pid); !errors.Is(err, ErrBusy) {
		t.Errorf("reset while busy: %v", err)
	}
	e.m.Cancel(id1)
	e.m.Cancel(id2)
}

func TestSessions(t *testing.T) {
	ctx := context.Background()
	sessionOf := func(e *env) core.Session {
		s, err := e.s.ActiveSession(ctx, e.pid)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	t.Run("rotation", func(t *testing.T) {
		e := newEnv(t)
		e.ask(t, e.pid, "first question")
		first := sessionOf(e).ID

		t.Setenv("FAKE_CONTEXT", "70000")
		e.ask(t, e.pid, "big")
		if sessionOf(e).ID != first {
			t.Fatal("rotated too early")
		}
		t.Setenv("FAKE_CONTEXT", "10")
		turn, _ := e.ask(t, e.pid, "after big")
		if sessionOf(e).ID == first {
			t.Fatal("no new session after a large context")
		}
		if !near(turn.CostUSD, 0.01) {
			t.Errorf("cost in a new session: %v", turn.CostUSD)
		}
		calls := fakeclaude.Calls(e.log)
		in := calls[len(calls)-1].Stdin
		if !strings.Contains(in, "Q: first question") || !strings.Contains(in, "not a source") || !strings.HasSuffix(in, "after big") || strings.Contains(in, "[1]") {
			t.Errorf("history: %q", in)
		}

		second := sessionOf(e).ID
		e.s.SetSetting(ctx, "model", "opus")
		e.ask(t, e.pid, "other model")
		if s := sessionOf(e); s.ID == second || s.Model != "opus" {
			t.Errorf("model change: %+v", s)
		}
		third := sessionOf(e).ID
		if err := e.m.Reset(ctx, e.pid); err != nil {
			t.Fatal(err)
		}
		if s := sessionOf(e); s.ID == third || s.Turns != 0 {
			t.Errorf("reset: %+v", s)
		}
		e.ask(t, e.pid, "fresh after reset")
		calls = fakeclaude.Calls(e.log)
		if got := calls[len(calls)-1].Stdin; got != "fresh after reset" {
			t.Fatalf("explicit reset carried old questions: %q", got)
		}

		t.Setenv("FAKE_CONTEXT", "70000")
		e.ask(t, e.pid, "first large result after reset")
		e.ask(t, e.pid, "first auto rotation after reset")
		e.ask(t, e.pid, "second auto rotation after reset")
		calls = fakeclaude.Calls(e.log)
		in = calls[len(calls)-1].Stdin
		if !strings.Contains(in, "Q: fresh after reset") || !strings.Contains(in, "Q: first auto rotation after reset") ||
			strings.Contains(in, "Q: first question") {
			t.Fatalf("automatic rotation crossed an explicit reset: %q", in)
		}

	})
	t.Run("twenty turns", func(t *testing.T) {
		e := newEnv(t)
		e.s.StartSession(ctx, core.Session{ID: "old", Scope: e.pid, Model: "sonnet", PromptVersion: PromptVersion, Turns: 20})
		e.ask(t, e.pid, "next")
		if sessionOf(e).ID == "old" {
			t.Error("not rotated")
		}
	})
	t.Run("resume fails", func(t *testing.T) {
		e := newEnv(t)
		e.ask(t, e.pid, "one")
		old := sessionOf(e).ID
		turn, _ := e.ask(t, e.pid, "lost")
		s := sessionOf(e)
		if turn.Status != "grounded" || s.ID == old || turn.SessionID != s.ID || s.Turns != 1 || !near(turn.CostUSD, 0.01) {
			t.Errorf("turn %+v session %+v", turn, s)
		}
		calls := fakeclaude.Calls(e.log)
		if len(calls) != 3 || !strings.Contains(calls[2].Stdin, "Q: one") || calls[2].Flag("--session-id") != s.ID {
			t.Errorf("retry once with history: %d calls", len(calls))
		}
	})
}

func TestLostConversationCannotUseOldRetrievals(t *testing.T) {
	e := newEnv(t)
	e.m.cfg.Store = e.s
	ctx := t.Context()
	old := core.Session{ID: "former", Scope: e.pid, Model: DefaultModel, PromptVersion: PromptVersion, Turns: 2, ContextTokens: 100, CostTotal: 0.12}
	if err := e.s.StartSession(ctx, old); err != nil {
		t.Fatal(err)
	}
	sources := []core.Retrieval{{SessionID: old.ID, ProjectID: e.pid, Ref: os.Getenv("FAKE_REF"), Text: "The budget is 500."}}
	if err := e.s.LogRetrievals(ctx, sources); err != nil {
		t.Fatal(err)
	}
	turn, _ := e.ask(t, e.pid, "lost")
	active, _ := e.s.ActiveSession(ctx, e.pid)
	if turn.Status != "refused" || turn.SessionID == old.ID || active.ID != turn.SessionID || active.Turns != 1 {
		t.Fatalf("turn %+v, session %+v", turn, active)
	}
}

func TestRetrySharesDeadlineAndSurfacesRateLimit(t *testing.T) {
	t.Run("rate limit", func(t *testing.T) {
		e := newEnv(t)
		t.Setenv("FAKE_RETRY_LIMIT", "1")
		turn, _ := e.ask(t, e.pid, "refuse")
		if turn.Status != "error" || !strings.HasPrefix(turn.Error, "usage_limit|") {
			t.Fatal(turn)
		}
	})
	t.Run("shared deadline", func(t *testing.T) {
		e := newEnv(t)
		e.m.cfg.Timeout = 1300 * time.Millisecond
		t.Setenv("FAKE_RETRY_DELAY", "850ms")
		turn, _ := e.ask(t, e.pid, "timed-refusal")
		if turn.Status != "error" || !strings.HasPrefix(turn.Error, "timeout|") || len(fakeclaude.Calls(e.log)) != 2 {
			t.Fatal(turn)
		}
	})
}

func TestNormalExitKillsChildWithoutInheritedPipes(t *testing.T) {
	e := newEnv(t)
	path := filepath.Join(t.TempDir(), "child.pid")
	t.Setenv("FAKE_PIDFILE", path)
	turn, _ := e.ask(t, e.pid, "exit-with-child")
	b, err := os.ReadFile(path)
	if err != nil || turn.Status != "grounded" {
		t.Fatal(turn, err)
	}
	pid, err := strconv.Atoi(string(b))
	if err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if !alive(pid) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("child %d survived successful CLI exit", pid)
}

func TestRefusalRetry(t *testing.T) {
	e := newEnv(t)
	turn, _ := e.ask(t, e.pid, "refuse")
	calls := fakeclaude.Calls(e.log)
	if len(calls) != 2 || calls[1].Stdin != retryPrompt || calls[1].Flag("--resume") == "" {
		t.Fatalf("calls: %+v", calls)
	}
	// Both runs count: totals are cumulative, so the turn costs the last total.
	if turn.Status != "grounded" || !near(turn.CostUSD, 0.02) || turn.OutputTokens != 40 {
		t.Errorf("turn: %+v", turn)
	}
	t.Setenv("FAKE_STUBBORN", "1")
	turn, _ = e.ask(t, e.pid, "stubborn")
	if turn.Status != "refused" || turn.Answer != "" || len(fakeclaude.Calls(e.log)) != 4 {
		t.Errorf("stubborn: %+v", turn)
	}
}

func TestPortfolio(t *testing.T) {
	e := newEnv(t)
	turn, _ := e.ask(t, 0, "how are things")
	c := fakeclaude.Calls(e.log)[0]
	if turn.Status != "grounded" || !strings.Contains(c.MCP, "--portfolio") || strings.Contains(c.Flag("--allowedTools"), "propose") || c.Prompt != SystemPrompt(true, "") {
		t.Errorf("%+v %q", turn, c.Args)
	}
}

func TestUnavailable(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	t.Setenv("FAKE_VERSION", "2.1.276")
	if _, err := e.m.Start(ctx, e.pid, "x"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("old version: %v", err)
	}
	h := Probe(ctx, os.Args[0])
	if h.Usable() || !strings.Contains(h.Problem, "too old") {
		t.Errorf("health: %+v", h)
	}
	e.s.SetSetting(ctx, "claude_path", "/nowhere/claude")
	if _, err := e.m.Start(ctx, e.pid, "x"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("missing: %v", err)
	}
	if e.m.Busy(e.pid) {
		t.Error("left busy")
	}
}

func TestVersionAtLeast(t *testing.T) {
	for v, want := range map[string]bool{"2.1.277": true, "2.1.276": false, "2.2.0": true, "3.0.0": true, "1.9.999": false, "": false} {
		if VersionAtLeast(v, MinVersion) != want {
			t.Errorf("%q", v)
		}
	}
}
