package agent

import (
	"context"
	"os"
	"path/filepath"
)

// PlainResult is the text of one run without tools, and what it cost.
type PlainResult struct {
	Text    string
	CostUSD float64
}

// plainArguments is the command line of a run that can do nothing but answer:
// no tools, no tool servers, no settings, one turn.
func plainArguments(model, effort, budget, mcpFile, promptFile string) []string {
	return []string{"-p", "--output-format", "stream-json", "--verbose",
		"--model", model, "--effort", effort,
		"--tools", "", "--disable-slash-commands",
		"--strict-mcp-config", "--mcp-config", mcpFile,
		"--permission-mode", "dontAsk", "--permission-prompts", "none",
		"--setting-sources", "",
		"--settings", `{"autoMemoryEnabled":false,"enableArtifact":false,"disableClaudeAiConnectors":true}`,
		"--system-prompt-file", promptFile, "--max-turns", "1", "--max-budget-usd", budget,
		"--no-session-persistence"}
}

// Plain sends input to the agent once, for text that cannot be trusted. It
// takes the project's turn, so a question cannot run at the same time.
func (m *Manager) Plain(ctx context.Context, scope int64, system, input string) (PlainResult, error) {
	var res PlainResult
	if err := m.reserve(scope); err != nil {
		return res, err
	}
	defer m.release(scope, "")
	ctx, cancel := context.WithTimeoutCause(ctx, m.cfg.Timeout, errTimeout)
	defer cancel()
	stop := context.AfterFunc(m.ctx, cancel)
	defer stop()
	path, err := m.claude(ctx)
	if err != nil {
		return res, err
	}
	dir, err := os.MkdirTemp(m.cfg.Home, "plain-")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(dir)
	work := filepath.Join(dir, "work")
	if err := os.Mkdir(work, 0o700); err != nil {
		return res, err
	}
	mcpFile, promptFile := filepath.Join(dir, "mcp.json"), filepath.Join(dir, "prompt.txt")
	if err := os.WriteFile(mcpFile, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		return res, err
	}
	if err := os.WriteFile(promptFile, []byte(system), 0o600); err != nil {
		return res, err
	}
	args := plainArguments(m.setting(ctx, "model", DefaultModel), m.setting(ctx, "effort", DefaultEffort),
		m.setting(ctx, "max_budget_usd", DefaultBudget), mcpFile, promptFile)
	out, err := m.execMode(ctx, path, args, work, input, nil, true)
	res.Text, res.CostUSD = out.result, out.totalCost
	return res, err
}
