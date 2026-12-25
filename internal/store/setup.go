package store

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"projectmanager/internal/calc"
	"projectmanager/internal/core"
	"projectmanager/internal/docmeta"
	"projectmanager/internal/textnorm"
)

const (
	setupBatchLimit    = 24000
	setupBatches       = 4
	defaultSetupBudget = 1.00
)

// Whole words only: الموقع (the site) is not وقع (signed).
var signatureWords = []string{"signed", "executed", "signature", "توقيع", "وقع", "وقعت"}
var unsigned = regexp.MustCompile(`(?i)\b(?:draft|unsigned|not signed|to be signed|will be signed)\b|مسودة|مسوده|غير موقع|لم يوقع`)
var emptySignature = regexp.MustCompile(`(?im)(?:signature date|date of signature|تاريخ التوقيع)\s*[:：]\s*(?:[_\.\-]+|\[\s*\])?\s*$`)

func setupSigned(doc core.Document, chunks []core.Chunk) bool {
	var b strings.Builder
	b.WriteString(doc.Title + "\n")
	for _, c := range chunks {
		b.WriteString(c.Heading + "\n" + c.Body + "\n")
	}
	// The signature block is at the start or at the end of a document.
	text := b.String()
	if all := []rune(text); len(all) > 36000 {
		text = string(all[:28000]) + "\n" + string(all[len(all)-8000:])
	}
	front := []rune(text)
	if unsigned.MatchString(string(front[:min(600, len(front))])) || emptySignature.MatchString(text) {
		return false
	}
	for line := range strings.SplitSeq(text, "\n") {
		if docmeta.Score(line, signatureWords) > 0 && !unsigned.MatchString(line) && docmeta.Date(line) != "" {
			return true
		}
	}
	return false
}

var clauseTerms = []string{"party", "client", "contractor", "representative", "price", "damages", "payment", "invoice", "warranty", "notice", "extension", "termination", "scope", "exclusions", "milestone", "completion", "deliverable", "obligation", "duty", "assumption", "business days", "calendar days", "طرف", "العميل", "المقاول", "ممثل", "السعر", "غرامة", "دفع", "فاتورة", "ضمان", "إخطار", "تمديد", "إنهاء", "استثناء", "موعد", "التسليم", "التزام", "افتراض"}

func clauseRank(c core.SetupClause) int {
	score := 2*docmeta.Score(c.Heading, clauseTerms) + docmeta.Score(c.Text, clauseTerms)
	if docmeta.Date(c.Text) != "" {
		score += 2
	}
	if strings.ContainsAny(c.Text, "%٪") {
		score += 2
	}
	if len(calc.Numbers(c.Text)) > 1 {
		score++
	}
	if c.Type == "amendment" {
		score += 4
	}
	if c.Number == "intro" {
		score += 2
	}
	return score
}

