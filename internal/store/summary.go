package store

import (
	"context"
	"time"

	"projectmanager/internal/core"
	"projectmanager/internal/insight"
)

func (d *DB) Summaries(ctx context.Context, today string) ([]core.ProjectSummary, error) {
	date, err := time.Parse(time.DateOnly, today)
	if err != nil {
		return nil, invalid("today must be YYYY-MM-DD")
	}
	soon := date.AddDate(0, 0, 7).Format(time.DateOnly)
	projects, err := d.Projects(ctx, false)
	if err != nil {
		return nil, err
	}
	out := make([]core.ProjectSummary, 0, len(projects))
	for _, p := range projects {
		s := core.ProjectSummary{Project: p}
		if err := d.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM documents WHERE project_id=?1 AND status NOT IN ('missing','excluded')),
			(SELECT count(*) FROM proposals WHERE project_id=?1 AND status='pending')`, p.ID).Scan(&s.Documents, &s.Pending); err != nil {
			return nil, err
		}
		records, err := d.VaultRecords(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		dates := insight.Dates(records)
		for _, r := range records {
			if core.IsClosed(r.Kind, r.Status) {
				continue
			}
			due, expected := dates(r)
			dated := r.Kind == "task" || r.Kind == "milestone" || r.Kind == "obligation" || r.Kind == "payment" || r.Kind == "deliverable"
			if dated && due != "" {
				if due < today {
					if !expected {
						s.Overdue++
					}
					if r.Kind == "task" {
						s.OverdueTasks++
					}
				} else if due <= soon {
					s.DueSoon++
				}
			}
			switch r.Kind {
			case "task":
				s.OpenTasks++
			case "issue":
				s.OpenIssues++
			case "risk":
				if r.Probability*r.Impact >= insight.HighRisk {
					s.HighRisks++
				}
			}
			if r.Status == "blocked" {
				s.Blocked++
			}
		}
		s.Health, s.Reasons = insight.Health(records, today)
		next := insight.NextMilestone(records, today)
		s.NextTitle, s.NextDue = next.Title, insight.Date(next)
		out = append(out, s)
	}
	return out, nil
}

func (d *DB) UsageByScope(ctx context.Context, since string) ([]core.Usage, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT scope,count(*),sum(input_tokens),sum(cache_read_tokens),sum(output_tokens),sum(cost_usd)
		FROM turns WHERE created_at>=? AND status!='running' GROUP BY scope ORDER BY scope`, since)
	return collect(rows, err, func(row scanner) (u core.Usage, err error) {
		err = row.Scan(&u.Scope, &u.Turns, &u.InputTokens, &u.CacheRead, &u.OutputTokens, &u.CostUSD)
		return
	})
}
