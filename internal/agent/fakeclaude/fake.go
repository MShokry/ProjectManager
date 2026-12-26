// Package fakeclaude imitates the claude CLI for tests. A test binary calls
// Main from TestMain; the manager then runs that binary as "claude".
//
// The behaviour is chosen by words in the question:
// fail, crash, hang, limit, noise, lost, refuse, stubborn, nomcp.
package fakeclaude

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Call is one invocation, as recorded in the log.
type Call struct {
	Args   []string `json:"args"`
	Stdin  string   `json:"stdin"`
	Dir    string   `json:"dir"`
	MCP    string   `json:"mcp"`
	Prompt string   `json:"prompt"`
}

// Flag returns the value after a flag.
func (c Call) Flag(name string) string {
	if i := slices.Index(c.Args, name); i >= 0 && i+1 < len(c.Args) {
		return c.Args[i+1]
	}
	return ""
}

// Calls reads the log written by Main.
func Calls(logFile string) []Call {
	b, err := os.ReadFile(logFile)
	if err != nil {
		return nil
	}
	var out []Call
	d := json.NewDecoder(strings.NewReader(string(b)))
	for d.More() {
		var c Call
		if d.Decode(&c) != nil {
			break
		}
		out = append(out, c)
	}
	return out
}

// Setup makes this test binary act as claude for child processes and returns
// its path and the log file. FAKE_REF is the source ref the answers cite.
func Setup(t interface {
	Setenv(string, string)
	TempDir() string
}) (path, logFile string) {
	logFile = t.TempDir() + "/calls.jsonl"
	t.Setenv("PM_FAKE_CLAUDE", "1")
	t.Setenv("FAKE_LOG", logFile)
	path, err := os.Executable()
	if err != nil {
		panic(err)
	}
	return path, logFile
}

