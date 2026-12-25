package server

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"time"

	"projectmanager/internal/core"
	"projectmanager/internal/report"
)

// HighRisk is probability × impact from which a risk is high (section 5).
const HighRisk = 12

type attention struct {
	Overdue   []core.Record `json:"overdue"`
	DueSoon   []core.Record `json:"due_soon"`
	Blocked   []core.Record `json:"blocked"`
	HighRisks []core.Record `json:"high_risks"`
}

// attention sorts the open records of a project (0 = all) into the lists of
// the Today view.
func (s *Server) attention(ctx context.Context, projectID int64, today string) (attention, error) {
	a := attention{[]core.Record{}, []core.Record{}, []core.Record{}, []core.Record{}}
	day, err := time.Parse("2006-01-02", today)
	if err != nil {
		return a, err
	}
	soon := day.AddDate(0, 0, 7).Format("2006-01-02")
	for _, kind := range []string{"task", "milestone", "dependency", "risk"} {
		rs, err := s.Store.Records(ctx, core.RecordFilter{ProjectID: projectID, Kind: kind, Status: "open", Limit: 500})
		if err != nil {
			return a, err
		}
		for _, r := range rs {
			if (kind == "task" || kind == "milestone") && r.Due != "" {
				switch {
				case r.Due < today:
					a.Overdue = append(a.Overdue, r)
				case r.Due <= soon:
					a.DueSoon = append(a.DueSoon, r)
				}
			}
			if r.Status == "blocked" {
				a.Blocked = append(a.Blocked, r)
			}
			if kind == "risk" && r.Probability*r.Impact >= HighRisk {
				a.HighRisks = append(a.HighRisks, r)
			}
		}
	}
	for _, l := range [][]core.Record{a.Overdue, a.DueSoon} {
		sort.SliceStable(l, func(i, j int) bool { return l[i].Due < l[j].Due })
	}
	sort.SliceStable(a.HighRisks, func(i, j int) bool {
		return a.HighRisks[i].Probability*a.HighRisks[i].Impact > a.HighRisks[j].Probability*a.HighRisks[j].Impact
	})
	return a, nil
}

func (s *Server) today(w http.ResponseWriter, r *http.Request, p core.Project) error {
	ctx, today := r.Context(), s.Today()
	sums, err := s.Store.Summaries(ctx, today)
	if err != nil {
		return err
	}
	sum := core.ProjectSummary{Project: p, Health: "green"} // archived projects have none
	for _, m := range sums {
		if m.Project.ID == p.ID {
			sum = m
		}
	}
	a, err := s.attention(ctx, p.ID, today)
	if err != nil {
		return err
	}
	props, err := s.approvalCards(ctx, p.ID, "pending")
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"summary": sum, "overdue": a.Overdue, "due_soon": a.DueSoon,
		"blocked": a.Blocked, "high_risks": a.HighRisks, "proposals": list(props)})
	return nil
}

func (s *Server) portfolio(w http.ResponseWriter, r *http.Request) error {
	ctx, today := r.Context(), s.Today()
	sums, err := s.Store.Summaries(ctx, today)
	if err != nil {
		return err
	}
	a, err := s.attention(ctx, 0, today)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"projects": list(sums), "overdue": a.Overdue, "high_risks": a.HighRisks})
	return nil
}

func (s *Server) report(w http.ResponseWriter, r *http.Request, p core.Project) error {
	days, err := intParam(r, "days", 7, 1, 365)
	if err != nil {
		return err
	}
	lang, err := s.Store.Setting(r.Context(), "language")
	if err != nil {
		return err
	}
	today := s.Today()
	md, err := report.Generate(r.Context(), s.Store, p.ID, today, days, lang)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-status-%s.md"`, p.Slug, today))
	_, err = w.Write([]byte(md))
	return err
}

func (s *Server) usage(w http.ResponseWriter, r *http.Request) error {
	days, err := intParam(r, "days", 30, 1, 3650)
	if err != nil {
		return err
	}
	u, err := s.Store.UsageByScope(r.Context(), time.Now().UTC().AddDate(0, 0, -days).Format(time.RFC3339))
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"usage": list(u)})
	return nil
}
