package rc

import (
	"bytes"
	"strings"
	"testing"
)

func TestToolHookAllowsOnlyOurTools(t *testing.T) {
	for tool, allowed := range map[string]bool{
		"mcp__pm__kb_search": true, "mcp__pm__apply_proposal": true,
		"mcp__pm__unknown": false, "mcp__hub__add_task": false, "Grep": false, "Bash": false, "FutureTool": false, "": false,
	} {
		var out bytes.Buffer
		if err := ToolHook(strings.NewReader(`{"tool_name":"`+tool+`"}`), &out); err != nil {
			t.Fatal(err)
		}
		if denied := strings.Contains(out.String(), `"permissionDecision":"deny"`); denied == allowed {
			t.Errorf("%q: allowed = %v, want %v", tool, !denied, allowed)
		}
	}
	var out bytes.Buffer
	if err := ToolHook(strings.NewReader("garbage"), &out); err != nil || !strings.Contains(out.String(), "deny") {
		t.Errorf("unreadable input must be refused: %v %s", err, out.String())
	}
}
