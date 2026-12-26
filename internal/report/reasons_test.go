package report

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"projectmanager/internal/core"
)

type manyReasons struct {
	core.Store
	n int
}

func (s manyReasons) Project(context.Context, int64) (core.Project, error) {
	return core.Project{ID: 1, Name: "P"}, nil
}
func (s manyReasons) Summaries(context.Context, string) ([]core.ProjectSummary, error) {
	m := core.ProjectSummary{Project: core.Project{ID: 1}, Health: "red"}
	for i := range s.n {
		m.Reasons = append(m.Reasons, core.Reason{Code: "late_task", Title: fmt.Sprintf("task-%d", i), Days: 1})
	}
	return []core.ProjectSummary{m}, nil
}
func (s manyReasons) ReportSections(context.Context, int64, string, string) (core.ReportSections, error) {
	return core.ReportSections{}, nil
}

func TestHealthReasonsAreCapped(t *testing.T) {
	for n, more := range map[int]string{maxReasons: "", maxReasons + 7: "- and 7 more"} {
		out, err := Generate(t.Context(), manyReasons{n: n}, 1, "2026-06-10", 7, "en")
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(out, "- task-"); got != maxReasons || strings.Contains(out, "more") != (more != "") || !strings.Contains(out, more) {
			t.Errorf("%d reasons: %d listed\n%s", n, got, out)
		}
	}
}