type setupReader interface {
	queryer
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func loadSetupClauses(ctx context.Context, q setupReader, pid int64, ids []int64) ([]core.SetupClause, bool, error) {
	if len(ids) == 0 || len(ids) > 100 {
		return nil, false, invalid("choose 1 to 100 distinct indexed documents")
	}
	seen := map[int64]bool{}
	all := []core.SetupClause{}
	looksUnsigned := false
	for _, id := range ids {
		if seen[id] {
			return nil, false, invalid("a setup document was selected more than once")
		}
		seen[id] = true
		doc, err := scanDocument(q.QueryRowContext(ctx, "SELECT "+documentCols+" FROM documents WHERE project_id=? AND id=?", pid, id))
		if err != nil {
			return nil, false, err
		}
		if doc.Status != "ready" && doc.Status != "needs_ocr" {
			return nil, false, invalid("wait for the selected documents to finish indexing")
		}
		rows, err := q.QueryContext(ctx, "SELECT "+chunkCols+" FROM chunks c JOIN documents d ON d.id=c.document_id WHERE c.document_id=? ORDER BY c.ord", id)
		chunks, err := collect(rows, err, scanChunk)
		if err != nil {
			return nil, false, err
		}
		if len(chunks) == 0 {
			return nil, false, invalid("a selected document has no indexed text")
		}
		signed := setupSigned(doc, chunks)
		if doc.Type == "contract" && !signed || doc.Type == "unknown" && len(ids) == 1 && !signed {
			looksUnsigned = true
		}
		var clause core.SetupClause
		flush := func() {
			if clause.Ref != "" {
				clause.Chars = clauseSize(clause)
				all = append(all, clause)
				clause = core.SetupClause{}
			}
		}
		for _, ch := range chunks {
			number := ch.Clause
			if number == "" {
				number = "intro"
			}
			if clause.Ref != "" && (number != clause.Number || clauseSize(clause)+utf8.RuneCountInString(ch.Body)+1 > setupBatchLimit) {
				flush()
			}
			if clause.Ref == "" {
				clause = core.SetupClause{Ref: fmt.Sprintf("c:%d", ch.ID), DocumentID: id, Title: doc.Title, Type: doc.Type, DocDate: doc.DocDate, Number: number, Heading: ch.Heading, Text: ch.Body, Signed: signed}
			} else {
				clause.Text = joinChunk(clause.Text, ch.Body)
			}
		}
		flush()
	}
	return all, looksUnsigned, nil
}

// joinChunk appends the next indexed part, without the overlap the index
// repeats between long unnumbered parts.
func joinChunk(text, next string) string {
	old, fresh := []rune(text), []rune(next)
	for n := min(150, len(old), len(fresh)); n >= 50; n-- {
		if slices.Equal(old[len(old)-n:], fresh[:n]) {
			next = string(fresh[n:])
			break
		}
	}
	if text == "" {
		return next
	}
	return text + "\n" + next
}

// SetupClauseText is the exact payload format supplied for one clause.
func SetupClauseText(c core.SetupClause) string {
	return fmt.Sprintf("[%s] %s | %s | %s | %s | %s\n%s\n", c.Ref, c.Title, c.Type, c.DocDate, c.Number, c.Heading, c.Text)
}
func clauseSize(c core.SetupClause) int { return utf8.RuneCountInString(SetupClauseText(c)) }

func setupSelection(clauses []core.SetupClause, rank bool) (sent, batches int) {
	order := make([]int, len(clauses))
	total := 0
	for i, c := range clauses {
		order[i] = i
		total += c.Chars
	}
	if rank && total > setupBatchLimit*setupBatches {
		slices.SortStableFunc(order, func(i, j int) int { return clauseRank(clauses[j]) - clauseRank(clauses[i]) })
	}
	sizes := [setupBatches]int{}
	for _, i := range order {
		for b := range sizes {
			if sizes[b]+clauses[i].Chars > setupBatchLimit {
				continue
			}
			sizes[b] += clauses[i].Chars
			clauses[i].Batch = b + 1
			sent += clauses[i].Chars
			batches = max(batches, b+1)
			break
		}
	}
	return
}

func setupBudget(ctx context.Context, q queryer) (float64, error) {
	var value string
	err := q.QueryRowContext(ctx, "SELECT value FROM settings WHERE key='setup_budget_usd'").Scan(&value)
	if err == sql.ErrNoRows {
		return defaultSetupBudget, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseFloat(value, 64)
	if err != nil || !(n >= 0.05 && n <= 10) {
		return defaultSetupBudget, nil
	}
	return n, nil
}

func outline(clauses []core.SetupClause) string {
	var b strings.Builder
	n := 0
	for _, c := range clauses {
		line := fmt.Sprintf("[%s] %s | %s | %s\n", c.Ref, c.Title, c.Number, c.Heading)
		chars := utf8.RuneCountInString(line)
		if n+chars > 4000 {
			b.WriteString(string([]rune(line)[:4000-n]))
			break
		}
		b.WriteString(line)
		n += chars
	}
	return b.String()
}

func (d *DB) EstimateSetup(ctx context.Context, pid int64, ids []int64) (e core.SetupEstimate, err error) {
	clauses, unsigned, err := loadSetupClauses(ctx, d.db, pid, ids)
	if err != nil {
		return e, err
	}
	e.LooksUnsigned = unsigned
	e.BudgetUSD, err = setupBudget(ctx, d.db)
	if err != nil {
		return e, err
	}
	e.SendCharacters, e.Batches = setupSelection(clauses, true)
	e.Unread = []core.SetupClause{}
	for _, c := range clauses {
		e.Characters += c.Chars
		if c.Batch == 0 {
			c.Text = ""
			e.Unread = append(e.Unread, c)
		}
	}
	if len(e.Unread) > 0 {
		e.ClauseList = outline(clauses)
	}
	return e, nil
}

func (d *DB) StartSetup(ctx context.Context, pid int64, ids []int64, session string) (run core.SetupRun, err error) {
	if session == "" {
		return run, invalid("setup session is required")
	}
	err = d.write(ctx, func(tx *sql.Tx) error {
		var existing int64
		e := tx.QueryRowContext(ctx, "SELECT id FROM setup_runs WHERE project_id=? AND state='running'", pid).Scan(&existing)
		if e == nil {
			return fmt.Errorf("%w: setup is already running", core.ErrConflict)
		}
		if e != sql.ErrNoRows {
			return e
		}
		clauses, looksUnsigned, e := loadSetupClauses(ctx, tx, pid, ids)
		if e != nil {
			return e
		}
		setupSelection(clauses, true)
		budget, e := setupBudget(ctx, tx)
		if e != nil {
			return e
		}
		e = tx.QueryRowContext(ctx, `INSERT INTO setup_runs(project_id,state,session_id,budget_usd,looks_unsigned,created_at)
   VALUES(?,'running',?,?,?,?) RETURNING id`, pid, session, budget, looksUnsigned, now()).Scan(&run.ID)
		if e != nil {
			return e
		}
		stmt, e := tx.PrepareContext(ctx, `INSERT INTO setup_clauses(run_id,ref,ord,document_id,title,type,doc_date,number,heading,body,chars,batch,signed)
   VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`)
		if e != nil {
			return e
		}
		defer stmt.Close()
		for i, c := range clauses {
			if _, e = stmt.ExecContext(ctx, run.ID, c.Ref, i, c.DocumentID, c.Title, c.Type, c.DocDate, c.Number, c.Heading, c.Text, c.Chars, c.Batch, c.Signed); e != nil {
				return e
			}
		}
		run, e = setupStatus(ctx, tx, pid, run.ID)
		return e
	})
	return
}

const setupClauseCols = "ref,document_id,title,type,doc_date,number,heading,body,chars,batch,read,signed"

func scanSetupClause(s scanner) (c core.SetupClause, err error) {
	err = missing(s.Scan(&c.Ref, &c.DocumentID, &c.Title, &c.Type, &c.DocDate, &c.Number, &c.Heading, &c.Text, &c.Chars, &c.Batch, &c.Read, &c.Signed))
	return
}

func setupStatus(ctx context.Context, q setupReader, pid, id int64) (r core.SetupRun, err error) {
	err = missing(q.QueryRowContext(ctx, "SELECT id,project_id,state,session_id,budget_usd,cost_usd,looks_unsigned,created_at,error FROM setup_runs WHERE project_id=? AND id=?", pid, id).
		Scan(&r.ID, &r.ProjectID, &r.State, &r.SessionID, &r.BudgetUSD, &r.CostUSD, &r.LooksUnsigned, &r.CreatedAt, &r.Error))
	if err != nil {
		return
	}
	rows, err := q.QueryContext(ctx, "SELECT "+strings.Replace(setupClauseCols, ",body,", ",'',", 1)+" FROM setup_clauses WHERE run_id=? AND NOT read ORDER BY ord", id)
	r.Unread, err = collect(rows, err, scanSetupClause)
	return
}

func (d *DB) SetupStatus(ctx context.Context, pid, id int64) (core.SetupRun, error) {
	return setupStatus(ctx, d.db, pid, id)
}

// LatestSetup is the newest run of a project, so that a user who left can come back.
func (d *DB) LatestSetup(ctx context.Context, pid int64) (core.SetupRun, error) {
	var id int64
	if err := missing(d.db.QueryRowContext(ctx, "SELECT id FROM setup_runs WHERE project_id=? ORDER BY id DESC LIMIT 1", pid).Scan(&id)); err != nil {
		return core.SetupRun{}, err
	}
	return setupStatus(ctx, d.db, pid, id)
}

func (d *DB) SetupClause(ctx context.Context, pid, id int64, ref string) (core.SetupClause, error) {
	return scanSetupClause(d.db.QueryRowContext(ctx, "SELECT "+setupClauseCols+" FROM setup_clauses WHERE run_id=(SELECT id FROM setup_runs WHERE project_id=? AND id=?) AND ref=?", pid, id, ref))
}

func (d *DB) ReadMoreSetup(ctx context.Context, pid, id int64, refs []string, session string) (r core.SetupRun, err error) {
	err = d.write(ctx, func(tx *sql.Tx) error {
		r, err = setupStatus(ctx, tx, pid, id)
		if err != nil {
			return err
		}
		if r.State == "running" {
			return fmt.Errorf("%w: setup is already running", core.ErrConflict)
		}
		if len(r.Unread) == 0 {
			return invalid("all setup clauses were already read")
		}
		if session == "" {
			return invalid("setup session is required")
		}
		var running bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM setup_runs WHERE project_id=? AND state='running')", pid).Scan(&running); err != nil {
			return err
		}
		if running {
			return fmt.Errorf("%w: another setup is already running", core.ErrConflict)
		}
		next := []core.SetupClause{}
		for _, c := range r.Unread {
			if len(refs) == 0 || slices.Contains(refs, c.Ref) {
				next = append(next, c)
			}
		}
		if len(next) == 0 || len(refs) > 0 && len(next) != len(refs) {
			return invalid("choose distinct unread clause refs from this setup")
		}
		setupSelection(next, false)
		if _, err := tx.ExecContext(ctx, "UPDATE setup_clauses SET batch=0 WHERE run_id=? AND NOT read", id); err != nil {
			return err
		}
		for _, c := range next {
			if c.Batch == 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, "UPDATE setup_clauses SET batch=? WHERE run_id=? AND ref=?", c.Batch, id, c.Ref); err != nil {
				return err
			}
		}
		budget, err := setupBudget(ctx, tx)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE setup_runs SET state='running',session_id=?,budget_usd=?,error='' WHERE id=?", session, budget, id); err != nil {
			return err
		}
		r, err = setupStatus(ctx, tx, pid, id)
		return err
	})
	return
}

