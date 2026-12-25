package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"projectmanager/internal/calc"
	"projectmanager/internal/core"
)

func ruleDate(rule *core.DateRule, base string, cal calc.Calendar) (string, error) {
	if rule == nil || base == "" {
		return "", nil
	}
	n := rule.N
	if rule.Dir == "before" {
		n = -n
	}
	return calc.Add(base, n, rule.Unit, cal)
}

func calendar(p core.Project) calc.Calendar {
	return calc.Calendar{Weekend: p.Weekend, Holidays: p.Holidays}
}

func validateLinks(records map[int64]core.Record) error {
	for _, r := range records {
		if r.Trigger != "" {
			id, ok := recordRef(r.Trigger)
			target := records[id]
			if !ok || target.Kind != "milestone" && target.Kind != "deliverable" {
				return invalid("trigger must refer to a milestone or deliverable in this project")
			}
		}
		if r.DateRule == nil {
			continue
		}
		after := r.DateRule.After
		if id, ok := recordRef(after); ok {
			if _, found := records[id]; !found {
				return invalid("date rule base record was not found in this project")
			}
		} else if !validDate(after) && (!strings.HasPrefix(after, "event:") || len(after) <= 6) {
			return invalid("date rule base must be a record ref, YYYY-MM-DD or event:name")
		}
	}
	return nil
}

type datePlan struct {
	preview core.DatePreview
	before  map[int64]core.Record
	after   map[int64]core.Record
	order   []int64
}

func planDates(ctx context.Context, tx *sql.Tx, old, updated core.Record, patch core.RecordPatch) (datePlan, error) {
	plan := datePlan{before: map[int64]core.Record{}, after: map[int64]core.Record{}}
	plan.preview.Moves = []core.DateMove{}
	project, err := scanProject(tx.QueryRowContext(ctx, "SELECT "+projectCols+" FROM projects WHERE id=?", updated.ProjectID))
	if err != nil {
		return plan, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+recordCols+" FROM records WHERE project_id=? ORDER BY id", updated.ProjectID)
	records, err := collect(rows, err, scanRecord)
	if err != nil {
		return plan, err
	}
	for _, r := range records {
		plan.before[r.ID], plan.after[r.ID] = r, r
		plan.order = append(plan.order, r.ID)
	}
	if old.ID == 0 {
		plan.order = append(plan.order, 0)
	}
	// A forecast that somebody gives is no longer the computed one.
	if old.ID == 0 || patch.Due != nil && *patch.Due != old.Due {
		updated.DueComputed = false
	}
	plan.after[updated.ID] = updated
	if err = validateLinks(plan.after); err != nil {
		return plan, err
	}
	marks := map[int64]int{}
	baselineProvisional := map[int64]bool{}
	var visit func(int64) error
	visit = func(id int64) error {
		if marks[id] == 1 {
			return invalid("date rules form a circle")
		}
		if marks[id] == 2 {
			return nil
		}
		marks[id] = 1
		r := plan.after[id]
		prior := plan.before[id]
		if rule := r.DateRule; rule != nil {
			base, prevBase := rule.After, ""
			linked, link := recordRef(rule.After)
			hasActual := validDate(base)
			var forecast, baseline, actual, prevForecast, prevBaseline, prevActual string
			if link {
				if err := visit(linked); err != nil {
					return err
				}
				from, was := plan.after[linked], plan.before[linked]
				actual, baseline, forecast = from.DoneOn, from.Baseline, from.Due
				prevActual, prevBaseline, prevForecast = was.DoneOn, was.Baseline, was.Due
				hasActual = actual != ""
				base = firstDate(actual, baseline)
				prevBase = firstDate(prevActual, prevBaseline)
			} else if !hasActual {
				base = ""
			}
			newRule := prior.DateRule == nil || *prior.DateRule != *rule
			baseChanged := newRule || link && (base != prevBase || actual != prevActual)
			forecastBase := firstDate(actual, forecast, baseline)
			prevForecastBase := firstDate(prevActual, prevForecast, prevBaseline)
			if !link {
				forecastBase = base
			}
			baselineProvisional[id] = !hasActual
			if baseChanged && !(id == updated.ID && patch.Baseline != nil) {
				next, e := ruleDate(rule, base, calendar(project))
				if e != nil {
					return e
				}
				// A new rule whose base is still unknown keeps the date the
				// record has; only a base that was taken away empties it.
				if next != "" || !newRule {
					r.Baseline = next
				}
			}
			// A new rule may not move a contract date on its own.
			if id == updated.ID && old.ID != 0 && newRule && patch.Baseline == nil && prior.Baseline != "" && r.Baseline != prior.Baseline {
				if e := baselineChange(ctx, tx, prior, &r, patch); e != nil {
					return e
				}
			}
			// A date a person or a document gave is never computed again.
			stated := prior.Due != "" && !prior.DueComputed
			if (newRule || link && forecastBase != prevForecastBase) && !stated && !(id == updated.ID && patch.Due != nil) && r.DoneOn == "" {
				next, e := ruleDate(rule, forecastBase, calendar(project))
				if e != nil {
					return e
				}
				// A rule still provides the effective date through baseline when they agree.
				if next == r.Baseline {
					next = ""
				}
				if next != "" || !newRule || r.DueComputed {
					r.Due, r.DueComputed = next, next != ""
				}
			}
		}
		plan.after[id] = r
		marks[id] = 2
		return nil
	}
	for _, id := range plan.order {
		if err := visit(id); err != nil {
			return plan, err
		}
	}
	for _, id := range plan.order {
		r, was := plan.after[id], plan.before[id]
		if id == 0 {
			continue
		}
		for _, change := range []struct{ field, old, new string }{{"baseline", was.Baseline, r.Baseline}, {"due", was.Due, r.Due}} {
			if change.old == change.new || id == updated.ID && (change.field == "baseline" && patch.Baseline != nil || change.field == "due" && patch.Due != nil) {
				continue
			}
			if id == updated.ID && r.DateRule == nil {
				continue
			}
			plan.preview.Moves = append(plan.preview.Moves, core.DateMove{RecordID: id, Title: r.Title, Field: change.field, Old: change.old, New: change.new, Provisional: baselineProvisional[id]})
		}
	}
	plan.preview.Token = fmt.Sprintf("%x", sha256.Sum256([]byte(encodeJSON([]any{old, patch, plan.preview.Moves}))))
	return plan, nil
}

