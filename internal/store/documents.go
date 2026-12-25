package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"projectmanager/internal/core"
	"projectmanager/internal/textnorm"
)

const documentCols = "id,project_id,source,rel_path,title,ext,size,status,error,warning,pages,ocr_pages,meta,indexed_at,main"

func scanDocument(row scanner) (doc core.Document, err error) {
	var meta string
	err = missing(row.Scan(&doc.ID, &doc.ProjectID, &doc.Source, &doc.RelPath, &doc.Title, &doc.Ext,
		&doc.Size, &doc.Status, &doc.Error, &doc.Warning, &doc.Pages, &doc.OCRPages, &meta, &doc.IndexedAt, &doc.Main))
	doc.Meta = json.RawMessage(meta)
	return
}

func (d *DB) Documents(ctx context.Context, projectID int64) ([]core.Document, error) {
	if _, err := d.Project(ctx, projectID); err != nil {
		return nil, err
	}
	rows, err := d.db.QueryContext(ctx, "SELECT "+documentCols+" FROM documents WHERE project_id=? ORDER BY main DESC,source,rel_path", projectID)
	return collect(rows, err, scanDocument)
}

func (d *DB) Document(ctx context.Context, projectID, id int64) (core.Document, error) {
	return scanDocument(d.db.QueryRowContext(ctx, "SELECT "+documentCols+" FROM documents WHERE project_id=? AND id=?", projectID, id))
}

func (d *DB) SetDocumentMain(ctx context.Context, projectID, id int64, main bool) (core.Document, error) {
	return scanDocument(d.db.QueryRowContext(ctx, "UPDATE documents SET main=? WHERE project_id=? AND id=? RETURNING "+documentCols, main, projectID, id))
}

func dropChunks(ctx context.Context, tx *sql.Tx, docID int64) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM chunks_fts WHERE rowid IN (SELECT id FROM chunks WHERE document_id=?)", docID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM chunks WHERE document_id=?", docID)
	return err
}

func (d *DB) ExcludeDocument(ctx context.Context, projectID, id int64, excluded bool) error {
	return d.write(ctx, func(tx *sql.Tx) error {
		doc, err := scanDocument(tx.QueryRowContext(ctx, "SELECT "+documentCols+" FROM documents WHERE project_id=? AND id=?", projectID, id))
		if err != nil {
			return err
		}
		if excluded {
			if err := dropChunks(ctx, tx, id); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, "UPDATE documents SET status='excluded', error='', warning='' WHERE id=?", id)
		} else if doc.Status == "excluded" {
			_, err = tx.ExecContext(ctx, "UPDATE documents SET status='pending', error='', warning='' WHERE id=?", id)
		}
		return err
	})
}

// FileState carries the scanner's version and fingerprints.
type FileState struct {
	core.Document
	MTime int64
	Hash  string
}

func (d *DB) FileStates(ctx context.Context, projectID int64) ([]FileState, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT id,source,rel_path,size,mtime_ns,sha256,status FROM documents WHERE project_id=?", projectID)
	return collect(rows, err, func(row scanner) (f FileState, err error) {
		f.ProjectID = projectID
		err = row.Scan(&f.ID, &f.Source, &f.RelPath, &f.Size, &f.MTime, &f.Hash, &f.Status)
		return
	})
}

// TouchFile updates the stat cache only if the scanner still owns that version.
func (d *DB) TouchFile(ctx context.Context, old FileState, mtime int64) error {
	_, err := d.db.ExecContext(ctx, "UPDATE documents SET mtime_ns=? WHERE id=? AND status=? AND mtime_ns=? AND sha256=?",
		mtime, old.ID, old.Status, old.MTime, old.Hash)
	return err
}

