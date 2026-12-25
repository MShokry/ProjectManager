package doctor

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"projectmanager/internal/agent"
	"projectmanager/internal/agent/fakeclaude"
	"projectmanager/internal/core"
)

func TestMain(m *testing.M) {
	fakeclaude.Main()
	os.Exit(m.Run())
}

func TestDoctor(t *testing.T) {
	path, _ := fakeclaude.Setup(t)
	ctx := context.Background()
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	goodOCR := core.OCRInfo{Engine: "vision", Languages: []string{"ar-SA", "en-US"}, Arabic: true}

	check := func(name string, in Input, wantOK bool, wants ...string) {
		t.Helper()
		var b bytes.Buffer
		ok := Print(&b, Run(in))
		if ok != wantOK {
			t.Errorf("%s: ok=%v\n%s", name, ok, b.String())
		}
		for _, w := range wants {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: missing %q in\n%s", name, w, b.String())
			}
		}
	}
	good := agent.Probe(ctx, path)
	check("healthy", Input{Agent: good, OCR: goodOCR, DataDir: "/d"}, true, "claude.ai pro")
	check("missing", Input{Agent: agent.Probe(ctx, "/nowhere/claude"), OCR: goodOCR}, false, "FAIL  claude command", "install Claude Code")
	t.Setenv("FAKE_VERSION", "2.0.0")
	check("old", Input{Agent: agent.Probe(ctx, path), OCR: goodOCR}, false, "claude update")
	t.Setenv("FAKE_VERSION", "")
	t.Setenv("FAKE_SIGNED_OUT", "1")
	check("signed out", Input{Agent: agent.Probe(ctx, path), OCR: goodOCR}, false, "FAIL  claude sign-in")
	t.Setenv("FAKE_SIGNED_OUT", "")
	t.Setenv("ANTHROPIC_API_KEY", "test-value")
	h := agent.Probe(ctx, path)
	check("api key", Input{Agent: h, OCR: goodOCR}, false, "ANTHROPIC_API_KEY is set")
	if h.APIKeyEnv != "ANTHROPIC_API_KEY" {
		t.Error(h.APIKeyEnv)
	}
	check("no Arabic", Input{Agent: good, OCR: core.OCRInfo{Engine: "windows", Languages: []string{"en-US"}, Hint: "add Arabic"}}, false, "FAIL  Arabic OCR", "Fix: add Arabic")
	check("no OCR", Input{Agent: good, OCR: core.OCRInfo{Engine: "none"}}, false, "FAIL  OCR")
	check("database", Input{Agent: good, OCR: goodOCR, Database: errors.New("file is not a database")}, false, "FAIL  database")
}
