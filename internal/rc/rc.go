// Package rc prepares a project folder for Claude Code Remote Control and opens
// a terminal there. The user answers the trust and enable questions.
package rc

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"projectmanager/internal/agent"
	"projectmanager/internal/core"
	"projectmanager/internal/mcpserver"
)

// Marker is the first line of a CLAUDE.md that we may overwrite.
const Marker = "<!-- managed by ProjectManager -->"

// Options describes one setup.
type Options struct {
	Project      core.Project
	Home         string // data folder
	PMPath       string // this executable
	Claude       string // the claude executable
	Instructions string // the project's own
	GOOS         string // "" = this system
}

// Plan is what was written and what to run.
type Plan struct {
	Folder     string
	Command    string // shown to the user
	Script     string // the file the terminal runs
	Settings   string
	executable string
	args       []string
	home       string
}

// Setup writes CLAUDE.md, .mcp.json, the settings file and the launch script.
// It refuses to overwrite files that are not ours.
func Setup(o Options) (Plan, error) {
	goos := o.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	root := o.Project.RootDir
	if goos == "windows" {
		if strings.HasPrefix(strings.ReplaceAll(root, `\`, "/"), "//") {
			return Plan{}, fmt.Errorf("%w: Remote Control requires a local Windows project folder; UNC paths are unsupported", core.ErrInvalid)
		}
		for _, value := range []string{root, o.Home, o.Claude} {
			if strings.ContainsAny(value, "\r\n\"") {
				return Plan{}, fmt.Errorf("%w: unsupported character in Windows launch path", core.ErrInvalid)
			}
		}
	}
	claudeMD := filepath.Join(root, "CLAUDE.md")
	mcpFile := filepath.Join(root, ".mcp.json")

	// Check both before writing either.
	if b, err := read(claudeMD); err != nil {
		return Plan{}, err
	} else if b != nil && !strings.HasPrefix(string(b), Marker) {
		return Plan{}, conflict(claudeMD, "it was not written by this app")
	}
	if b, err := read(mcpFile); err != nil {
		return Plan{}, err
	} else if b != nil && !ours(b) {
		return Plan{}, conflict(mcpFile, "it configures other servers")
	}

	dir := filepath.Join(o.Home, "rc")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Plan{}, err
	}
	id := strconv.FormatInt(o.Project.ID, 10)
	env := map[string]string{"PM_HOME": o.Home}
	mcp, err := jsonFile(map[string]any{"mcpServers": map[string]any{"pm": map[string]any{
		"command": o.PMPath, "args": []string{"mcp", "--project", id, "--surface", "rc"}, "env": env, "alwaysLoad": true}}})
	if err != nil {
		return Plan{}, err
	}
	settings, err := jsonFile(settings(o.PMPath, o.Home, id))
	if err != nil {
		return Plan{}, err
	}
	p := Plan{Folder: root, Settings: filepath.Join(dir, id+".settings.json"), executable: o.Claude, home: o.Home}
	name := CleanName(o.Project.Name)
	p.args = []string{"remote-control", "--name", name, "--spawn", "same-dir", "--settings", p.Settings}
	p.Command = "cd " + sq(root) + " && PM_HOME=" + sq(o.Home) + " " + sq(o.Claude) +
		" remote-control --name " + sq(name) + " --spawn same-dir --settings " + sq(p.Settings)
	ext, script := ".command", shellScript(o, name, p.Settings)
	if goos == "windows" {
		ext, script = ".cmd", cmdScript(o, name, p.Settings)
		p.Command = "Set-Location -LiteralPath " + psq(root) + " -ErrorAction Stop; $env:PM_HOME = " + psq(o.Home) +
			"; & " + psq(o.Claude) + " remote-control --name " + psq(name) + " --spawn same-dir --settings " + psq(p.Settings)
	}
	p.Script = filepath.Join(dir, id+ext)

	rules := Marker + "\n# " + name + "\n\n" + agent.ProjectRules(o.Instructions)
	for _, f := range []struct {
		path string
		data []byte
		mode os.FileMode
	}{
		{claudeMD, []byte(rules), 0o600},
		{mcpFile, mcp, 0o600},
		{p.Settings, settings, 0o600},
		{p.Script, []byte(script), 0o700},
	} {
		if err := write(f.path, f.data, f.mode); err != nil {
			return Plan{}, err
		}
	}
	return p, nil
}

func conflict(path, why string) error {
	return fmt.Errorf("%w: %s already exists and %s. Move or rename it, then try again", core.ErrConflict, path, why)
}

// read returns nil for a missing file and refuses anything but a regular file.
func read(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return nil, conflict(path, "is not an ordinary file")
	}
	b, err := os.ReadFile(path)
	if b == nil && err == nil {
		b = []byte{}
	}
	return b, err
}

// ours reports whether .mcp.json holds only the server we write.
func ours(b []byte) bool {
	var top map[string]json.RawMessage
	if json.Unmarshal(b, &top) != nil || len(top) != 1 {
		return false
	}
	var servers map[string]struct {
		Args []string `json:"args"`
	}
	if json.Unmarshal(top["mcpServers"], &servers) != nil || len(servers) != 1 {
		return false
	}
	a := servers["pm"].Args
	return len(a) > 0 && a[0] == "mcp" && slices.Contains(a, "rc")
}

func write(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pm-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Chmod(mode), tmp.Close()); err != nil && runtime.GOOS != "windows" {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func jsonFile(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	return append(b, '\n'), err
}

// deniedTools removes built-in tools from the agent's context. It only saves
// tokens and prompts: ToolHook is what blocks every tool that is not ours.
var deniedTools = []string{
	"Bash", "PowerShell", "Read", "Edit", "Write", "NotebookEdit", "Glob", "Grep", "LSP",
	"WebFetch", "WebSearch", "Agent", "Skill", "ToolSearch", "SendMessage", "ListAgents", "Monitor",
	"Artifact", "ArtifactComments", "ArtifactData", "ArtifactCheck", "SavePlugin",
	"CronCreate", "CronDelete", "CronList", "RemoteTrigger", "ScheduleWakeup", "PushNotification",
	"EnterWorktree", "ExitWorktree", "TaskStop", "McpTaskCheck", "ReportFindings",
}

func settings(pmPath, home, id string) map[string]any {
	hook := func(kind string) []any {
		return []any{map[string]any{"hooks": []any{map[string]any{
			"type": "command", "command": pmPath,
			"args": []string{"hook", kind, "--home", home, "--project", id}, "timeout": 30}}}}
	}
	var allow []string
	for _, n := range mcpserver.ToolNames(false) {
		allow = append(allow, mcpserver.Prefix+n)
	}
	return map[string]any{
		"enabledMcpjsonServers":     []string{"pm"},
		"disableClaudeAiConnectors": true,
		"autoMemoryEnabled":         false,
		"permissions": map[string]any{
			"allow": allow,
			"ask":   []string{mcpserver.Prefix + "apply_proposal"},
			"deny":  deniedTools,
		},
		"hooks": map[string]any{"PreToolUse": hook("tool"), "Stop": hook("stop")},
	}
}

// CleanName keeps letters, digits, space, - and _.
func CleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || r == '-' || r == '_' {
			return r
		}
		return -1
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60])
	}
	if s == "" || strings.HasPrefix(s, "-") {
		return strings.TrimSpace("project " + strings.TrimLeft(s, "- "))
	}
	return s
}

func sq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func shellScript(o Options, name, settingsFile string) string {
	return "#!/bin/sh\n" +
		"cd " + sq(o.Project.RootDir) + " || exit 1\n" +
		"export PM_HOME=" + sq(o.Home) + "\n" +
		"exec " + sq(o.Claude) + " remote-control --name " + sq(name) + " --spawn same-dir --settings " + sq(settingsFile) + "\n"
}

// Inside a batch file a percent sign must be doubled. Windows paths cannot
// contain a double quote.
func psq(s string) string {
	// PowerShell treats curly single quotes as delimiters too.
	s = strings.NewReplacer("'", "''", "‘", "‘‘", "’", "’’", "‚", "‚‚", "‛", "‛‛").Replace(s)
	return "'" + s + "'"
}

func bq(s string) string { return strings.ReplaceAll(s, "%", "%%") }

func cmdScript(o Options, name, settingsFile string) string {
	return strings.Join([]string{
		"@echo off",
		"setlocal DisableDelayedExpansion",
		"chcp 65001 >nul",
		`cd /d "` + bq(o.Project.RootDir) + `" || exit /b 1`,
		`set "PM_HOME=` + bq(o.Home) + `"`,
		`"` + bq(o.Claude) + `" remote-control --name "` + name + `" --spawn same-dir --settings "` + bq(settingsFile) + `"`,
		"pause",
		"",
	}, "\r\n")
}

// Launch opens the terminal with the project working directory.
func Launch(p Plan) error {
	switch runtime.GOOS {
	case "windows":
		return launchWindows(p)
	case "darwin":
		return exec.Command("open", p.Script).Run()
	default:
		return fmt.Errorf("%w: opening a terminal is supported on macOS and Windows only", core.ErrInvalid)
	}
}

func hashKey(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return fmt.Sprintf("%x", h[:12])
}