// ReplaceFile installs a single version atomically. A concurrent exclusion or
// replacement invalidates the scanner's snapshot.
func (d *DB) ReplaceFile(ctx context.Context, old, f FileState, chunks []core.Chunk) error {
	if len(f.Meta) == 0 {
		f.Meta = json.RawMessage("{}")
	}
	return d.write(ctx, func(tx *sql.Tx) error {
		var id int64
		var err error
		if old.ID == 0 {
			err = tx.QueryRowContext(ctx, `INSERT INTO documents(project_id,source,rel_path,title,ext,size,mtime_ns,sha256,status,error,warning,pages,ocr_pages,meta,indexed_at)
			  VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(project_id,source,rel_path) DO NOTHING RETURNING id`, f.ProjectID,
				f.Source, f.RelPath, f.Title, f.Ext, f.Size, f.MTime, f.Hash, f.Status, f.Error, f.Warning, f.Pages, f.OCRPages, string(f.Meta), now()).Scan(&id)
		} else {
			err = tx.QueryRowContext(ctx, `UPDATE documents SET title=?,ext=?,size=?,mtime_ns=?,sha256=?,status=?,error=?,warning=?,pages=?,ocr_pages=?,meta=?,indexed_at=?
			  WHERE id=? AND project_id=? AND status=? AND status!='excluded' AND mtime_ns=? AND sha256=? RETURNING id`,
				f.Title, f.Ext, f.Size, f.MTime, f.Hash, f.Status, f.Error, f.Warning, f.Pages, f.OCRPages, string(f.Meta), now(),
				old.ID, f.ProjectID, old.Status, old.MTime, old.Hash).Scan(&id)
		}
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		if f.Status == "failed" {
			// Retain the last successful version for existing chunk references.
			// Search hides it until the file is successfully reindexed.
			return nil
		}
		if old.ID != 0 {
			if err := dropChunks(ctx, tx, id); err != nil {
				return err
			}
		}
		insert, err := tx.PrepareContext(ctx, "INSERT INTO chunks(project_id,document_id,ord,locator,heading,body) VALUES(?,?,?,?,?,?)")
		if err != nil {
			return err
		}
		defer insert.Close()
		fts, err := tx.PrepareContext(ctx, "INSERT INTO chunks_fts(rowid,title,heading,body) VALUES(?,?,?,?)")
		if err != nil {
			return err
		}
		defer fts.Close()
		title := textnorm.Normalize(f.Title)
		for ord, chunk := range chunks {
			res, err := insert.ExecContext(ctx, f.ProjectID, id, ord, chunk.Locator, chunk.Heading, chunk.Body)
			if err != nil {
				return err
			}
			row, err := res.LastInsertId()
			if err != nil {
				return err
			}
			if _, err := fts.ExecContext(ctx, row, title, textnorm.Normalize(chunk.Heading), textnorm.Normalize(chunk.Body)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (d *DB) MarkMissing(ctx context.Context, old FileState) error {
	return d.write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE documents SET status='missing',error='', warning='' WHERE id=? AND status=? AND status != 'excluded' AND mtime_ns=? AND sha256=?`,
			old.ID, old.Status, old.MTime, old.Hash)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		return dropChunks(ctx, tx, old.ID)
	})
}

const chunkCols = "c.id,c.project_id,c.document_id,d.title,c.ord,c.locator,c.heading,c.body,d.main"

func scanChunk(row scanner) (c core.Chunk, err error) {
	err = missing(row.Scan(&c.ID, &c.ProjectID, &c.DocumentID, &c.DocTitle, &c.Ord, &c.Locator, &c.Heading, &c.Body, &c.Main))
	return
}

func (d *DB) Chunks(ctx context.Context, projectID, id int64, around int) ([]core.Chunk, error) {
	around = min(2, max(0, around))
	rows, err := d.db.QueryContext(ctx, "SELECT "+chunkCols+` FROM chunks anchor
		JOIN chunks c ON c.document_id=anchor.document_id AND c.ord BETWEEN anchor.ord-? AND anchor.ord+?
		JOIN documents d ON d.id=c.document_id WHERE anchor.project_id=? AND anchor.id=? ORDER BY c.ord`, around, around, projectID, id)
	chunks, err := collect(rows, err, scanChunk)
	if err == nil && len(chunks) == 0 {
		err = core.ErrNotFound
	}
	return chunks, err
}

// DocumentHeadings avoids loading chunk bodies when rendering the vault.
func (d *DB) DocumentHeadings(ctx context.Context, projectID int64) (map[int64][]string, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT DISTINCT c.document_id,c.heading FROM chunks c JOIN documents d ON d.id=c.document_id
		WHERE c.project_id=? AND c.heading!='' AND d.status IN ('ready','needs_ocr') ORDER BY c.document_id,c.heading`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64][]string)
	for rows.Next() {
		var id int64
		var heading string
		if err := rows.Scan(&id, &heading); err != nil {
			return nil, err
		}
		out[id] = append(out[id], heading)
	}
	return out, rows.Err()
}
