package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"time"
)

// tail keeps the end of the CLI's error output.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 4096 {
		t.b = t.b[len(t.b)-4096:]
	}
	return len(p), nil
}

// exec runs one CLI process and always leaves no child behind.
func (m *Manager) exec(ctx context.Context, path string, args []string, dir, stdin string, activity func(Activity)) (outcome, error) {
	return m.execMode(ctx, path, args, dir, stdin, activity, false)
}

func (m *Manager) execMode(ctx context.Context, path string, args []string, dir, stdin string, activity func(Activity), noTools bool) (outcome, error) {
	ctx, abort := context.WithCancelCause(ctx)
	defer abort(nil)
	if ctx.Err() != nil {
		return outcome{}, m.stopped(ctx)
	}

	reason := errMCP
	if noTools {
		reason = errTool
	}
	p := &parser{activity: activity, abort: func() { abort(reason) }, noTools: noTools}
	errOut := &tail{}
	cmd := exec.Command(path, args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Stdout, cmd.Stderr = p, errOut
	cmd.WaitDelay = 2 * time.Second
	cleanup, err := startTree(cmd)
	if err != nil {
		log.Printf("start claude: %v", err)
		return outcome{}, &turnError{"missing", "Claude did not start.", err}
	}
	defer cleanup()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	select {
	case err = <-exited:
	case <-ctx.Done():
		interrupt(cmd)
		select {
		case err = <-exited:
		case <-time.After(m.cfg.KillDelay):
			cleanup()
			err = <-exited
		}
	}
	p.flush()
	out := p.out
	if ctx.Err() != nil {
		return out, m.stopped(ctx)
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	if err == nil && out.sawResult && !out.isError && !out.limited {
		return out, nil
	}

	msg := strings.TrimSpace(strings.Join(append([]string{out.result}, out.errors...), " "))
	if !out.isError && err != nil {
		msg = ""
	}
	if msg == "" {
		msg = strings.TrimSpace(string(errOut.b))
	}
	if msg == "" && err != nil {
		msg = "claude stopped: " + err.Error()
	}
	if msg == "" {
		msg = "claude ended without an answer"
	}
	log.Printf("Claude CLI failure (%v): %s", err, cut(msg, 1200))
	lower := strings.ToLower(msg)
	if out.limited || strings.Contains(lower, "usage limit") || strings.Contains(lower, "hit your limit") {
		return out, &turnError{"usage_limit", limitMessage(out.resetsAt), err}
	}
	switch {
	case out.maxTurns:
		return out, &turnError{"max_turns", "The question needed too many steps. Ask it in parts.", err}
	case strings.Contains(lower, "no conversation found"):
		return out, &turnError{"lost_session", "The Claude conversation could not be resumed.", err}
	case strings.Contains(lower, "is already in use"):
		return out, &turnError{"session_in_use", "The Claude conversation is already in use.", err}
	case strings.Contains(lower, "not logged in"), strings.Contains(lower, "not signed in"), strings.Contains(lower, "please run /login"):
		return out, &turnError{"sign_in", "Sign in to Claude Code in a terminal and try again.", err}
	default:
		return out, &turnError{"cli", "Claude could not complete the request.", err}
	}
}

func limitMessage(resetsAt int64) string {
	if resetsAt <= 0 {
		return "Your Claude usage limit is reached."
	}
	// The interface reads the time between the parentheses.
	return fmt.Sprintf("Your Claude usage limit is reached. It resets at (%s).", time.Unix(resetsAt, 0).UTC().Format(time.RFC3339))
}

func (m *Manager) stopped(ctx context.Context) error {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errTimeout):
		return &turnError{"timeout", fmt.Sprintf("The agent did not answer within %s.", m.cfg.Timeout), errTimeout}
	case errors.Is(cause, errTool):
		return &turnError{"cli", "The run was stopped: it tried to use a tool.", errTool}
	case errors.Is(cause, errMCP):
		return &turnError{"tools", "The PM tool server did not connect. Run `pm doctor`.", errMCP}
	default:
		return &turnError{"cancelled", "Cancelled.", errCancelled}
	}
}
