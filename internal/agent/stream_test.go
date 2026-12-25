package agent

import (
	"os"
	"testing"
)

// The fixture is a real run of claude 2.1.357 with invented data, ids removed.
func TestRecordedStream(t *testing.T) {
	b, err := os.ReadFile("testdata/stream.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var acts []Activity
	p := &parser{activity: func(a Activity) { acts = append(acts, a) }, abort: func() { t.Error("aborted") }}
	for len(b) > 0 { // in small pieces, as from a pipe
		n := min(len(b), 100)
		p.Write(b[:n])
		b = b[n:]
	}
	p.flush()
	o := p.out
	if !o.sawResult || o.isError || o.result != "The Lantern pilot budget is 4200 credits. [c:2]" {
		t.Fatalf("outcome: %+v", o)
	}
	if o.totalCost <= 0 || o.usage.CacheCreation != 2908 || o.contextTokens != 2910 || o.limited {
		t.Errorf("usage: %+v", o)
	}
	if len(acts) != 2 || acts[0] != (Activity{"kb_search", "pilot budget"}) {
		t.Errorf("activities: %+v", acts)
	}
}

func TestProposalActivityDoesNotExposeTitle(t *testing.T) {
	var got []Activity
	p := parser{activity: func(a Activity) { got = append(got, a) }}
	p.line([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"mcp__pm__propose_change","input":{"fields":{"title":"model text"},"ref":"r:12"}},{"type":"tool_use","name":"mcp__pm__kb_search","input":{"query":"actual search"}}]}}`))
	if len(got) != 2 || got[0] != (Activity{Tool: "propose_change"}) || got[1] != (Activity{Tool: "kb_search", Detail: "actual search"}) {
		t.Fatalf("activity: %+v", got)
	}
}
