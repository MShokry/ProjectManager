package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"projectmanager/internal/calc"
	"projectmanager/internal/core"
)

func encodeJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func optionalJSON[T any](v []T) any {
	if v == nil {
		return nil
	}
	return encodeJSON(v)
}

func validateCalendar(p core.Project) error {
	seen := map[int]bool{}
	for _, day := range p.Weekend {
		if day < 0 || day > 6 || seen[day] {
			return invalid("weekend must contain unique weekdays from 0 to 6")
		}
		seen[day] = true
	}
	if len(seen) == 7 {
		return invalid("at least one weekday must be a working day")
	}
	for _, date := range p.Holidays {
		if !validDate(date) {
			return invalid("holidays must be YYYY-MM-DD dates")
		}
	}
	return nil
}

func recordRef(ref string) (int64, bool) {
	tail, ok := strings.CutPrefix(ref, "r:")
	id, err := strconv.ParseInt(tail, 10, 64)
	return id, ok && err == nil && id > 0
}

func validateRule(rule *core.DateRule) error {
	if rule == nil {
		return nil
	}
	if rule.After == "" || rule.N < 0 || rule.N > 36600 || !slices.Contains([]string{"calendar", "business", "week", "month"}, rule.Unit) ||
		(rule.Dir != "after" && rule.Dir != "before") {
		return invalid("date rule requires a base, a valid offset, unit and direction")
	}
	return nil
}

func validateDetails(r *core.Record) error {
	dates := []struct{ name, value string }{{"baseline", r.Baseline}, {"done_on", r.DoneOn}, {"invoiced_on", r.InvoicedOn}, {"signed_on", r.SignedOn}, {"reviewed_on", r.ReviewedOn}}
	for _, date := range dates {
		if date.value != "" && !validDate(date.value) {
			return invalid(date.name + " must be YYYY-MM-DD")
		}
	}
	if r.Amount != "" && !calc.IsDecimal(r.Amount) {
		return invalid("amount must be decimal text, for example 18400000.00")
	}
	if r.Side != "" && !slices.Contains([]string{"us", "them", "other"}, r.Side) {
		return invalid("side must be us, them or other")
	}
	if r.Direction != "" && r.Direction != "in" && r.Direction != "out" {
		return invalid("direction must be in or out")
	}
	if r.NoticeDays < 0 {
		return invalid("notice_days cannot be negative")
	}
	if r.DoneOn != "" && !core.IsClosed(r.Kind, r.Status) {
		return invalid("done_on requires a closed status")
	}
	for _, field := range []string{r.Title, r.Owner, r.Clause, r.Currency, r.Value, r.Unit, r.TermKey, r.Response, r.BaselineSource} {
		if utf8.RuneCountInString(field) > 1000 {
			return invalid("record field is longer than 1000 characters")
		}
	}
	if r.DateRule != nil && r.DateRule.After == "" && r.DateRule.Unit == "" && r.DateRule.Dir == "" && r.DateRule.N == 0 {
		r.DateRule = nil
	}
	if err := validateRule(r.DateRule); err != nil {
		return err
	}
	if r.Repeat != nil {
		switch r.Repeat.Mode {
		case "", "none":
			r.Repeat = nil
		case "weekly":
		case "monthly_day":
			if r.Repeat.Day < 1 || r.Repeat.Day > 31 {
				return invalid("monthly repeat day must be 1 to 31")
			}
		case "monthly_last_weekday":
			if r.Repeat.Weekday < 0 || r.Repeat.Weekday > 6 {
				return invalid("repeat weekday must be 0 to 6")
			}
		default:
			return invalid("unknown repeat mode")
		}
		if r.Repeat != nil && r.Kind != "obligation" {
			return invalid("only obligations can repeat")
		}
	}
	return nil
}

func dateKind(kind string) bool {
	return slices.Contains([]string{"milestone", "deliverable", "obligation", "payment"}, kind)
}

func baselineChange(ctx context.Context, tx *sql.Tx, old core.Record, r *core.Record, p core.RecordPatch) error {
	if !dateKind(r.Kind) {
		return nil
	}
	// The first approved date becomes the contract date: for a record that
	// already had one, that is the old date, not the new forecast.
	if old.Baseline == "" && r.Baseline == "" && r.DateRule == nil {
		r.Baseline = firstDate(old.Due, r.Due)
	}
	if old.Baseline == "" || old.Baseline == r.Baseline {
		return nil
	}
	if p.BaselineSource == nil || *p.BaselineSource == "" {
		return invalid("changing a baseline requires an accepted change or amendment reference")
	}
	ref := *p.BaselineSource
	if id, ok := recordRef(ref); ok {
		change, err := getRecord(ctx, tx, r.ProjectID, id)
		if err == nil && change.Kind == "change" && (change.Status == "accepted" || change.Status == "implemented") {
			return nil
		}
	} else if tail, ok := strings.CutPrefix(ref, "c:"); ok {
		id, err := strconv.ParseInt(tail, 10, 64)
		if err == nil {
			var typ string
			err = tx.QueryRowContext(ctx, `SELECT coalesce(nullif(d.type_override,''),d.type) FROM chunks c JOIN documents d ON d.id=c.document_id WHERE c.id=? AND c.project_id=? AND d.status IN ('ready','needs_ocr')`, id, r.ProjectID).Scan(&typ)
			if err == nil && typ == "amendment" {
				return nil
			}
		}
	}
	return invalid("baseline_source must refer to an accepted change record or amendment clause")
}

