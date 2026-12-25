package mcpserver

import (
	"context"
	"strings"
	"testing"

	"projectmanager/internal/ground"
)

func TestCalcRefusesWhatItCannotRead(t *testing.T) {
	e := newReal(t)
	texts := []string{"Amount: EGP 3.68 million", "Amount: EGP 500,000", "Amount: EGP (200,000)",
		"The Contractor shall notify within 30 days after 24 September 2026. Fee 15 percent. Ratio 1,5."}
	var refs []string
	for i, s := range texts {
		ref := e.add(t, "Doc "+string(rune('a'+i))+".txt", s)
		e.shown(t, ref, s)
		refs = append(refs, ref)
	}
	a, b, c, d := refs[0], refs[1], refs[2], refs[3]
	for _, args := range []string{
		`{"op":"sum","label":"Amount","refs":["` + a + `","` + b + `"]}`,
		`{"op":"sum","label":"Amount","refs":["` + b + `","` + c + `"]}`,
		`{"op":"add","unit":"month","inputs":[{"value":"2026-09-24","ref":"` + d + `"},{"value":"30","ref":"` + d + `"}]}`,
		`{"op":"add","unit":"business","inputs":[{"value":"2026-09-24","ref":"` + d + `"},{"value":"30","ref":"` + d + `"}]}`,
		`{"op":"multiply","inputs":[{"value":"1,5","ref":"` + d + `"},{"value":"30","ref":"` + d + `"}]}`,
	} {
		if out, isErr := call(t, e.cfg, "calc", args); !isErr {
			t.Errorf("accepted %s: %s", args, out)
		}
	}
	// A claim set in bold does not borrow the reference of the line below it.
	for _, claim := range []string{"**The client has accepted the delay claim**\n", "**Client accepted our claim**\n\n"} {
		r, err := ground.Check(context.Background(), e.db, "s", []int64{e.pid}, false, false, "q", claim+"The fee is 15 percent ["+d+"].")
		if err != nil || strings.Contains(r.Answer, "accepted") || !strings.Contains(r.Answer, "15 percent") {
			t.Errorf("answer %q %v", r.Answer, err)
		}
	}
}
