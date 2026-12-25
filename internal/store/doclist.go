package store

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"projectmanager/internal/core"
	"projectmanager/internal/textnorm"
)

func (d *DB) ListDocumentLines(ctx context.Context, pid int64, types []string, name, pattern string, after int64, limit int) ([]core.DocumentLine, error) {
	if len(types) == 0 && strings.TrimSpace(name) == "" {
		return nil, invalid("provide a document type or name filter")
	}
	for _, typ := range types {
		if !slices.Contains(core.DocumentTypes, typ) {
			return nil, invalid("unknown document type")
		}
	}
	if err := checkProject(ctx, d.db, pid); err != nil {
		return nil, err
	}
	name = strings.ToLower(strings.TrimSpace(name))
	pattern = textnorm.Normalize(pattern)
	sqlQuery := `SELECT d.id,d.title,d.rel_path,d.doc_date,coalesce(nullif(d.type_override,''),d.type),c.id,c.body
 FROM documents d JOIN chunks c ON d.id=c.document_id
 WHERE d.project_id=? AND d.id>? AND d.status IN ('ready','needs_ocr') ORDER BY d.id,c.ord`
	rows, err := d.db.QueryContext(ctx, sqlQuery, pid, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.DocumentLine{}
	var cur core.DocumentLine
	var id int64
	limit = min(101, max(1, limit))
	for rows.Next() {
		var doc, chunk int64
		var title, path, date, typ, body string
		if err = rows.Scan(&doc, &title, &path, &date, &typ, &chunk, &body); err != nil {
			return nil, err
		}
		if doc != id {
			if cur.Ref != "" {
				out = append(out, cur)
				if len(out) >= limit {
					return out, nil
				}
			}
			cur = core.DocumentLine{Title: title, Date: date, DocumentID: doc}
			id = doc
		}
		if cur.Ref != "" || len(types) > 0 && !slices.Contains(types, typ) || name != "" && !strings.Contains(strings.ToLower(title+" "+path), name) {
			continue
		}
		for line := range strings.SplitSeq(body, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if pattern == "" || strings.Contains(" "+textnorm.Normalize(line)+" ", " "+pattern+" ") {
				cur.Ref, cur.Text = fmt.Sprintf("c:%d", chunk), line
				if chars := []rune(line); len(chars) > 160 {
					start := 0
					tokens := textnorm.Tokens(line)
					needle := strings.Fields(pattern)
					for i := 0; len(needle) > 0 && i+len(needle) <= len(tokens); i++ {
						match := true
						for j, word := range needle {
							match = match && tokens[i+j].Text == word
						}
						if match {
							start = max(0, tokens[i].Start-20)
							break
						}
					}
					cur.Text = string(chars[start:min(start+160, len(chars))])
				}
				break
			}
		}
	}
	if cur.Ref != "" {
		out = append(out, cur)
	}
	return out, rows.Err()
}

// DocumentRefText exposes text locally for exact labeled sums after kb_list.
// It does not expose file contents to the agent.
func (d *DB) DocumentRefText(ctx context.Context, pid, chunkID int64) (string, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT c.body FROM chunks a JOIN chunks c ON c.document_id=a.document_id
 JOIN documents d ON d.id=a.document_id WHERE a.id=? AND a.project_id=? AND d.status IN ('ready','needs_ocr') ORDER BY c.ord`, chunkID, pid)
	chunks, err := collect(rows, err, func(r scanner) (s string, e error) { e = r.Scan(&s); return })
	if err != nil {
		return "", err
	}
	if len(chunks) == 0 {
		return "", core.ErrNotFound
	}
	var text string
	for _, chunk := range chunks {
		text = joinChunk(text, chunk)
	}
	return text, nil
}
