package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"projectmanager/internal/clock"
	"strings"

	"projectmanager/internal/core"
)

func (d *DB) ActiveSession(ctx context.Context, scope int64) (s core.Session, err error) {
	err = missing(d.db.QueryRowContext(ctx, `SELECT id,scope,model,prompt_version,turns,context_tokens,cost_total,created_at,history_id
		FROM sessions WHERE scope=? AND active=1`, scope).Scan(&s.ID, &s.Scope, &s.Model, &s.PromptVersion, &s.Turns, &s.ContextTokens, &s.CostTotal, &s.CreatedAt, &s.HistoryID))
	return
}

func (d *DB) StartSession(ctx context.Context, s core.Session) error {
	return d.write(ctx, func(tx *sql.Tx) error { return startSession(ctx, tx, s) })
}

func (d *DB) ReplaceTurnSession(ctx context.Context, t core.Turn, s core.Session) error {
	if s.Scope != t.Scope {
		return core.ErrInvalid
	}
	return d.write(ctx, func(tx *sql.Tx) error {
		if err := startSession(ctx, tx, s); err != nil {
			return err
		}
		return affected(tx.ExecContext(ctx, `UPDATE turns SET session_id=?
			WHERE id=? AND scope=? AND session_id=? AND status='running'`, s.ID, t.ID, t.Scope, t.SessionID))
	})
}

