package store

import (
	"context"
	"time"

	"projectmanager/internal/core"
)

func (d *DB) ReportSections(ctx context.Context, projectID int64, today, since string) (core.ReportSections, error) {
	var report core.ReportSections
	first, err := time.ParseInLocation(time.DateOnly, since, time.Local)
	if err != nil {
		return report, invalid("invalid report start date")
	}
	last, err := time.ParseInLocation(time.DateOnly, today, time.Local)
	if err != nil {
		return report, invalid("invalid report end date")
	}
	period := []any{stamp(first), stamp(last.AddDate(0, 0, 1))}
	open := "NOT (" + closedSQL + ")"
	err = d.db.QueryRowContext(ctx, `SELECT
		count(*) FILTER (WHERE `+open+`), count(*) FILTER (WHERE status='blocked')
		FROM records WHERE project_id=? AND kind='task'`, projectID).Scan(&report.OpenTasks, &report.BlockedTasks)
	if err != nil {
		return report, err
	}
	order := " ORDER BY kind='milestone', kind='dependency', due='', due, id"
	sections := []struct {
		out          *[]core.Record
		where, order string
		args         []any
	}{
		{&report.Completed, "kind IN ('task','milestone') AND status='done' AND closed_at>=? AND closed_at<?", order, period},
		{&report.Overdue, "kind IN ('task','milestone') AND " + open + " AND due!='' AND due<?", order, []any{today}},
		{&report.Blocked, "kind IN ('task','dependency') AND status='blocked'", order, nil},
		{&report.Risks, "kind='risk' AND " + open, " ORDER BY probability*impact DESC, due='', due, id", nil},
		{&report.Issues, "kind='issue' AND " + open, order, nil},
		{&report.Decisions, "kind='decision' AND (status='proposed' OR (updated_at>=? AND updated_at<?))", order, period},
		{&report.Milestones, "kind='milestone' AND " + open, order + " LIMIT 5", nil},
	}
	for _, section := range sections {
		rows, err := d.db.QueryContext(ctx, "SELECT "+recordCols+" FROM records WHERE project_id=? AND "+section.where+section.order,
			append([]any{projectID}, section.args...)...)
		*section.out, err = collect(rows, err, scanRecord)
		if err != nil {
			return report, err
		}
	}
	return report, nil
}
