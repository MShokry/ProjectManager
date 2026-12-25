package store

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"projectmanager/internal/core"
	"projectmanager/internal/insight"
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
	order := " ORDER BY kind='milestone', kind='dependency', " + effectiveDue + "='', " + effectiveDue + ", id"
	completed := "((kind IN ('task','milestone') AND status='done') OR (kind='payment' AND status='paid') OR (kind='obligation' AND status='met') OR (kind='deliverable' AND status='approved'))"
	sections := []struct {
		out          *[]core.Record
		where, order string
		args         []any
	}{
		{&report.Completed, completed + " AND done_on>=? AND done_on<=?", order, []any{since, today}},
		{&report.CompletedUnknown, completed + " AND done_on=''", order, nil},
		{&report.Overdue, "kind IN ('task','milestone','obligation','deliverable') AND " + open + " AND (" + effectiveDue + "!='' AND " + effectiveDue + "<? OR kind='obligation' AND baseline!='' AND baseline<?)", order, []any{today, today}},
		{&report.Blocked, "kind IN ('task','dependency') AND status='blocked'", order, nil},
		{&report.Risks, "kind='risk' AND " + open, " ORDER BY probability*impact DESC, due='', due, id", nil},
		{&report.Issues, "kind='issue' AND " + open, order, nil},
		{&report.Decisions, "kind='decision' AND (status='proposed' OR (updated_at>=? AND updated_at<?))", order, period},
		{&report.Milestones, "kind='milestone' AND " + open + " AND (" + effectiveDue + "='' OR " + effectiveDue + ">=?)", order + " LIMIT 5", []any{today}},
	}
	for _, section := range sections {
		rows, err := d.db.QueryContext(ctx, "SELECT "+recordCols+" FROM records WHERE project_id=? AND "+section.where+section.order,
			append([]any{projectID}, section.args...)...)
		*section.out, err = collect(rows, err, scanRecord)
		if err != nil {
			return report, err
		}
	}
	// Payments are late by the same rule as on every other screen.
	records, err := d.VaultRecords(ctx, projectID)
	if err != nil {
		return report, err
	}
	dates := insight.Dates(records)
	for _, r := range records {
		if due, expected := dates(r); r.Kind == "payment" && !core.IsClosed(r.Kind, r.Status) && !expected && due != "" && due < today {
			r.Due = due
			report.Overdue = append(report.Overdue, r)
		}
	}
	slices.SortStableFunc(report.Overdue, func(a, b core.Record) int {
		rank := func(r core.Record) int {
			if r.Kind == "milestone" {
				return 1
			}
			return 0
		}
		return cmp.Or(rank(a)-rank(b), strings.Compare(insight.Date(a), insight.Date(b)), int(a.ID-b.ID))
	})
	return report, nil
}
