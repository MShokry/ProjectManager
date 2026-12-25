package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"time"

	"projectmanager/internal/core"
	"projectmanager/internal/textnorm"
)

const recordCols = "id,project_id,kind,title,body,status,owner,due,priority,probability,impact,extra,sources,created_at,updated_at,closed_at"

func scanRecord(row scanner) (r core.Record, err error) {
	var extra, sources string
	if err = missing(row.Scan(&r.ID, &r.ProjectID, &r.Kind, &r.Title, &r.Body, &r.Status, &r.Owner, &r.Due, &r.Priority,
		&r.Probability, &r.Impact, &extra, &sources, &r.CreatedAt, &r.UpdatedAt, &r.ClosedAt)); err != nil {
		return
	}
	r.Extra = json.RawMessage(extra)
	err = json.Unmarshal([]byte(sources), &r.Sources)
	if r.Sources == nil {
		r.Sources = []core.Source{}
	}
	return
}

func set[T any](dst *T, src *T) {
	if src != nil {
		*dst = *src
	}
}

func validDate(date string) bool {
	_, err := time.Parse(time.DateOnly, date)
	return err == nil
}

func patchRecord(r core.Record, p core.RecordPatch) (core.Record, error) {
	if r.ID != 0 && p.Kind != nil && *p.Kind != r.Kind {
		return core.Record{}, invalid("record kind cannot change")
	}
	set(&r.Kind, p.Kind)
	statuses := core.Statuses[r.Kind]
	if len(statuses) == 0 {
		return core.Record{}, invalid("unknown record kind")
	}
	if r.ID == 0 {
		r.Status = statuses[0]
		r.Extra = json.RawMessage("{}")
		r.CreatedAt = now()
	}
	set(&r.Title, p.Title)
	set(&r.Body, p.Body)
	set(&r.Status, p.Status)
	set(&r.Owner, p.Owner)
	set(&r.Due, p.Due)
	set(&r.Priority, p.Priority)
	set(&r.Probability, p.Probability)
	set(&r.Impact, p.Impact)
	set(&r.Sources, p.Sources)
	if p.Extra != nil {
		r.Extra = p.Extra
	}
	switch {
	case strings.TrimSpace(r.Title) == "":
		return core.Record{}, invalid("record title is required")
	case !slices.Contains(statuses, r.Status):
		return core.Record{}, invalid("invalid status for this record kind")
	case r.Due != "" && !validDate(r.Due):
		return core.Record{}, invalid("due date must be YYYY-MM-DD")
	case r.Priority != "" && r.Priority != "low" && r.Priority != "medium" && r.Priority != "high":
		return core.Record{}, invalid("unknown priority")
	case r.Probability < 0 || r.Probability > 5 || r.Impact < 0 || r.Impact > 5:
		return core.Record{}, invalid("probability and impact must be between 0 and 5")
	case !json.Valid(r.Extra):
		return core.Record{}, invalid("extra must be valid JSON")
	}
	if r.Sources == nil {
		r.Sources = []core.Source{}
	}
	r.UpdatedAt = now()
	if !core.ClosedStatuses[r.Status] {
		r.ClosedAt = ""
	} else if r.ClosedAt == "" {
		r.ClosedAt = r.UpdatedAt
	}
	return r, nil
}

func checkProject(ctx context.Context, q queryer, projectID int64) error {
	var id int64
	return missing(q.QueryRowContext(ctx, "SELECT id FROM projects WHERE id=?", projectID).Scan(&id))
}

func getRecord(ctx context.Context, q queryer, projectID, id int64) (core.Record, error) {
	return scanRecord(q.QueryRowContext(ctx, "SELECT "+recordCols+" FROM records WHERE project_id=? AND id=?", projectID, id))
}

func saveRecord(ctx context.Context, tx *sql.Tx, r core.Record) (core.Record, error) {
	sources, err := json.Marshal(r.Sources)
	if err != nil {
		return core.Record{}, err
	}
	args := []any{r.Title, r.Body, r.Status, r.Owner, r.Due, r.Priority, r.Probability, r.Impact, string(r.Extra), string(sources), r.UpdatedAt, r.ClosedAt}
	if r.ID == 0 {
		err = tx.QueryRowContext(ctx, `INSERT INTO records(title,body,status,owner,due,priority,probability,impact,extra,sources,updated_at,closed_at,project_id,kind,created_at)
			 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) RETURNING id`, append(args, r.ProjectID, r.Kind, r.CreatedAt)...).Scan(&r.ID)
	} else {
		err = affected(tx.ExecContext(ctx, `UPDATE records SET title=?,body=?,status=?,owner=?,due=?,priority=?,probability=?,impact=?,extra=?,sources=?,updated_at=?,closed_at=?
			WHERE project_id=? AND id=?`, append(args, r.ProjectID, r.ID)...))
	}
	return r, err
}