func firstDate(dates ...string) string {
	for _, date := range dates {
		if date != "" {
			return date
		}
	}
	return ""
}

func applyPlan(ctx context.Context, tx *sql.Tx, plan datePlan, id int64, source string) (core.Record, error) {
	var out core.Record
	for _, other := range plan.order {
		r, old := plan.after[other], plan.before[other]
		if other != id && r.Baseline == old.Baseline && r.Due == old.Due {
			continue
		}
		r.UpdatedAt = now()
		why := source
		if other != id {
			why = fmt.Sprintf("date_rule:%s", r.DateRule.After)
		}
		saved, err := saveWithHistory(ctx, tx, old, r, why)
		if err != nil {
			return core.Record{}, err
		}
		if other == id {
			out = saved
		}
	}
	return out, nil
}

func prepareEdit(ctx context.Context, tx *sql.Tx, pid, id int64, p core.RecordPatch) (datePlan, error) {
	old, err := getRecord(ctx, tx, pid, id)
	if err != nil {
		return datePlan{}, err
	}
	if p.Status != nil && !core.IsClosed(old.Kind, *p.Status) && p.DoneOn == nil && old.DoneOn != "" {
		empty := ""
		p.DoneOn = &empty
	}
	r, err := patchRecord(old, p)
	if err != nil {
		return datePlan{}, err
	}
	if err = baselineChange(ctx, tx, old, &r, p); err != nil {
		return datePlan{}, err
	}
	return planDates(ctx, tx, old, r, p)
}

func (d *DB) PreviewRecordDates(ctx context.Context, pid, id int64, p core.RecordPatch) (core.DatePreview, error) {
	var preview core.DatePreview
	err := d.write(ctx, func(tx *sql.Tx) error {
		plan, err := prepareEdit(ctx, tx, pid, id, p)
		preview = plan.preview
		return err
	})
	return preview, err
}

func (d *DB) ApplyRecordDates(ctx context.Context, pid, id int64, p core.RecordPatch, token string) (core.Record, error) {
	var out core.Record
	err := d.write(ctx, func(tx *sql.Tx) error {
		plan, err := prepareEdit(ctx, tx, pid, id, p)
		if err != nil {
			return err
		}
		if token != "" && token != plan.preview.Token {
			return fmt.Errorf("%w: dates changed since preview; preview again", core.ErrConflict)
		}
		unconfirmed := func(m core.DateMove) bool { return m.RecordID != id || m.Field == "baseline" && m.Old != "" }
		if token == "" && slices.ContainsFunc(plan.preview.Moves, unconfirmed) {
			return fmt.Errorf("%w: preview and confirm the date changes", core.ErrConflict)
		}
		out, err = applyPlan(ctx, tx, plan, id, "user")
		return err
	})
	return out, err
}
