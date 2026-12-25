package store

import (
	"context"
	"database/sql"
	"slices"
	"sort"
	"strings"

	"projectmanager/internal/core"
	"projectmanager/internal/textnorm"
)

const rankedSearch = `SELECT ` + chunkCols + `, chunks_fts.rank * (1.0 + 0.20 * d.main) AS weighted_rank
	FROM chunks_fts JOIN chunks c ON c.id=chunks_fts.rowid JOIN documents d ON d.id=c.document_id
	WHERE chunks_fts MATCH ? AND chunks_fts.rank MATCH 'bm25(5.0,3.0,1.0)'
	AND c.project_id=? AND d.status IN ('ready','needs_ocr')`

func (d *DB) Search(ctx context.Context, projectID int64, query string, limit int) ([]core.Hit, error) {
	return d.SearchFiltered(ctx, projectID, query, limit, core.SearchFilter{})
}
func (d *DB) SearchFiltered(ctx context.Context, projectID int64, query string, limit int, f core.SearchFilter) ([]core.Hit, error) {
	limit = min(20, max(1, limit))
	var conditions strings.Builder
	var filters []any
	if len(f.Types) > 0 {
		conditions.WriteString(" AND coalesce(nullif(d.type_override,''),d.type) IN (" + strings.TrimSuffix(strings.Repeat("?,", len(f.Types)), ",") + ")")
		for _, typ := range f.Types {
			if !slices.Contains(core.DocumentTypes, typ) {
				return nil, invalid("unknown document type")
			}
			filters = append(filters, typ)
		}
	}
	if f.CurrentOnly {
		conditions.WriteString(" AND d.current")
	}
	sqlSearch := rankedSearch + conditions.String() + " ORDER BY weighted_rank,c.id"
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
		rows, err := d.db.QueryContext(ctx, sqlSearch, append([]any{match, projectID}, filters...)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for len(hits) < limit && rows.Next() {
			var h core.Hit
			if err := rows.Scan(&h.ID, &h.ProjectID, &h.DocumentID, &h.DocTitle, &h.Ord, &h.Locator, &h.Heading, &h.Body, &h.Main, &h.Clause, &h.Type, &h.DocDate, &h.Revision, &h.Current, &h.Score); err != nil {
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

	excerptTerms := make([]string, 0, len(exact))
	for term := range exact {
		if !excerptStopWords[term] {
			excerptTerms = append(excerptTerms, term)
		}
	}
	sort.Strings(excerptTerms)
	var conn *sql.Conn
	defer func() {
		if conn != nil {
			_ = conn.Close()
		}
	}()
	for i := range hits {
		h := &hits[i]
		body := strings.TrimSpace(h.Body)
		if body == "" {
			body = strings.TrimSpace(h.Heading)
			if body == "" {
				body = h.DocTitle
			}
		}
		chars := []rune(body)
		if len(chars) <= excerptSize {
			h.Excerpt = body
			continue
		}
		start := 0
		if len(excerptTerms) != 0 {
			if conn == nil {
				var err error
				conn, err = d.db.Conn(ctx)
				if err != nil {
					return nil, err
				}
				if _, err := conn.ExecContext(ctx, `CREATE VIRTUAL TABLE IF NOT EXISTS temp.pm_excerpt USING fts5(body, tokenize='porter unicode61 remove_diacritics 2')`); err != nil {
					return nil, err
				}
			}
			tokens := textnorm.Tokens(body)
			matches, err := excerptMatches(ctx, conn, tokens, excerptTerms)
			if err != nil {
				return nil, err
			}
			start = excerptStart(matches, len(excerptTerms), len(chars))
		}
		h.Excerpt = string(chars[start : start+excerptSize])
	}
	return hits, nil
}

const excerptSize = 500

var excerptStopWords = func() map[string]bool {
	const words = "a an and are as at be been being but by can could did do does for from had has have how i if in is it its may me might my of on or our shall should so than that the their them there these they this those to us was we were what when where which who why will with would you your " +
		"إلى أو أن إن إذا إلا أنا أنت أنتم أي أين ماذا ما متى هل كيف كم من في على عن مع عند لدى بين حتى ثم وقد قد لقد كل هو هي هم نحن هذا هذه ذلك تلك هناك كان كانت يكون تكون الذي التي الذين اللاتي لا لم لن ليس دون أم و"
	out := make(map[string]bool)
	for _, word := range textnorm.Tokens(words) {
		out[word.Text] = true
	}
	return out
}()

type excerptMatch struct {
	term, start, end int
}

// Ask the ranking tokenizer to identify stems and folded accents, then map
// its highlights back through the normalized tokens to the original runes.
func excerptMatches(ctx context.Context, conn *sql.Conn, tokens []textnorm.Token, terms []string) ([]excerptMatch, error) {
	if len(tokens) == 0 {
		return nil, nil
	}
	var normalized strings.Builder
	for i, token := range tokens {
		if i > 0 {
			normalized.WriteByte(' ')
		}
		normalized.WriteString(token.Text)
	}
	if _, err := conn.ExecContext(ctx, "DELETE FROM temp.pm_excerpt"); err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, "INSERT INTO temp.pm_excerpt(body) VALUES(?)", normalized.String()); err != nil {
		return nil, err
	}
	defer conn.ExecContext(ctx, "DELETE FROM temp.pm_excerpt")
	var matches []excerptMatch
	for term, word := range terms {
		var highlighted string
		err := conn.QueryRowContext(ctx, "SELECT highlight(pm_excerpt,0,char(1),char(2)) FROM temp.pm_excerpt WHERE pm_excerpt MATCH ?", `"`+word+`"`).Scan(&highlighted)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return nil, err
		}
		index, last := 0, -1
		for {
			before, rest, found := strings.Cut(highlighted, "\x01")
			if !found {
				break
			}
			matched, rest, _ := strings.Cut(rest, "\x02")
			index += strings.Count(before, " ")
			end := index + strings.Count(matched, " ")
			for i := max(index, last+1); i <= end && i < len(tokens); i++ {
				matches = append(matches, excerptMatch{term, tokens[i].Start, tokens[i].End})
				last = i
			}
			index, highlighted = end, rest
		}
	}
	return matches, nil
}

// Distinct term count wins first. In a tie, prefer the window covering
// less frequent query terms, measured across this chunk's body.
func excerptStart(matches []excerptMatch, terms, length int) int {
	if len(matches) == 0 {
		return 0
	}
	freq := make([]int, terms)
	for _, m := range matches {
		freq[m.term]++
	}
	type edge struct{ pos, term, delta int }
	var edges []edge
	last := length - excerptSize
	for _, m := range matches {
		// All windows whose start lies in this interval include the whole token.
		lo, hi := max(0, m.end-excerptSize), min(last, m.start)
		if lo <= hi {
			edges = append(edges, edge{lo, m.term, 1}, edge{hi + 1, m.term, -1})
		}
	}
	sort.Slice(edges, func(i, j int) bool { return edges[i].pos < edges[j].pos })
	counts := make([]int, terms)
	distinct, bestDistinct, start := 0, 0, 0
	rarity, bestRarity := 0.0, 0.0
	for i := 0; i < len(edges); {
		pos := edges[i].pos
		for i < len(edges) && edges[i].pos == pos {
			e := edges[i]
			if counts[e.term] == 0 && e.delta > 0 {
				distinct++
				rarity += 1 / float64(freq[e.term])
			}
			counts[e.term] += e.delta
			if counts[e.term] == 0 && e.delta < 0 {
				distinct--
				rarity -= 1 / float64(freq[e.term])
			}
			i++
		}
		if distinct > bestDistinct || distinct == bestDistinct && rarity > bestRarity+1e-10 {
			bestDistinct, bestRarity, start = distinct, rarity, pos
		}
	}
	return start
}
