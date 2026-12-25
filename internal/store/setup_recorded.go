package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"projectmanager/internal/calc"
	"projectmanager/internal/core"
	"projectmanager/internal/textnorm"
)

// recordedDecision marks a setup item that the project already holds as a
// record. It is never accepted again, so running setup twice adds nothing.
const recordedDecision = "recorded"

// markRecorded finds, for each pending item, a record of the same type made
// from the same clause of the same document. An equal title or term key is
// enough. An equal value alone counts only when the clause leaves one choice on
// both sides, so that two payments of one clause are never confused.
//
// An item found by its name that says something else is returned in changed,
// and one that could be several records in maybe; neither is marked.
func markRecorded(ctx context.Context, tx *sql.Tx, pid, run int64, items []core.SetupItem, sources map[string]core.SetupClause) (changed, maybe map[int64]core.Record, err error) {
	changed, maybe = map[int64]core.Record{}, map[int64]core.Record{}
	rows, err := tx.QueryContext(ctx, "SELECT "+recordCols+` FROM records WHERE project_id=? AND NOT EXISTS
		(SELECT 1 FROM record_history h WHERE h.record_id=records.id AND h.source=?) ORDER BY id`, pid, fmt.Sprintf("setup:%d", run))
	records, err := collect(rows, err, scanRecord)
	if err != nil || len(records) == 0 {
		return
	}
	// A record stands for one item key; other sources of that key may share it.
	claimed := map[int64]string{}
	for _, it := range items {
		claimed[it.RecordID] = it.Key
	}
	free := func(r core.Record, it core.SetupItem) bool { return claimed[r.ID] == "" || claimed[r.ID] == it.Key }
	sameClause := func(r core.Record, it core.SetupItem) bool {
		if r.Kind != setupKinds[it.Group] {
			return false
		}
		title := sources[it.Ref].Title
		return slices.ContainsFunc(r.Sources, func(s core.Source) bool { return s.DocTitle == title && s.Locator == it.Clause })
	}
	sameName := func(r core.Record, it core.SetupItem) bool {
		// A party is one record wherever the documents name it.
		if textnorm.Normalize(r.Title) == textnorm.Normalize(valueOf(it.Fields.Title)) && (it.Group == "parties" || sameClause(r, it)) {
			return true
		}
		key := valueOf(it.Fields.TermKey)
		return it.Group == "terms" && key != "" && r.TermKey == key && sameClause(r, it)
	}
	number := func(a, b string) bool {
		x, e1 := calc.Decimal(a)
		y, e2 := calc.Decimal(b)
		return e1 == nil && e2 == nil && x.Cmp(y) == 0
	}
	sameValue := func(r core.Record, it core.SetupItem) bool {
		if !sameClause(r, it) {
			return false
		}
		f := it.Fields
		var extra struct {
			Percent string `json:"percent"`
		}
		_ = json.Unmarshal(r.Extra, &extra)
		switch {
		case valueOf(f.Amount) != "" || r.Amount != "":
			return number(valueOf(f.Amount), r.Amount)
		case valueOf(f.Value) != "" || r.Value != "":
			return textnorm.Normalize(valueOf(f.Value)) == textnorm.Normalize(r.Value)
		case it.ComputedDate != "" && r.Baseline != "":
			return it.ComputedDate == r.Baseline
		}
		return true
	}
	take := func(i int, r core.Record) error {
		items[i].Decision, items[i].RecordID = recordedDecision, r.ID
		claimed[r.ID] = items[i].Key
		_, err := tx.ExecContext(ctx, "UPDATE setup_items SET decision=?,record_id=? WHERE id=?", recordedDecision, r.ID, items[i].ID)
		return err
	}
	pending := func(i int) bool { return items[i].Decision == "pending" }
	for i := range items {
		for _, r := range records {
			if pending(i) && free(r, items[i]) && sameName(r, items[i]) {
				if differs(r, items[i]) {
					changed[items[i].ID] = r
				} else if err = take(i, r); err != nil {
					return
				}
			}
		}
	}
	for i := range items {
		if !pending(i) || changed[items[i].ID].ID != 0 {
			continue
		}
		var match []core.Record
		for _, r := range records {
			if free(r, items[i]) && sameValue(r, items[i]) {
				match = append(match, r)
			}
		}
		others := slices.ContainsFunc(items, func(o core.SetupItem) bool {
			return o.ID != items[i].ID && o.Decision == "pending" && o.Key != items[i].Key && len(match) == 1 && sameValue(match[0], o)
		})
		if len(match) == 1 && !others {
			if err = take(i, match[0]); err != nil {
				return
			}
		} else if len(match) > 0 {
			maybe[items[i].ID] = match[0]
		}
	}
	return
}
