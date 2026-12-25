package rc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"projectmanager/internal/core"
	"projectmanager/internal/ground"
	"projectmanager/internal/mcpserver"
)

const blockReason = "Some sentences lack a valid source or contain unsupported numbers. Cite a pm ref in square brackets, like [c:12], in every factual sentence, use no general knowledge, or reply NOT_FOUND."

// StopHook requests one correction per turn. stop_hook_active also prevents
// recursion when an older CLI does not provide a usable transcript.
func StopHook(ctx context.Context, s core.Store, home string, projectID int64, in io.Reader, out io.Writer) error {
	var input struct {
		SessionID  string `json:"session_id"`
		TurnID     string `json:"turn_id"`
		Transcript string `json:"transcript_path"`
		Active     bool   `json:"stop_hook_active"`
		Message    string `json:"last_assistant_message"`
	}
	if err := json.NewDecoder(io.LimitReader(in, 8<<20)).Decode(&input); err != nil {
		return fmt.Errorf("read hook input: %w", err)
	}
	if input.Active || input.Message == "" {
		return nil
	}

	turn := latestQuestion(ctx, input.Transcript)
	if input.TurnID != "" {
		turn.ID = input.TurnID
	}
	pending, err := s.Proposals(ctx, projectID, "pending")
	if err != nil {
		return err
	}
	proposed := false
	if !turn.At.IsZero() {
		for _, p := range pending {
			at, err := time.Parse(time.RFC3339, p.CreatedAt)
			proposed = proposed || err == nil && !at.Before(turn.At.Truncate(time.Second))
		}
	}
	res, err := ground.Check(ctx, s, mcpserver.SessionForRC(projectID), []int64{projectID}, false, proposed, turn.Text, input.Message)
	if err != nil {
		return err
	}
	if res.Status != ground.Refused && res.Status != ground.Partial {
		return nil
	}
	if turn.ID != "" {
		dir := filepath.Join(home, "rc")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		marker := filepath.Join(dir, "hook-"+hashKey(fmt.Sprint(projectID), input.SessionID, turn.ID))
		f, err := os.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		prune(dir)
	}
	return json.NewEncoder(out).Encode(map[string]string{"decision": "block", "reason": blockReason})
}

// ToolHook refuses every tool that is not one of ours, including tools of other
// MCP servers and built-in tools added by later CLI versions.
func ToolHook(in io.Reader, out io.Writer) error {
	var input struct {
		Tool string `json:"tool_name"`
	}
	// Unreadable input leaves Tool empty, which is refused below. An error exit
	// would not block the tool.
	_ = json.NewDecoder(io.LimitReader(in, 32<<20)).Decode(&input)
	for _, n := range append(mcpserver.ToolNames(false), "apply_proposal") {
		if input.Tool == mcpserver.Prefix+n {
			return nil
		}
	}
	return json.NewEncoder(out).Encode(map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       "deny",
		"permissionDecisionReason": "Only this project's pm tools may be used here. Use kb_search or a record tool, or reply NOT_FOUND.",
	}})
}

type question struct {
	ID, Text string
	At       time.Time
}

// The transcript also has user entries for tool results. Only a user message
// with text and no tool results begins a new turn.
func latestQuestion(ctx context.Context, path string) question {
	f, err := os.Open(path)
	if err != nil {
		return question{}
	}
	defer f.Close()
	var last question
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for ctx.Err() == nil && sc.Scan() {
		var entry struct {
			Type      string
			UUID      string
			Timestamp time.Time
			IsMeta    bool
			Message   struct{ Content json.RawMessage }
		}
		if json.Unmarshal(sc.Bytes(), &entry) != nil || entry.Type != "user" || entry.UUID == "" || entry.IsMeta {
			continue
		}
		var text string
		if json.Unmarshal(entry.Message.Content, &text) != nil {
			var blocks []struct{ Type, Text string }
			if json.Unmarshal(entry.Message.Content, &blocks) != nil {
				continue
			}
			for _, b := range blocks {
				if b.Type == "tool_result" {
					text = ""
					break
				}
				if b.Type == "text" {
					text += b.Text + "\n"
				}
			}
		}
		if text != "" {
			last = question{ID: entry.UUID, Text: text, At: entry.Timestamp}
		}
	}
	return last
}

func prune(dir string) {
	old, _ := filepath.Glob(filepath.Join(dir, "hook-*"))
	for _, f := range old {
		if st, err := os.Stat(f); err == nil && time.Since(st.ModTime()) > 24*time.Hour {
			_ = os.Remove(f)
		}
	}
}
