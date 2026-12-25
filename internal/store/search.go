package store

import (
	"context"
	"database/sql"
	"strings"

	"projectmanager/internal/core"
	"projectmanager/internal/textnorm"
)

const rankedSearch = `SELECT ` + chunkCols + `, chunks_fts.rank
	FROM chunks_fts JOIN chunks c ON c.id=chunks_fts.rowid JOIN documents d ON d.id=c.document_id
	WHERE chunks_fts MATCH ? AND chunks_fts.rank MATCH 'bm25(5.0,3.0,1.0)'
	AND c.project_id=? AND d.status IN ('ready','needs_ocr') ORDER BY rank`

func (d *DB) Search(ctx context.Context, projectID int64, query string, limit int) ([]core.Hit, error) {
	limit = min(20, max(1, limit))
	n := 0
	for i := range query {
		if n == 4000 {
			query = query[:i]
			break
		}
		n++
	}
	terms := textnorm.Tokens(query)
	quoted := make([]string, 0, len(terms))
	exact := make(map[string]bool)
	for _, term := range terms {
		if !exact[term.Text] {
			exact[term.Text] = true
			quoted = append(quoted, `"`+strings.ReplaceAll(term.Text, `"`, `""`)+`"`)
		}
		if len(quoted) == 64 {
			break
		}
	}
	hits := []core.Hit{}
	if len(quoted) == 0 {
		return hits, nil
	}
	if _, err := d.Project(ctx, projectID); err != nil {
		return nil, err
	}
	or := strings.Join(quoted, " OR ")
	counts := make(map[int64]int)
	seen := make(map[int64]bool)
	var overflow []core.Hit
	run := func(match string) error {
		rows, err := d.db.QueryContext(ctx, rankedSearch, match, projectID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for len(hits) < limit && rows.Next() {
			var h core.Hit
			if err := rows.Scan(&h.ID, &h.ProjectID, &h.DocumentID, &h.DocTitle, &h.Ord, &h.Locator, &h.Heading, &h.Body, &h.Score); err != nil {
				return err
			}
			if seen[h.ID] {
				continue
			}
			h.Score = -h.Score
			if counts[h.DocumentID] >= 3 {
				if len(overflow) < limit {
					overflow = append(overflow, h)
					seen[h.ID] = true
				}
				continue
			}
			seen[h.ID] = true
			counts[h.DocumentID]++
			hits = append(hits, h)
		}
		return rows.Err()
	}
	if err := run(strings.Join(quoted, " AND ")); err != nil {
		return nil, err
	}
	if len(hits) < limit && len(quoted) > 1 {
		if err := run(or); err != nil {
			return nil, err
		}
	}
	for _, h := range overflow {
		if len(hits) == limit {
			break
		}
		hits = append(hits, h)
	}

	// Lowercase and Arabic matches can be mapped directly. For matches that only
	// exist through Porter stemming or accent folding, use the same FTS tokenizer
	// on a temporary, content-bearing row to recover the matching token offset.
	var conn *sql.Conn
	defer func() {
		if conn != nil {
			_ = conn.Close()
		}
	}()
	locate := func(tokens []textnorm.Token) (int, error) {
		for i, token := range tokens {
			if exact[token.Text] {
				return i, nil
			}
		}
		if len(tokens) == 0 {
			return -1, nil
		}
		if conn == nil {
			var err error
			conn, err = d.db.Conn(ctx)
			if err != nil {
				return -1, err
			}
		}
		if _, err := conn.ExecContext(ctx, `CREATE VIRTUAL TABLE IF NOT EXISTS temp.pm_excerpt USING fts5(body, tokenize='porter unicode61 remove_diacritics 2'); DELETE FROM temp.pm_excerpt`); err != nil {
			return -1, err
		}
		words := make([]string, len(tokens))
		for i, token := range tokens {
			words[i] = token.Text
		}
		if _, err := conn.ExecContext(ctx, "INSERT INTO temp.pm_excerpt(body) VALUES(?)", strings.Join(words, " ")); err != nil {
			return -1, err
		}
		var highlighted string
		err := conn.QueryRowContext(ctx, "SELECT highlight(pm_excerpt,0,char(1),char(2)) FROM temp.pm_excerpt WHERE pm_excerpt MATCH ?", or).Scan(&highlighted)
		if err == sql.ErrNoRows {
			return -1, nil
		}
		if err != nil {
			return -1, err
		}
		return strings.Count(strings.SplitN(highlighted, "\x01", 2)[0], " "), nil
	}
	for i := range hits {
		h := &hits[i]
		for _, s := range []string{h.Body, h.Heading, h.DocTitle} {
			tokens := textnorm.Tokens(s)
			n, err := locate(tokens)
			if err != nil {
				return nil, err
			}
			if n >= 0 && n < len(tokens) {
				h.Excerpt = excerpt(s, (tokens[n].Start+tokens[n].End)/2)
				break
			}
		}
		if h.Excerpt == "" {
			h.Excerpt = excerpt(h.Body, 0)
		}
	}
	return hits, nil
}

func excerpt(s string, center int) string {
	chars := []rune(s)
	start := min(max(0, center-250), max(0, len(chars)-500))
	return string(chars[start:min(start+500, len(chars))])
}
