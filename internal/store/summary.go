package store

import (
	"context"
	"time"

	"projectmanager/internal/core"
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
		s := core.ProjectSummary{Project: p, Health: "green"}
		var overdueTasks, overdueMilestones, blockedTasks, atRisk int
		row := d.db.QueryRowContext(ctx, `WITH open AS (SELECT * FROM records WHERE project_id=?1 AND NOT (`+closedSQL+`)),
		  next AS (SELECT title,due FROM open WHERE kind='milestone' AND due!='' ORDER BY due,id LIMIT 1)
		  SELECT (SELECT count(*) FROM documents WHERE project_id=?1 AND status NOT IN ('missing','excluded')),
		    (SELECT count(*) FROM proposals WHERE project_id=?1 AND status='pending'),
		    count(*) FILTER (WHERE kind='task'),
		    count(*) FILTER (WHERE kind='task' AND due!='' AND due<?2),
		    count(*) FILTER (WHERE kind='milestone' AND due!='' AND due<?2),
		    count(*) FILTER (WHERE kind IN ('task','milestone') AND due BETWEEN ?2 AND ?3),
		    count(*) FILTER (WHERE status='blocked'),
		    count(*) FILTER (WHERE kind='task' AND status='blocked'),
		    count(*) FILTER (WHERE kind='risk' AND probability*impact>=12),
		    count(*) FILTER (WHERE kind='issue'),
		    count(*) FILTER (WHERE kind='milestone' AND status='at_risk'),
		    coalesce((SELECT title FROM next),''), coalesce((SELECT due FROM next),'')
		    FROM open`, p.ID, today, soon)
		if err := row.Scan(&s.Documents, &s.Pending, &s.OpenTasks, &overdueTasks, &overdueMilestones, &s.DueSoon, &s.Blocked, &blockedTasks,
			&s.HighRisks, &s.OpenIssues, &atRisk, &s.NextTitle, &s.NextDue); err != nil {
			return nil, err
		}
		s.OverdueTasks = overdueTasks
		s.Overdue = overdueTasks + overdueMilestones
		switch {
		case overdueMilestones > 0 || overdueTasks >= 3 || s.HighRisks > 0 && blockedTasks > 0:
			s.Health = "red"
		case s.Overdue > 0 || s.Blocked > 0 || atRisk > 0 || s.HighRisks > 0:
			s.Health = "amber"
		}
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