func activeSetup(ctx context.Context, q queryer, pid, id int64, session string) error {
	var state, actual string
	if err := missing(q.QueryRowContext(ctx, "SELECT state,session_id FROM setup_runs WHERE project_id=? AND id=?", pid, id).Scan(&state, &actual)); err != nil {
		return err
	}
	if state != "running" || actual != session || session == "" {
		return fmt.Errorf("%w: setup session is not running", core.ErrConflict)
	}
	return nil
}

func (d *DB) SetupBatch(ctx context.Context, pid, id int64, session string, batch int) ([]core.SetupClause, error) {
	if err := activeSetup(ctx, d.db, pid, id, session); err != nil {
		return nil, err
	}
	rows, err := d.db.QueryContext(ctx, "SELECT "+setupClauseCols+" FROM setup_clauses WHERE run_id=? AND batch=? AND NOT read ORDER BY ord", id, batch)
	return collect(rows, err, scanSetupClause)
}

func (d *DB) FinishSetupBatch(ctx context.Context, pid, id int64, session string, batch int, cost float64, read bool) error {
	return d.write(ctx, func(tx *sql.Tx) error {
		if err := activeSetup(ctx, tx, pid, id, session); err != nil {
			return err
		}
		if !(cost >= 0 && cost <= 100) {
			return invalid("invalid setup cost")
		}
		if read {
			if _, err := tx.ExecContext(ctx, "UPDATE setup_clauses SET read=1 WHERE run_id=? AND batch=?", id, batch); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "UPDATE setup_runs SET cost_usd=cost_usd+? WHERE id=?", cost, id)
		return err
	})
}

func (d *DB) FinishSetup(ctx context.Context, pid, id int64, session, state, detail string) error {
	if !slices.Contains([]string{"review", "budget", "error"}, state) {
		return invalid("invalid setup state")
	}
	return d.write(ctx, func(tx *sql.Tx) error {
		if err := activeSetup(ctx, tx, pid, id, session); err != nil {
			return err
		}
		return affected(tx.ExecContext(ctx, "UPDATE setup_runs SET state=?,error=? WHERE id=?", state, detail, id))
	})
}

func (d *DB) RecoverSetupRuns(ctx context.Context) error {
	_, err := d.db.ExecContext(ctx, "UPDATE setup_runs SET state='error',error='Interrupted by application restart' WHERE state='running'")
	return err
}

func normalizedQuote(text string) string { return " " + textnorm.Normalize(text) + " " }
