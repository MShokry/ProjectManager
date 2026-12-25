package rc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"projectmanager/internal/core"
	"projectmanager/internal/mcpserver"
	"projectmanager/internal/server/fakestore"
)

func options(t *testing.T, goos string) Options {
	root := filepath.Join(t.TempDir(), "it's here")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	return Options{Project: core.Project{ID: 3, Name: `Tower "A" $(rm) & برج`, RootDir: root},
		Home: t.TempDir(), PMPath: "/opt/pm", Claude: "/opt/claude", GOOS: goos}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSetupFiles(t *testing.T) {
	o := options(t, "darwin")
	p, err := Setup(o)
	if err != nil {
		t.Fatal(err)
	}
	md := readFile(t, filepath.Join(o.Project.RootDir, "CLAUDE.md"))
	if !strings.HasPrefix(md, Marker) || !strings.Contains(md, "reply exactly: NOT_FOUND") {
		t.Error(md)
	}
	mcp := readFile(t, filepath.Join(o.Project.RootDir, ".mcp.json"))
	for _, s := range []string{`"/opt/pm"`, `"--surface"`, `"rc"`, `"3"`, o.Home} {
		if !strings.Contains(mcp, s) {
			t.Errorf(".mcp.json lacks %s: %s", s, mcp)
		}
	}
	var st struct {
		Enabled     []string                                      `json:"enabledMcpjsonServers"`
		Connectors  bool                                          `json:"disableClaudeAiConnectors"`
		Memory      *bool                                         `json:"autoMemoryEnabled"`
		Permissions struct{ Allow, Ask, Deny []string }           `json:"permissions"`
		Hooks       map[string][]struct{ Hooks []map[string]any } `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(readFile(t, p.Settings)), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Connectors || st.Memory == nil || *st.Memory || !slices.Equal(st.Enabled, []string{"pm"}) {
		t.Errorf("settings: %+v", st)
	}
	if slices.Contains(st.Permissions.Allow, "mcp__pm__apply_proposal") || !slices.Equal(st.Permissions.Ask, []string{"mcp__pm__apply_proposal"}) || !slices.Contains(st.Permissions.Deny, "Bash") || !slices.Contains(st.Permissions.Deny, "Grep") {
		t.Errorf("permissions: %+v", st.Permissions)
	}
	if h := st.Hooks["Stop"][0].Hooks[0]; h["command"] != "/opt/pm" || fmt.Sprint(h["args"]) != "[hook stop --home "+o.Home+" --project 3]" {
		t.Errorf("hook: %+v", h)
	}
	if h := st.Hooks["PreToolUse"][0].Hooks[0]; fmt.Sprint(h["args"]) != "[hook tool --home "+o.Home+" --project 3]" {
		t.Errorf("tool hook: %+v", h)
	}
	script := readFile(t, p.Script)
	if !strings.Contains(script, `--name 'Tower A rm برج' --spawn same-dir`) || !strings.Contains(script, `it'\''s here`) {
		t.Error(script)
	}
	for _, s := range []string{script, p.Command} {
		if strings.Contains(s, "bypass") || strings.Contains(s, "dangerously") {
			t.Error("bypass flag: " + s)
		}
	}
	if st, err := os.Stat(p.Script); err != nil || runtime.GOOS != "windows" && st.Mode().Perm()&0o100 == 0 {
		t.Error("script is not executable")
	}
	// Writing again over our own files is fine.
	if _, err := Setup(o); err != nil {
		t.Fatal(err)
	}

	w := options(t, "windows")
	p, err = Setup(w)
	if err != nil {
		t.Fatal(err)
	}
	script = readFile(t, p.Script)
	if !strings.HasSuffix(p.Script, ".cmd") || !strings.Contains(script, `"/opt/claude" remote-control --name "Tower A rm برج"`) || !strings.Contains(script, "set \"PM_HOME=") {
		t.Error(script)
	}
}

func TestForeignFiles(t *testing.T) {
	for name, content := range map[string]string{
		"CLAUDE.md": "# My own rules\n",
		".mcp.json": `{"mcpServers":{"other":{"command":"x"}}}`,
	} {
		o := options(t, "darwin")
		path := filepath.Join(o.Project.RootDir, name)
		os.WriteFile(path, []byte(content), 0o600)
		_, err := Setup(o)
		if !errors.Is(err, core.ErrConflict) || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
		if readFile(t, path) != content {
			t.Errorf("%s was overwritten", name)
		}
		if left, _ := os.ReadDir(o.Project.RootDir); len(left) != 1 {
			t.Errorf("%s: other files were written: %v", name, left)
		}
	}
}

func TestLaunchQuoting(t *testing.T) {
	o := options(t, "windows")
	o.Home = filepath.Join(o.Home, "x&y%PATH%! ^'$HOME")
	p, err := Setup(o)
	if err != nil {
		t.Fatal(err)
	}
	script := readFile(t, p.Script)
	if !strings.Contains(script, "setlocal DisableDelayedExpansion") || !strings.Contains(script, "x&y%%PATH%%! ^'$HOME") ||
		!strings.Contains(p.Command, "x&y%PATH%! ^''$HOME") || !strings.Contains(p.Command, "Set-Location -LiteralPath") ||
		p.executable != o.Claude || !slices.Equal(p.args, []string{"remote-control", "--name", CleanName(o.Project.Name), "--spawn", "same-dir", "--settings", p.Settings}) {
		t.Fatalf("plan: %+v\n%s", p, script)
	}
	o.Project.RootDir = `\\host\share\project`
	if _, err := Setup(o); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "UNC") {
		t.Fatalf("UNC root: %v", err)
	}
	if CleanName(`"; & |`) != "project" || CleanName("-x") != "project x" {
		t.Error("unsafe name")
	}
}

func TestStopHook(t *testing.T) {
	ctx := context.Background()
	s := fakestore.New()
	p, _ := s.CreateProject(ctx, core.Project{Slug: "a", Name: "A", RootDir: "/a"})
	id := s.AddChunk(p.ID, "Plan", "p. 1", "Budget 5")
	ref := fmt.Sprintf("c:%d", id)
	s.LogRetrievals(ctx, []core.Retrieval{{SessionID: mcpserver.SessionForRC(p.ID), ProjectID: p.ID, Ref: ref, Text: "Budget 5"}})
	home := t.TempDir()
	hook := func(input string) string {
		var out bytes.Buffer
		StopHook(ctx, s, home, p.ID, strings.NewReader(input), &out)
		return out.String()
	}
	msg := func(session, turn, text string, active bool) string {
		b, _ := json.Marshal(map[string]any{"session_id": session, "turn_id": turn, "last_assistant_message": text, "stop_hook_active": active})
		return string(b)
	}
	if got := hook(msg("s1", "t1", "Budget is 5 ["+ref+"]", false)); got != "" {
		t.Error("cited answer blocked: " + got)
	}
	if got := hook(msg("s1", "t1", "All good.", false)); !strings.Contains(got, `"decision":"block"`) {
		t.Error("uncited answer passed: " + got)
	}
	if got := hook(msg("s1", "t1", "All good.", false)); got != "" {
		t.Error("blocked the same message twice")
	}
	if got := hook(msg("s1", "t1", "Still all good.", false)); got != "" {
		t.Error("blocked the same conversation again at once")
	}
	if got := hook(msg("s2", "t1", "All good.", true)); got != "" {
		t.Error("blocked although the hook is already active")
	}
	if got := hook(msg("s1", "t2", "Budget is 5 ["+ref+"]. An uncited claim.", false)); !strings.Contains(got, `"decision":"block"`) {
		t.Errorf("new partial turn was not blocked: %q", got)
	}
	if got := hook("garbage"); got != "" {
		t.Error("bad input blocked")
	}
}

func TestMacLauncherAndFallbackPreserveShellMetacharacters(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX launch script")
	}
	o := options(t, "darwin")
	o.Project.RootDir = filepath.Join(o.Project.RootDir, "root with & $(false)")
	o.Home = filepath.Join(o.Home, "home $CLAUDE_TEST & '")
	if err := os.MkdirAll(o.Project.RootDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// A script stands in for Claude and prints exactly the arguments it received.
	o.Claude = filepath.Join(t.TempDir(), "fake $(false)'")
	if err := os.WriteFile(o.Claude, []byte("#!/bin/sh\nprintf '%s\\n' \"$PM_HOME\" \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := Setup(o)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{o.Home, "remote-control", "--name", CleanName(o.Project.Name), "--spawn", "same-dir", "--settings", p.Settings, ""}, "\n")
	for _, args := range [][]string{{p.Script}, {"-c", p.Command}} {
		got, err := exec.Command("/bin/sh", args...).CombinedOutput()
		if err != nil || string(got) != want {
			t.Fatalf("%q: %v\n%s", args, err, got)
		}
	}
}

func TestStopHookUsesTranscriptUserTurn(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "transcript.jsonl")
	write := func(line string) {
		t.Helper()
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintln(f, line); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	s := fakestore.New()
	p, _ := s.CreateProject(t.Context(), core.Project{Slug: "a", RootDir: "/a", Name: "A"})
	hook := func() bool {
		t.Helper()
		in := fmt.Sprintf(`{"transcript_path":%q,"session_id":"s","last_assistant_message":"An unsupported sentence."}`, path)
		var out bytes.Buffer
		if err := StopHook(t.Context(), s, root, p.ID, strings.NewReader(in), &out); err != nil {
			t.Fatal(err)
		}
		return strings.Contains(out.String(), `"decision":"block"`)
	}
	write(`{"type":"user","uuid":"user-1","message":{"content":"first"}}`)
	if !hook() {
		t.Fatal("first turn was not blocked")
	}
	write(`{"type":"user","uuid":"tool-1","message":{"content":[{"type":"tool_result","content":"result"}]}}`)
	if hook() {
		t.Fatal("tool result reset the guard")
	}
	write(`{"type":"user","uuid":"user-2","message":{"content":[{"type":"text","text":"next turn"}]}}`)
	if !hook() {
		t.Fatal("next user turn inherited the guard")
	}
}
