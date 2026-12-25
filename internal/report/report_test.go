package report

import (
	"context"
	"flag"
	"os"
	"strings"
	"testing"
	"time"

	"projectmanager/internal/core"
	"projectmanager/internal/server/fakestore"
)

var update = flag.Bool("update", false, "rewrite the golden file")

func ptr[T any](v T) *T { return &v }

func TestGolden(t *testing.T) {
	ctx := context.Background()
	s := fakestore.New()
	p, _ := s.CreateProject(ctx, core.Project{Slug: "a", Name: "Lantern", RootDir: "/a"})
	add := func(kind, title, status, due, owner string, prob, impact int) {
		_, err := s.CreateRecord(ctx, p.ID, core.RecordPatch{Kind: &kind, Title: &title, Status: &status, Due: &due, Owner: &owner, Probability: &prob, Impact: &impact})
		if err != nil {
			t.Fatal(err)
		}
	}
	// The fake store uses the current time. The report uses the local day.
	today := time.Now().Format(time.DateOnly)
	add("task", "Order servers", "todo", "2020-01-02", "Sara", 0, 0)
	add("task", "Write plan", "done", "", "Omar", 0, 0)
	add("task", "Get access | badge", "blocked", "2099-02-01", "", 0, 0)
	add("risk", "Vendor delay", "open", "", "Sara", 3, 3)
	add("risk", "Power cut", "mitigating", "", "", 4, 5)
	add("issue", "مشكلة في الشبكة", "open", "", "هدى", 0, 0)
	add("decision", "Use one site", "approved", "", "Omar", 0, 0)
	add("milestone", "Go live", "planned", "2099-03-01", "Sara", 0, 0)

	got, err := Generate(ctx, s, p.ID, today, 7, "en")
	if err != nil {
		t.Fatal(err)
	}
	got = strings.ReplaceAll(got, today, "TODAY")
	if *update {
		os.WriteFile("testdata/report.md", []byte(got), 0o644)
	}
	want, err := os.ReadFile("testdata/report.md")
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("report differs:\n%s", got)
	}
	ar, err := Generate(ctx, s, p.ID, today, 7, "ar")
	if err != nil || !strings.Contains(ar, "تقرير الحالة") || !strings.Contains(ar, "المخاطر المفتوحة") {
		t.Errorf("arabic: %v %s", err, ar)
	}
	if _, err := Generate(ctx, s, 999, today, 7, "en"); err == nil {
		t.Error("unknown project accepted")
	}
}
