// Package doctor turns health facts into one line per check, with the fix.
package doctor

import (
	"fmt"
	"io"
	"strings"

	"projectmanager/internal/agent"
	"projectmanager/internal/core"
)

// Input is what was found on this computer.
type Input struct {
	Agent    agent.Health
	OCR      core.OCRInfo
	OCRErr   error
	DataDir  string
	Database error // nil when the database opened
}

// Check is one result. Fix is empty when OK.
type Check struct {
	Name   string
	OK     bool
	Detail string
	Fix    string
}

// Run evaluates every check.
func Run(in Input) []Check {
	var out []Check
	add := func(name string, ok bool, detail, fix string) {
		if ok {
			fix = ""
		}
		out = append(out, Check{name, ok, detail, fix})
	}
	h := in.Agent
	add("claude command", h.Found, h.Path, "install Claude Code, then run `claude` once to sign in")
	if h.Found {
		add("claude version", agent.VersionAtLeast(h.Version, agent.MinVersion), h.Version,
			"run `claude update`; version "+agent.MinVersion+" or newer is needed")
		add("claude sign-in", h.LoggedIn, strings.TrimSpace(h.AuthMethod+" "+h.Plan), "run `claude` in a terminal and sign in")
	}
	detail := "no API key variable"
	if h.APIKeyEnv != "" {
		detail = h.APIKeyEnv + " is set"
	}
	add("billing", h.APIKeyEnv == "", detail, "unset "+h.APIKeyEnv+", or usage may be billed to that key")

	ocrFix := in.OCR.Hint
	if ocrFix == "" {
		ocrFix = "scanned pages are not read without OCR; see the README"
	}
	engine := in.OCR.Engine
	if engine == "" {
		engine = "none"
	}
	if in.OCRErr != nil {
		engine += " (" + in.OCRErr.Error() + ")"
	}
	haveOCR := in.OCR.Engine != "" && in.OCR.Engine != "none"
	add("OCR", haveOCR, engine, ocrFix)
	if haveOCR {
		fix := in.OCR.Hint
		if fix == "" {
			fix = "add the Arabic language to the system's OCR"
		}
		add("Arabic OCR", in.OCR.Arabic, strings.Join(in.OCR.Languages, ", "), fix)
	}
	dbDetail := in.DataDir
	if in.Database != nil {
		dbDetail = in.Database.Error()
	}
	add("database", in.Database == nil, dbDetail, "check that "+in.DataDir+" is writable; restore a backup if the file is damaged")
	return out
}

// Print writes one line per check and reports whether all passed.
func Print(w io.Writer, checks []Check) bool {
	ok := true
	for _, c := range checks {
		if c.OK {
			fmt.Fprintf(w, "ok    %-15s %s\n", c.Name, oneLine(c.Detail))
			continue
		}
		ok = false
		fmt.Fprintf(w, "FAIL  %-15s %s. Fix: %s\n", c.Name, oneLine(c.Detail), oneLine(c.Fix))
	}
	return ok
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
