package mcpserver

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

type stepOut struct {
	Steps []struct {
		Step                         int
		Ref, Result, Evidence, Error string
	}
}

func steps(t *testing.T, e realEnv, list ...string) stepOut {
	t.Helper()
	out, isErr := call(t, e.cfg, "calc", `{"steps":[`+strings.Join(list, ",")+`]}`)
	var v stepOut
	if isErr || json.Unmarshal([]byte(out), &v) != nil || len(v.Steps) != len(list) {
		t.Fatalf("steps: %s", out)
	}
	return v
}

func TestCalcSteps(t *testing.T) {
	e := newReal(t)
	text := "Completion within 180 days after 24 September 2026. Price EGP 18,400,000; damages 8%."
	ref := e.add(t, "Contract.txt", text)
	e.shown(t, ref, "Contract\n"+text)
	in := func(v string) string { return fmt.Sprintf(`{"value":%q,"ref":%q}`, v, ref) }

	v := steps(t, e,
		`{"op":"add","unit":"calendar","inputs":[`+in("2026-09-24")+`,`+in("180")+`]}`,
		`{"op":"days_between","inputs":[{"value":"2026-12-25","ref":"k:today"},{"step":1}]}`,
		`{"op":"add","unit":"month","inputs":[`+in("2026-09-24")+`,`+in("180")+`]}`, // wrong unit
		`{"op":"add","unit":"calendar","inputs":[{"step":3},`+in("180")+`]}`,        // depends on it
		`{"op":"percent","inputs":[`+in("18400000")+`,`+in("8")+`]}`,
		`{"op":"multiply","inputs":[{"step":9},`+in("8")+`]}`, // not an earlier step
	)
	for i, want := range []string{"2027-03-23", "88", "", "", "1472000", ""} {
		s := v.Steps[i]
		if s.Step != i+1 || s.Result != want || (want == "") != (s.Error != "") || (want != "") != strings.HasPrefix(s.Ref, "k:") {
			t.Errorf("step %d: %+v, want %q", i+1, s, want)
		}
	}
	if !strings.Contains(v.Steps[1].Evidence, v.Steps[0].Ref) || !strings.Contains(v.Steps[3].Error, "step 3 failed") {
		t.Errorf("chaining: %+v", v.Steps)
	}
	// The checks on single values apply to every step.
	bad := e.add(t, "Inv.txt", "Amount: EGP 3.68 million")
	e.shown(t, bad, "Amount: EGP 3.68 million")
	if got := steps(t, e, fmt.Sprintf(`{"op":"sum","label":"Amount","refs":[%q]}`, bad)); got.Steps[0].Error == "" {
		t.Errorf("scale word accepted: %+v", got)
	}
	for _, args := range []string{`{"op":"count","steps":[{"op":"count","refs":["r:1"]}]}`,
		`{"steps":[` + strings.Repeat(`{"op":"count"},`, 12) + `{"op":"count"}]}`} {
		if out, isErr := call(t, e.cfg, "calc", args); !isErr {
			t.Error("accepted", args, out)
		}
	}
}
