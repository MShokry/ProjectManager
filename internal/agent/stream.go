package agent

import (
	"bytes"
	"encoding/json"
	"log"
	"slices"
	"strings"

	"projectmanager/internal/mcpserver"
)

const maxStreamLine = 10 << 20

// Activity is one visible step of the agent.
type Activity struct {
	Tool   string `json:"tool"`
	Detail string `json:"detail"`
}

type usage struct {
	Input         int `json:"input_tokens"`
	Output        int `json:"output_tokens"`
	CacheRead     int `json:"cache_read_input_tokens"`
	CacheCreation int `json:"cache_creation_input_tokens"`
}

// outcome is what one CLI run reported.
type outcome struct {
	sawResult     bool
	isError       bool
	result        string
	errors        []string
	totalCost     float64
	usage         usage
	contextTokens int
	budgetLimited bool
	maxTurns      bool
	limited       bool
	resetsAt      int64
}

type event struct {
	Type       string `json:"type"`
	Subtype    string `json:"subtype"`
	MCPServers []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"mcp_servers"`
	Message *struct {
		Content json.RawMessage `json:"content"`
		Usage   *usage          `json:"usage"`
	} `json:"message"`
	RateLimit *struct {
		Status   string `json:"status"`
		ResetsAt int64  `json:"resetsAt"`
	} `json:"rate_limit_info"`
	IsError      bool     `json:"is_error"`
	Result       string   `json:"result"`
	Errors       []string `json:"errors"`
	TotalCostUSD float64  `json:"total_cost_usd"`
	Usage        *usage   `json:"usage"`
}

// parser reads stream-json line by line. Unknown events and fields are ignored.
type parser struct {
	out      outcome
	activity func(Activity)
	abort    func() // called when the run cannot succeed
	buf      []byte
	skipping bool // inside a line that is too long
	noTools  bool // a run without tools: any tool call stops it
}

// Write splits the CLI output into lines.
func (p *parser) Write(b []byte) (int, error) {
	n := len(b)
	for {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			if !p.skipping && len(p.buf)+len(b) <= maxStreamLine {
				p.buf = append(p.buf, b...)
			} else {
				p.buf, p.skipping = nil, true
			}
			return n, nil
		}
		if !p.skipping && len(p.buf)+i <= maxStreamLine {
			p.line(append(p.buf, b[:i]...))
		}
		p.buf, p.skipping = p.buf[:0], false
		b = b[i+1:]
	}
}

// flush handles a last line without a newline.
func (p *parser) flush() {
	if len(p.buf) > 0 && !p.skipping {
		p.line(p.buf)
	}
	p.buf = nil
}

func (p *parser) line(b []byte) {
	var e event
	if json.Unmarshal(b, &e) != nil {
		return // not an event we understand
	}
	switch e.Type {
	case "system":
		if e.Subtype != "init" || p.noTools {
			return
		}
		status := "missing"
		for _, s := range e.MCPServers {
			if s.Name == "pm" {
				status = s.Status
			}
		}
		if status != "connected" {
			log.Printf("Claude PM tool server status: %q", status)
			p.abort()
		}
	case "rate_limit_event":
		if e.RateLimit != nil && e.RateLimit.Status == "rejected" {
			p.out.limited, p.out.resetsAt = true, e.RateLimit.ResetsAt
		} else if e.RateLimit != nil {
			p.out.resetsAt = e.RateLimit.ResetsAt
		}
	case "assistant":
		if e.Message == nil {
			return
		}
		if u := e.Message.Usage; u != nil {
			p.out.contextTokens = u.Input + u.CacheRead + u.CacheCreation
		}
		var blocks []struct {
			Type  string         `json:"type"`
			Name  string         `json:"name"`
			Input map[string]any `json:"input"`
		}
		if json.Unmarshal(e.Message.Content, &blocks) != nil {
			return
		}
		for _, c := range blocks {
			if c.Type == "tool_use" && p.noTools {
				log.Printf("Claude tried a tool in a run without tools: %q", c.Name)
				p.abort()
			}
			if c.Type == "tool_use" && p.activity != nil {
				name, ok := strings.CutPrefix(c.Name, mcpserver.Prefix)
				if ok && (slices.Contains(mcpserver.ToolNames(true), name) || slices.Contains(mcpserver.ToolNames(false), name)) {
					log.Printf("Claude tool %s: %v", name, c.Input)
					var shown string
					if name != "propose_change" {
						shown = detail(c.Input)
					}
					p.activity(Activity{Tool: name, Detail: shown})
				}
			}
		}
	case "result":
		p.out.sawResult = true
		p.out.budgetLimited = e.Subtype == "error_max_budget_usd"
		p.out.maxTurns = e.Subtype == "error_max_turns"
		p.out.isError = e.IsError || strings.HasPrefix(e.Subtype, "error")
		p.out.result, p.out.errors, p.out.totalCost = e.Result, e.Errors, e.TotalCostUSD
		if e.Usage != nil {
			p.out.usage = *e.Usage
		}
	}
}

// detail is the query, ref or filter of a tool call, for the activity line.
func detail(in map[string]any) string {
	for _, k := range []string{"query", "ref", "kind", "filter", "text", "project"} {
		if s, ok := in[k].(string); ok && s != "" {
			return short(s)
		}
	}
	return ""
}

func short(s string) string {
	r := []rune(s)
	if len(r) > 120 {
		return string(r[:119]) + "…"
	}
	return s
}
