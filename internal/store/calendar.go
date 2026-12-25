package store

// A change of weekend or holidays moves the dates that were counted in business
// days. The user sees the moves before they are saved.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"

	"projectmanager/internal/core"
)

// planCalendar computes again the dates that the old calendar gave. A date that
// somebody typed, or a document stated, stays.
func planCalendar(ctx context.Context, tx *sql.Tx, before, after core.Project) (datePlan, error) {
	plan := datePlan{before: map[int64]core.Record{}, after: map[int64]core.Record{}}
	plan.preview.Moves = []core.DateMove{}
	rows, err := tx.QueryContext(ctx, "SELECT "+recordCols+" FROM records WHERE project_id=? ORDER BY id", after.ID)
	records, err := collect(rows, err, scanRecord)
	if err != nil {
		return plan, err
	}
	for _, r := range records {
		plan.before[r.ID], plan.after[r.ID] = r, r
		plan.order = append(plan.order, r.ID)
	}
	marks := map[int64]bool{}
	var visit func(int64) error
	visit = func(id int64) error {
		r, was := plan.after[id], plan.before[id]
		rule := r.DateRule
		if marks[id] || rule == nil {
			return nil
		}
		marks[id] = true
		var base, wasBase, forecast, wasForecast string
		if linked, ok := recordRef(rule.After); ok {
			if err := visit(linked); err != nil {
				return err
			}
			from, old := plan.after[linked], plan.before[linked]
			base, wasBase = firstDate(from.DoneOn, from.Baseline), firstDate(old.DoneOn, old.Baseline)
			forecast, wasForecast = firstDate(from.DoneOn, from.Due, from.Baseline), firstDate(old.DoneOn, old.Due, old.Baseline)
		} else if validDate(rule.After) {
			base, wasBase, forecast, wasForecast = rule.After, rule.After, rule.After, rule.After
		}
		computed, err := ruleDate(rule, wasBase, calendar(before))
		if err != nil {
			return err
		}
		next, err := ruleDate(rule, base, calendar(after))
		if err != nil {
			return err
		}
		if was.Baseline != "" && was.Baseline == computed && next != "" {
			r.Baseline = next
		}
		later, err := ruleDate(rule, forecast, calendar(after))
		if err != nil {
			return err
		}
		if r.DoneOn == "" && (was.DueComputed || was.Due == "" && forecast != wasForecast) {
			if later == r.Baseline {
				later = ""
			}
			r.Due, r.DueComputed = later, later != ""
		}
		plan.after[id] = r
		return nil
	}
	for _, id := range plan.order {
		if err := visit(id); err != nil {
			return plan, err
		}
	}
	for _, id := range plan.order {
		r, was := plan.after[id], plan.before[id]
		for _, change := range []struct{ field, old, new string }{{"baseline", was.Baseline, r.Baseline}, {"due", was.Due, r.Due}} {
			if change.old != change.new {
				plan.preview.Moves = append(plan.preview.Moves, core.DateMove{RecordID: id, Title: r.Title, Field: change.field, Old: change.old, New: change.new})
			}
		}
	}
	plan.preview.Token = fmt.Sprintf("%x", sha256.Sum256([]byte(encodeJSON([]any{after.Weekend, after.Holidays, plan.preview.Moves}))))
	return plan, nil
}

// calendarPlan fills the calendar fields p leaves out and plans the moves.
func calendarPlan(ctx context.Context, tx *sql.Tx, p core.Project) (core.Project, datePlan, error) {
	old, err := scanProject(tx.QueryRowContext(ctx, "SELECT "+projectCols+" FROM projects WHERE id=?", p.ID))
	if err != nil {
		return p, datePlan{}, err
	}
	if p.Weekend == nil {
		p.Weekend = old.Weekend
	}
	if p.Holidays == nil {
		p.Holidays = old.Holidays
	}
	if err := projectFields(p); err != nil {
		return p, datePlan{}, err
	}
	plan := datePlan{preview: core.DatePreview{Moves: []core.DateMove{}}}
	if encodeJSON([]any{old.Weekend, old.Holidays}) != encodeJSON([]any{p.Weekend, p.Holidays}) {
		plan, err = planCalendar(ctx, tx, old, p)
	}
	return p, plan, err
}

func (d *DB) PreviewCalendar(ctx context.Context, p core.Project) (core.DatePreview, error) {
	var preview core.DatePreview
	err := d.write(ctx, func(tx *sql.Tx) error {
		_, plan, err := calendarPlan(ctx, tx, p)
		preview = plan.preview
		return err
	})
	return preview, err
}

// ApplyCalendar saves the project and, in the same transaction, the dates that
// its calendar moves. Moves need the token of their preview.
func (d *DB) ApplyCalendar(ctx context.Context, p core.Project, token string) (core.Project, error) {
	var out core.Project
	err := d.write(ctx, func(tx *sql.Tx) error {
		p, plan, err := calendarPlan(ctx, tx, p)
		if err != nil {
			return err
		}
		if len(plan.preview.Moves) > 0 && token != plan.preview.Token {
			return fmt.Errorf("%w: this calendar moves %d dates; preview them and confirm", core.ErrConflict, len(plan.preview.Moves))
		}
		out, err = scanProject(tx.QueryRowContext(ctx, `UPDATE projects SET name=?,description=?,status=?,archived=?,updated_at=?,our_party=?,currency=?,weekend=?,holidays=? WHERE id=? RETURNING `+projectCols,
			p.Name, p.Description, p.Status, p.Archived, now(), p.OurParty, p.Currency, encodeJSON(p.Weekend), encodeJSON(p.Holidays), p.ID))
		if err != nil {
			return err
		}
		for _, move := range plan.preview.Moves {
			r, old := plan.after[move.RecordID], plan.before[move.RecordID]
			if move.Field == "due" && r.Baseline != old.Baseline {
				continue // saved with its baseline
			}
			r.UpdatedAt = now()
			if _, err := saveWithHistory(ctx, tx, old, r, "calendar"); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}