// Main runs the fake and exits when the environment asks for it.
func Main() {
	if os.Getenv("FAKE_CHILD") != "" {
		signal.Ignore(os.Interrupt)
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	if os.Getenv("PM_FAKE_CLAUDE") == "" {
		return
	}
	os.Exit(run(os.Args[1:]))
}

func emit(v map[string]any) {
	b, _ := json.Marshal(v)
	fmt.Println(string(b))
}

func run(args []string) int {
	if len(args) == 1 && args[0] == "--version" {
		v := os.Getenv("FAKE_VERSION")
		if v == "" {
			v = "2.1.357"
		}
		fmt.Println(v + " (Claude Code)")
		return 0
	}
	if len(args) == 2 && args[0] == "auth" {
		if os.Getenv("FAKE_SIGNED_OUT") != "" {
			fmt.Println(`{"loggedIn":false}`)
			return 1
		}
		method := os.Getenv("FAKE_AUTH_METHOD")
		if method == "" {
			method = "claude.ai"
		}
		emit(map[string]any{"loggedIn": true, "authMethod": method, "subscriptionType": "pro"})
		return 0
	}
	in, _ := io.ReadAll(os.Stdin)
	c := Call{Args: args, Stdin: string(in)}
	c.Dir, _ = os.Getwd()
	if b, err := os.ReadFile(c.Flag("--mcp-config")); err == nil {
		c.MCP = string(b)
	}
	if b, err := os.ReadFile(c.Flag("--system-prompt-file")); err == nil {
		c.Prompt = string(b)
	}
	session, resumed := c.Flag("--session-id"), false
	if session == "" {
		session, resumed = c.Flag("--resume"), true
	}
	logFile := os.Getenv("FAKE_LOG")
	n := 1 // runs of this session, for the cumulative cost
	for _, old := range Calls(logFile) {
		if old.Flag("--session-id") == session || old.Flag("--resume") == session {
			n++
		}
	}
	b, _ := json.Marshal(c)
	f, err := os.OpenFile(logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 3
	}
	f.Write(append(b, '\n'))
	f.Close()

	q := c.Stdin
	has := func(w string) bool { return strings.Contains(q, w) }
	// A run without tool servers answers with FAKE_PLAIN.
	if c.MCP == `{"mcpServers":{}}` {
		emit(map[string]any{"type": "system", "subtype": "init", "mcp_servers": []any{}})
		if os.Getenv("FAKE_PLAIN_TOOL") != "" {
			emit(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
				map[string]any{"type": "tool_use", "name": "Bash", "input": map[string]any{}}}}})
			time.Sleep(10 * time.Second)
		}
		emit(map[string]any{"type": "result", "subtype": "success", "result": os.Getenv("FAKE_PLAIN"), "total_cost_usd": 0.02})
		return 0
	}
	if has("lost") && resumed {
		fmt.Fprintln(os.Stderr, "No conversation found with session ID: "+session)
		return 1
	}
	status := "connected"
	if has("nomcp") {
		status = "failed"
	}
	emit(map[string]any{"type": "system", "subtype": "init", "mcp_servers": []any{map[string]any{"name": "pm", "status": status}}})
	if has("nomcp") {
		time.Sleep(10 * time.Second)
	}
	use := map[string]any{"input_tokens": 100, "output_tokens": 20, "cache_read_input_tokens": 1000, "cache_creation_input_tokens": 50}
	if v, err := strconv.Atoi(os.Getenv("FAKE_CONTEXT")); err == nil {
		use["cache_read_input_tokens"] = v
	}
	emit(map[string]any{"type": "assistant", "message": map[string]any{"usage": use, "content": []any{
		map[string]any{"type": "tool_use", "name": "mcp__pm__kb_search", "input": map[string]any{"query": "budget"}}}}})
	cost := 0.01 * float64(n)
	result := func(text string, isErr bool) {
		emit(map[string]any{"type": "result", "subtype": "success", "is_error": isErr, "result": text,
			"total_cost_usd": cost, "usage": use, "session_id": session})
	}
	retry := has("cite every statement")
	if delay, err := time.ParseDuration(os.Getenv("FAKE_RETRY_DELAY")); err == nil && (retry || has("timed-refusal")) {
		time.Sleep(delay)
	}
	if has("exit-with-child") || has("hang") {
		if pidFile := os.Getenv("FAKE_PIDFILE"); pidFile != "" {
			self, _ := os.Executable()
			child := exec.Command(self)
			child.Env = append(os.Environ(), "FAKE_CHILD=1")
			if has("hang") {
				child.Stdout = os.Stdout // exercise cleanup with an inherited pipe
			}
			if err := child.Start(); err != nil {
				return 3
			}
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(child.Process.Pid)), 0o600)
			_ = child.Process.Release()
		}
	}
	switch {
	case has("fail"):
		result("API Error: something broke", true)
		return 1
	case has("too many steps"):
		emit(map[string]any{"type": "result", "subtype": "error_max_turns", "is_error": true, "errors": []string{"Reached maximum number of turns (20)"}, "total_cost_usd": 0.01})
		return 1
	case has("crash"):
		fmt.Fprintln(os.Stderr, "segmentation fault")
		return 2
	case has("limit") || retry && os.Getenv("FAKE_RETRY_LIMIT") != "":
		emit(map[string]any{"type": "rate_limit_event", "rate_limit_info": map[string]any{"status": "rejected", "resetsAt": 1798135200}})
		result("You've hit your session limit", true)
		return 1
	case has("hang"):
		signal.Ignore(os.Interrupt)
		time.Sleep(30 * time.Second)
		return 0
	case has("noise"):
		fmt.Println("this is not json")
		fmt.Println(strings.Repeat("x", 11<<20))
		emit(map[string]any{"type": "system", "subtype": "post_turn_summary"})
		emit(map[string]any{"type": "something_new", "data": []int{1}})
		emit(map[string]any{"type": "user", "message": map[string]any{"content": "tool result"}})
	}
	ref := os.Getenv("FAKE_REF")
	switch {
	case has("stubborn"), has("refuse"), has("timed-refusal"), has("cite every statement") && os.Getenv("FAKE_STUBBORN") != "":
		result("Trust me, it is fine.", false)
	default:
		result("The budget is 500 ["+ref+"].", false)
	}
	return 0
}