func writeHistory(ctx context.Context, tx *sql.Tx, before, after core.Record, source string) error {
	changes := []struct{ field, old, new string }{
		{"due", before.Due, after.Due}, {"baseline", before.Baseline, after.Baseline}, {"status", before.Status, after.Status},
		{"amount", before.Amount, after.Amount}, {"owner", before.Owner, after.Owner},
	}
	for _, ch := range changes {
		if ch.old == ch.new {
			continue
		}
		why := source
		if ch.field == "baseline" && after.BaselineSource != "" && (source == "user" || strings.HasPrefix(source, "proposal:")) {
			why = after.BaselineSource
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO record_history(record_id,field,old,new,changed_at,source) VALUES(?,?,?,?,?,?)",
			after.ID, ch.field, ch.old, ch.new, after.UpdatedAt, why); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) RecordHistory(ctx context.Context, projectID, id int64) ([]core.HistoryEntry, error) {
	if err := checkProject(ctx, d.db, projectID); err != nil {
		return nil, err
	}
	if id != 0 {
		if _, err := d.Record(ctx, projectID, id); err != nil {
			return nil, err
		}
	}
	rows, err := d.db.QueryContext(ctx, `SELECT h.record_id,h.field,h.old,h.new,h.changed_at,h.source
 FROM record_history h JOIN records r ON r.id=h.record_id WHERE r.project_id=? AND (?=0 OR r.id=?) ORDER BY h.id`, projectID, id, id)
	return collect(rows, err, func(s scanner) (h core.HistoryEntry, err error) {
		err = s.Scan(&h.RecordID, &h.Field, &h.Old, &h.New, &h.ChangedAt, &h.Source)
		return
	})
}

func nextObligation(ctx context.Context, tx *sql.Tx, old, r core.Record) error {
	if old.ID == 0 || r.Repeat == nil || core.IsClosed(old.Kind, old.Status) || !core.IsClosed(r.Kind, r.Status) {
		return nil
	}
	// Closing, reopening and closing again must not add a second copy.
	var made bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM record_history WHERE source=?)", fmt.Sprintf("repeat:r:%d", old.ID)).Scan(&made); err != nil || made {
		return err
	}
	// Step from the contract date: a late forecast must not skip a period.
	start := firstDate(r.Baseline, r.Due, r.DoneOn)
	if start == "" {
		return invalid("a repeating obligation needs a due, baseline or completion date before closing")
	}
	day, err := time.Parse(time.DateOnly, start)
	if err != nil {
		return err
	}
	switch r.Repeat.Mode {
	case "weekly":
		day = day.AddDate(0, 0, 7)
	case "monthly_day":
		first := day.AddDate(0, 0, 1-day.Day()).AddDate(0, 1, 0)
		day = first.AddDate(0, 0, min(first.AddDate(0, 1, -1).Day(), r.Repeat.Day)-1)
	case "monthly_last_weekday":
		last := day.AddDate(0, 0, 1-day.Day()).AddDate(0, 2, -1)
		day = last.AddDate(0, 0, -(int(last.Weekday())-r.Repeat.Weekday+7)%7)
	}
	if day.Year() > 9999 {
		return invalid("next obligation date is out of range")
	}
	r.ID, r.Status, r.DoneOn, r.ClosedAt, r.BaselineSource, r.DateRule, r.DueComputed = 0, "open", "", "", "", nil, false
	r.CreatedAt, r.UpdatedAt = now(), now()
	r.Due, r.Baseline = day.Format(time.DateOnly), day.Format(time.DateOnly)
	_, err = saveWithHistory(ctx, tx, core.Record{}, r, fmt.Sprintf("repeat:r:%d", old.ID))
	return err
}

// oneActiveTerm refuses a second active term of a key the app computes with,
// because only one of the two would be used.
func oneActiveTerm(ctx context.Context, tx *sql.Tx, old, r core.Record) error {
	key := knownTerm(r.TermKey)
	if r.Kind != "term" || r.Status != "active" || key == "" || old.ID != 0 && old.Status == r.Status && knownTerm(old.TermKey) == key {
		return nil
	}
	var id int64
	err := tx.QueryRowContext(ctx, "SELECT id FROM records WHERE project_id=? AND id!=? AND kind='term' AND status='active' AND lower(trim(term_key))=? LIMIT 1", r.ProjectID, r.ID, key).Scan(&id)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: r:%d already is the active %s term; change it or mark it superseded first", core.ErrConflict, id, key)
}

func saveWithHistory(ctx context.Context, tx *sql.Tx, old, r core.Record, source string) (core.Record, error) {
	if err := oneActiveTerm(ctx, tx, old, r); err != nil {
		return core.Record{}, err
	}
	r, err := saveRecord(ctx, tx, r)
	if err == nil {
		err = writeHistory(ctx, tx, old, r, source)
	}
	if err == nil {
		err = nextObligation(ctx, tx, old, r)
	}
	return r, err
}

func recordWarnings(r core.Record) []string {
	warnings := []string{}
	if r.Kind != "change" || r.SignedOn != "" {
		return warnings
	}
	var extra struct {
		WorkStarted bool `json:"work_started"`
	}
	_ = json.Unmarshal(r.Extra, &extra)
	if r.Status == "implemented" || extra.WorkStarted {
		warnings = append(warnings, "unsigned_change_work")
	}
	return warnings
}