func startSession(ctx context.Context, tx *sql.Tx, s core.Session) error {
	if s.ID == "" {
		return invalid("session id is required")
	}
	if s.HistoryID == "" {
		s.HistoryID = s.ID
	}
	if s.CreatedAt == "" {
		s.CreatedAt = now()
	}
	if s.Scope != 0 {
		if err := checkProject(ctx, tx, s.Scope); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE sessions SET active=0 WHERE scope=? AND active=1", s.Scope); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO sessions(id,scope,model,prompt_version,turns,context_tokens,cost_total,created_at,history_id)
			VALUES(?,?,?,?,?,?,?,?,?)`, s.ID, s.Scope, s.Model, s.PromptVersion, s.Turns, s.ContextTokens, s.CostTotal, s.CreatedAt, s.HistoryID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO retrievals(session_id,turn_id,project_id,ref,text,created_at) VALUES(?, '', ?, 'k:today', ?, ?)", s.ID, s.Scope, "Today = "+clock.Today(), now())
	return err
}

func (d *DB) CreateTurn(ctx context.Context, t core.Turn) error {
	if t.ID == "" {
		return invalid("turn id is required")
	}
	if t.CreatedAt == "" {
		t.CreatedAt = now()
	}
	return affected(d.db.ExecContext(ctx, `INSERT INTO turns(id,session_id,scope,question,status,created_at)
		SELECT ?,id,scope,?,'running',? FROM sessions WHERE id=? AND scope=?`, t.ID, t.Question, t.CreatedAt, t.SessionID, t.Scope))
}

func (d *DB) FinishTurn(ctx context.Context, t core.Turn, contextTokens int, costTotal float64) error {
	switch t.Status {
	case "grounded", "partial", "not_found", "refused", "error", "cancelled":
	default:
		return invalid("invalid terminal turn status")
	}
	if t.FinishedAt == "" {
		t.FinishedAt = now()
	}
	if t.Citations == nil {
		t.Citations = []core.Citation{}
	}
	citations, err := json.Marshal(t.Citations)
	if err != nil {
		return err
	}
	return d.write(ctx, func(tx *sql.Tx) error {
		var status string
		if err := missing(tx.QueryRowContext(ctx, "SELECT status FROM turns WHERE id=? AND session_id=? AND scope=?", t.ID, t.SessionID, t.Scope).Scan(&status)); err != nil {
			return err
		}
		if status != "running" {
			return core.ErrConflict
		}
		_, err := tx.ExecContext(ctx, `UPDATE turns SET answer=?,raw_answer=?,status=?,citations=?,removed=?,error=?,input_tokens=?,
			cache_read_tokens=?,output_tokens=?,cost_usd=?,finished_at=? WHERE id=?`,
			t.Answer, t.RawAnswer, t.Status, string(citations), t.Removed, t.Error, t.InputTokens, t.CacheReadTokens, t.OutputTokens, t.CostUSD, t.FinishedAt, t.ID)
		if err != nil {
			return err
		}
		return affected(tx.ExecContext(ctx, "UPDATE sessions SET turns=turns+1, context_tokens=?, cost_total=? WHERE id=?",
			contextTokens, costTotal, t.SessionID))
	})
}

const turnCols = "id,session_id,scope,question,answer,raw_answer,status,citations,removed,error,input_tokens,cache_read_tokens,output_tokens,cost_usd,created_at,finished_at"

func scanTurn(row scanner) (t core.Turn, err error) {
	var citations string
	if err = missing(row.Scan(&t.ID, &t.SessionID, &t.Scope, &t.Question, &t.Answer, &t.RawAnswer, &t.Status, &citations, &t.Removed, &t.Error,
		&t.InputTokens, &t.CacheReadTokens, &t.OutputTokens, &t.CostUSD, &t.CreatedAt, &t.FinishedAt)); err != nil {
		return
	}
	err = json.Unmarshal([]byte(citations), &t.Citations)
	if t.Citations == nil {
		t.Citations = []core.Citation{}
	}
	return
}

func (d *DB) Turn(ctx context.Context, id string) (core.Turn, error) {
	return scanTurn(d.db.QueryRowContext(ctx, "SELECT "+turnCols+" FROM turns WHERE id=?", id))
}

func (d *DB) Turns(ctx context.Context, scope int64, limit int) ([]core.Turn, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.db.QueryContext(ctx, "SELECT "+turnCols+" FROM turns WHERE rowid IN (SELECT rowid FROM turns WHERE scope=? ORDER BY created_at DESC,rowid DESC LIMIT ?) ORDER BY created_at,rowid", scope, limit)
	return collect(rows, err, scanTurn)
}

func (d *DB) SessionHistory(ctx context.Context, scope int64, historyID string, limit int) ([]core.Turn, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT "+turnCols+` FROM turns WHERE rowid IN (
		SELECT t.rowid FROM turns t JOIN sessions s ON s.id=t.session_id
		WHERE t.scope=? AND s.history_id=? AND t.status IN ('grounded','partial','not_found','refused')
		ORDER BY t.created_at DESC,t.rowid DESC LIMIT ?) ORDER BY created_at,rowid`, scope, historyID, limit)
	return collect(rows, err, scanTurn)
}

func (d *DB) AbortRunningTurns(ctx context.Context) error {
	_, err := d.db.ExecContext(ctx, "UPDATE turns SET status='error',error='Interrupted by application restart',finished_at=? WHERE status='running'", now())
	return err
}

func (d *DB) LogRetrievals(ctx context.Context, rs []core.Retrieval) error {
	if len(rs) == 0 {
		return nil
	}
	return d.write(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, "INSERT INTO retrievals(session_id,turn_id,project_id,ref,text,created_at) VALUES(?,?,?,?,?,?)")
		if err != nil {
			return err
		}
		defer stmt.Close()
		at := now()
		for _, r := range rs {
			if _, err := stmt.ExecContext(ctx, r.SessionID, r.TurnID, r.ProjectID, r.Ref, r.Text, at); err != nil {
				return err
			}
		}
		return nil
	})
}

func (d *DB) Retrieved(ctx context.Context, sessionID string) (map[string]string, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT ref,text FROM retrievals WHERE session_id=? GROUP BY ref,text ORDER BY min(id)", sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	texts := make(map[string][]string)
	for rows.Next() {
		var ref, text string
		if err := rows.Scan(&ref, &text); err != nil {
			return nil, err
		}
		texts[ref] = append(texts[ref], text)
	}
	result := make(map[string]string, len(texts))
	for ref, parts := range texts {
		if ref == "k:today" {
			// A session can live for days: only the newest date is today.
			parts = parts[len(parts)-1:]
		}
		result[ref] = strings.Join(parts, "\n")
	}
	return result, rows.Err()
}

func (d *DB) SaveCalculation(ctx context.Context, r core.Retrieval) (ref string, err error) {
	err = d.write(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(CAST(substr(ref,3) AS INTEGER)),0)+1 FROM retrievals WHERE session_id=? AND ref GLOB 'k:[0-9]*'`, r.SessionID).Scan(&n); err != nil {
			return err
		}
		ref = fmt.Sprintf("k:%d", n)
		_, err := tx.ExecContext(ctx, "INSERT INTO retrievals(session_id,turn_id,project_id,ref,text,created_at) VALUES(?,?,?,?,?,?)", r.SessionID, r.TurnID, r.ProjectID, ref, r.Text, now())
		return err
	})
	return
}
