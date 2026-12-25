package web

import (
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := Static.ReadFile("static/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSafeAndSelfContained(t *testing.T) {
	forbidden := []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function",
		"http://", "https://", "@import", "style="}
	err := fs.WalkDir(Static, "static", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := Static.ReadFile(path)
		if err != nil {
			return err
		}
		for _, f := range forbidden {
			if strings.Contains(string(b), f) {
				t.Errorf("%s contains %q", path, f)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if src, err := os.ReadFile("web.go"); err != nil || strings.Contains(string(src), "innerHTML") {
		t.Error("web.go")
	}
	page := read(t, "index.html")
	if regexp.MustCompile(`<script(?:\s[^>]*)?>[^<]|<style|\son\w+=`).MatchString(page) {
		t.Error("inline script, style or handler in index.html")
	}
}

// Every string used by the interface exists in both languages.
func TestStrings(t *testing.T) {
	table := read(t, "i18n.js")
	en, ar, ok := strings.Cut(table, `"ar": {`)
	if !ok {
		t.Fatal("no Arabic table")
	}
	keyRe := regexp.MustCompile(`(?m)^\s*"([A-Za-z0-9_]+)": "`)
	keys := func(s string) map[string]bool {
		m := map[string]bool{}
		for _, k := range keyRe.FindAllStringSubmatch(s, -1) {
			m[k[1]] = true
		}
		return m
	}
	e, a := keys(en), keys(ar)
	for k := range e {
		if !a[k] {
			t.Errorf("no Arabic for %s", k)
		}
	}
	for k := range a {
		if !e[k] {
			t.Errorf("no English for %s", k)
		}
	}
	app := read(t, "app.js")
	for _, m := range regexp.MustCompile(`\bt\('([A-Za-z0-9_]+)'[),]`).FindAllStringSubmatch(app, -1) {
		if !e[m[1]] {
			t.Errorf("missing string %s", m[1])
		}
	}
}

func TestDashboardInteractions(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is unavailable")
	}
	cmd := exec.CommandContext(t.Context(), node, "--test", "testdata/dashboard.cjs")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("dashboard regressions: %v\n%s", err, output)
	}
}