func (d *DB) CreateRecord(ctx context.Context, projectID int64, p core.RecordPatch) (core.Record, error) {
	var out core.Record
	err := d.write(ctx, func(tx *sql.Tx) error {
		if err := checkProject(ctx, tx, projectID); err != nil {
			return err
		}
		r, err := patchRecord(core.Record{ProjectID: projectID}, p)
		if err == nil {
			out, err = saveRecord(ctx, tx, r)
		}
		return err
	})
	return out, err
}

func (d *DB) UpdateRecord(ctx context.Context, projectID, id int64, p core.RecordPatch) (core.Record, error) {
	var out core.Record
	err := d.write(ctx, func(tx *sql.Tx) error {
		r, err := getRecord(ctx, tx, projectID, id)
		if err != nil {
			return err
		}
		r, err = patchRecord(r, p)
		if err == nil {
			out, err = saveRecord(ctx, tx, r)
		}
		return err
	})
	return out, err
}

func (d *DB) Record(ctx context.Context, projectID, id int64) (core.Record, error) {
	return getRecord(ctx, d.db, projectID, id)
}

func (d *DB) DeleteRecord(ctx context.Context, projectID, id int64) error {
	return affected(d.db.ExecContext(ctx, "DELETE FROM records WHERE project_id=? AND id=?", projectID, id))
}

var closedSQL = func() string {
	values := make([]string, 0, len(core.ClosedStatuses))
	for status := range core.ClosedStatuses {
		values = append(values, "'"+status+"'")
	}
	sort.Strings(values)
	return "status IN (" + strings.Join(values, ",") + ")"
}()

