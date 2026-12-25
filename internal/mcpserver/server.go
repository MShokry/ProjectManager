// Package mcpserver is a small stdio MCP server that exposes one project (or a
// read-only portfolio) to the agent. Everything it returns is recorded first, so
// that answers can be checked against what the agent was really shown.
package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"projectmanager/internal/clock"
	"slices"

	"projectmanager/internal/core"
)

// Prefix of the tool names as the CLI sees them.
const Prefix = "mcp__pm__"

// Config selects what the server exposes.
type Config struct {
	Store      core.Store
	SetupID    int64
	SetupBatch int
	ProjectID  int64 // ignored when Portfolio
	Portfolio  bool
	RC         bool // --surface rc: adds apply_proposal
	SessionID  string
	TurnID     string
	Version    string
	Today      func() string // local date; defaults to time.Now
}

// SessionForRC is the retrieval session used by Remote Control of a project.
func SessionForRC(projectID int64) string { return fmt.Sprintf("rc-%d", projectID) }

// ToolNames lists the tools of a scope, without apply_proposal.
func ToolNames(portfolio bool) []string {
	if portfolio {
		return []string{"portfolio_overview", "kb_search", "kb_read", "list_records", "get_record", "kb_list", "calc"}
	}
	return []string{"kb_search", "kb_read", "list_documents", "list_records", "get_record", "propose_change", "kb_list", "calc"}
}

type server struct{ Config }

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

const maxLine = 4 << 20

// Serve answers JSON-RPC messages, one per line, until in ends.
func Serve(ctx context.Context, cfg Config, in io.Reader, out io.Writer) error {
	if cfg.Today == nil {
		cfg.Today = clock.Today
	}
	if cfg.RC {
		if cfg.SessionID == "" {
			cfg.SessionID = SessionForRC(cfg.ProjectID)
		}
		if cfg.TurnID == "" {
			cfg.TurnID = "rc"
		}
	}
	s := &server{cfg}
	if cfg.SessionID != "" && cfg.SetupID == 0 {
		seen, err := cfg.Store.Retrieved(ctx, cfg.SessionID)
		if err != nil {
			return err
		}
		if seen["k:today"] != "Today = "+cfg.Today() {
			// Direct MCP and Remote Control sessions may not have a chat session row.
			_ = s.log(ctx, []core.Retrieval{{ProjectID: cfg.ProjectID, Ref: "k:today", Text: "Today = " + cfg.Today()}})
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	lines := make(chan []byte)
	scanError := make(chan error, 1)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(in)
		sc.Buffer(make([]byte, 64<<10), maxLine)
		for sc.Scan() {
			select {
			case lines <- bytes.Clone(sc.Bytes()):
			case <-ctx.Done():
				scanError <- nil
				return
			}
		}
		scanError <- sc.Err()
	}()
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	for {
		var line []byte
		select {
		case <-ctx.Done():
			if reader, ok := in.(io.ReadCloser); ok {
				_ = reader.Close()
			}
			return nil
		case raw, ok := <-lines:
			if !ok {
				return <-scanError
			}
			line = bytes.TrimSpace(raw)
		}
		if len(line) == 0 {
			continue
		}
		var req request
		if err := json.Unmarshal(line, &req); err != nil {
			if err := enc.Encode(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error"}}); err != nil {
				return err
			}
			continue
		}
		if len(req.ID) == 0 { // a notification
			continue
		}
		res := response{JSONRPC: "2.0", ID: req.ID}
		res.Result, res.Error = s.handle(ctx, req)
		if err := enc.Encode(res); err != nil {
			return fmt.Errorf("write reply: %w", err)
		}
	}
}

func (s *server) handle(ctx context.Context, req request) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p) // an absent version gets our default
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = "2025-06-18"
		}
		return map[string]any{
			"protocolVersion": p.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "pm", "version": s.Version},
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": s.tools()}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			return nil, &rpcError{-32602, "tools/call needs a name"}
		}
		if !slices.ContainsFunc(s.tools(), func(t tool) bool { return t.Name == p.Name }) {
			return nil, &rpcError{-32602, "unknown tool: " + p.Name}
		}
		text, err := s.call(ctx, p.Name, p.Arguments)
		isErr := err != nil
		if isErr {
			text = errorText(err)
			log.Printf("pm mcp: %s: %v", p.Name, err)
		}
		return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": isErr}, nil
	}
	return nil, &rpcError{-32601, "method not found: " + req.Method}
}

func errorText(err error) string {
	switch {
	case errors.Is(err, core.ErrNotFound):
		return "not found in this project"
	case errors.Is(err, core.ErrInvalid), errors.Is(err, core.ErrConflict):
		return err.Error()
	}
	return "the tool failed: " + err.Error()
}