func (d *DB) Records(ctx context.Context, f core.RecordFilter) ([]core.Record, error) {
	if f.ProjectID != 0 {
		if err := checkProject(ctx, d.db, f.ProjectID); err != nil {
			return nil, err
		}
	}
	if f.Kind != "" && len(core.Statuses[f.Kind]) == 0 {
		return nil, invalid("unknown record kind")
	}
	if f.Status != "" && f.Status != "open" {
		valid := slices.Contains(core.Statuses[f.Kind], f.Status)
		if f.Kind == "" {
			for _, statuses := range core.Statuses {
				valid = valid || slices.Contains(statuses, f.Status)
			}
		}
		if !valid {
			return nil, invalid("unknown record status")
		}
	}
	if f.DueBefore != "" && !validDate(f.DueBefore) {
		return nil, invalid("due date must be YYYY-MM-DD")
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 200
	}
	limit = min(500, limit)
	q := "SELECT " + recordCols + " FROM records WHERE "
	var args []any
	if f.ProjectID != 0 {
		q += "project_id=?"
		args = append(args, f.ProjectID)
	} else {
		q += "project_id IN (SELECT id FROM projects WHERE NOT archived)"
	}
	if f.Kind != "" {
		q += " AND kind=?"
		args = append(args, f.Kind)
	}
	if f.Status == "open" {
		q += " AND NOT (" + closedSQL + ")"
	} else if f.Status != "" {
		q += " AND status=?"
		args = append(args, f.Status)
	}
	if f.DueBefore != "" {
		q += " AND due!='' AND due<=?"
		args = append(args, f.DueBefore)
	}
	q += " ORDER BY " + closedSQL + ", due='', due, id"
	rows, err := d.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.Record{}
	words := strings.Fields(textnorm.Normalize(f.Text))
	for len(out) < limit && rows.Next() {
		r, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		if f.Owner != "" && !strings.EqualFold(f.Owner, r.Owner) {
			continue
		}
		if len(words) > 0 {
			haystack := " " + textnorm.Normalize(r.Title+" "+r.Body) + " "
			if slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(haystack, " "+word+" ") }) {
				continue
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// VaultRecords returns every record in a project for the generated vault.
func (d *DB) VaultRecords(ctx context.Context, projectID int64) ([]core.Record, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT "+recordCols+" FROM records WHERE project_id=? ORDER BY id", projectID)
	return collect(rows, err, scanRecord)
}

const proposalCols = "id,project_id,action,record_id,fields,sources,reason,status,created_at,decided_at"

func scanProposal(row scanner) (p core.Proposal, err error) {
	var fields, sources string
	err = missing(row.Scan(&p.ID, &p.ProjectID, &p.Action, &p.RecordID, &fields, &sources, &p.Reason, &p.Status, &p.CreatedAt, &p.DecidedAt))
	if err != nil {
		return
	}
	if err = json.Unmarshal([]byte(fields), &p.Fields); err != nil {
		return
	}
	err = json.Unmarshal([]byte(sources), &p.Sources)
	if p.Sources == nil {
		p.Sources = []core.Source{}
	}
	return
}

func proposedRecord(ctx context.Context, tx *sql.Tx, p core.Proposal) (core.Record, error) {
	r := core.Record{ProjectID: p.ProjectID}
	switch p.Action {
	case "create":
		if p.RecordID != 0 {
			return core.Record{}, invalid("create proposal cannot specify a record id")
		}
		if err := checkProject(ctx, tx, p.ProjectID); err != nil {
			return core.Record{}, err
		}
	case "update":
		referenced, err := getRecord(ctx, tx, p.ProjectID, p.RecordID)
		if err != nil {
			return core.Record{}, err
		}
		r = referenced
	default:
		return core.Record{}, invalid("unknown proposal action")
	}
	return patchRecord(r, p.Fields)
}

func (d *DB) CreateProposal(ctx context.Context, p core.Proposal) (core.Proposal, error) {
	p.Status, p.CreatedAt, p.DecidedAt = "pending", now(), ""
	if p.Sources == nil {
		p.Sources = []core.Source{}
	}
	err := d.write(ctx, func(tx *sql.Tx) error {
		if _, err := proposedRecord(ctx, tx, p); err != nil {
			return err
		}
		fields, err := json.Marshal(p.Fields)
		if err != nil {
			return err
		}
		sources, err := json.Marshal(p.Sources)
		if err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `INSERT INTO proposals(project_id,action,record_id,fields,sources,reason,status,created_at)
			VALUES(?,?,?,?,?,?,?,?) RETURNING id`, p.ProjectID, p.Action, p.RecordID, string(fields), string(sources),
			p.Reason, p.Status, p.CreatedAt).Scan(&p.ID)
	})
	return p, err
}

func (d *DB) Proposals(ctx context.Context, projectID int64, status string) ([]core.Proposal, error) {
	if err := checkProject(ctx, d.db, projectID); err != nil {
		return nil, err
	}
	if status != "" && status != "pending" && status != "accepted" && status != "rejected" {
		return nil, invalid("unknown proposal status")
	}
	rows, err := d.db.QueryContext(ctx, "SELECT "+proposalCols+" FROM proposals WHERE project_id=? AND (?='' OR status=?) ORDER BY id DESC", projectID, status, status)
	return collect(rows, err, scanProposal)
}

func (d *DB) DecideProposal(ctx context.Context, projectID, id int64, accept bool) (core.Proposal, core.Record, error) {
	var proposal core.Proposal
	var record core.Record
	err := d.write(ctx, func(tx *sql.Tx) error {
		p, err := scanProposal(tx.QueryRowContext(ctx, "SELECT "+proposalCols+" FROM proposals WHERE project_id=? AND id=?", projectID, id))
		if err != nil {
			return err
		}
		if p.Status != "pending" {
			return core.ErrConflict
		}
		p.Status = "rejected"
		if accept {
			r, err := proposedRecord(ctx, tx, p)
			if err != nil {
				return err
			}
			if len(p.Sources) > 0 {
				for _, source := range p.Sources {
					if !slices.ContainsFunc(r.Sources, func(other core.Source) bool { return source.Ref == other.Ref }) {
						r.Sources = append(r.Sources, source)
					}
				}
			}
			record, err = saveRecord(ctx, tx, r)
			if err != nil {
				return err
			}
			p.Status, p.RecordID = "accepted", record.ID
		}
		p.DecidedAt = now()
		_, err = tx.ExecContext(ctx, "UPDATE proposals SET status=?,record_id=?,decided_at=? WHERE id=?", p.Status, p.RecordID, p.DecidedAt, p.ID)
		proposal = p
		return err
	})
	if err != nil {
		return core.Proposal{}, core.Record{}, err
	}
	return proposal, record, nil
}
