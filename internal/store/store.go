package store

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"projectmanager/internal/core"

	"modernc.org/sqlite"
)

const SchemaVersion = 3

type DB struct{ db *sql.DB }

var _ core.Store = (*DB)(nil)

//go:embed schema.sql
var schema string

//go:embed migrate-v3.sql
var migrateV3 string

func Open(ctx context.Context, path string) (*DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDONLY, 0600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	conn, err := sql.Open("sqlite", databaseURL(path, "rw", true))
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(4)
	db := &DB{db: conn}
	if err := db.keepBeforeUpgrade(ctx, path); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("copy the database before upgrading it: %w", err)
	}
	// Switching a brand-new database to WAL can race another opener before
	// SQLite installs WAL's normal locking protocol.
	deadline := time.Now().Add(5 * time.Second)
	for {
		err = db.write(ctx, func(tx *sql.Tx) error {
			var version int
			if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
				return err
			}
			switch version {
			case 0:
				if _, err := tx.ExecContext(ctx, schema); err != nil {
					return err
				}
				fallthrough
			case 1:
				if version == 1 {
					if err := completeSchema1(ctx, tx); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, "ALTER TABLE documents ADD COLUMN main INTEGER NOT NULL DEFAULT 0; PRAGMA user_version = 2"); err != nil {
						return err
					}
				}
				fallthrough
			case 2:
				if _, err := tx.ExecContext(ctx, migrateV3); err != nil {
					return err
				}
				if err := backfillDocuments(ctx, tx); err != nil {
					return err
				}
			case SchemaVersion:
				// A development build made schema 3 before this column was added.
				var has bool
				if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_info('records') WHERE name='due_computed'").Scan(&has); err != nil {
					return err
				}
				if !has {
					if _, err := tx.ExecContext(ctx, "ALTER TABLE records ADD COLUMN due_computed INTEGER NOT NULL DEFAULT 0"); err != nil {
						return err
					}
				}
			default:
				return fmt.Errorf("database schema %d is newer than this pm supports (%d); update pm or use pm rollback --database to restore a compatible backup", version, SchemaVersion)
			}
			_, err := tx.ExecContext(ctx, "DELETE FROM retrievals WHERE created_at < ?", stamp(time.Now().AddDate(0, 0, -30)))
			return err
		})
		if !busy(err) || time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-time.After(25 * time.Millisecond):
			continue
		}
		break
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return db, nil
}

// completeSchema1 adds the columns that the first 0.1.0 builds did not have yet:
// they were added later without a new schema number.
func completeSchema1(ctx context.Context, tx *sql.Tx) error {
	for _, c := range []struct{ table, column, fill string }{
		{"documents", "warning", ""},
		{"records", "closed_at", ""},
		{"sessions", "history_id", "UPDATE sessions SET history_id = id"},
	} {
		var has bool
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_info(?) WHERE name=?", c.table, c.column).Scan(&has); err != nil {
			return err
		}
		if has {
			continue
		}
		if _, err := tx.ExecContext(ctx, "ALTER TABLE "+c.table+" ADD COLUMN "+c.column+" TEXT NOT NULL DEFAULT ''; "+c.fill); err != nil {
			return err
		}
	}
	return nil
}

// UpgradeCopy is the newest copy made before an upgrade of the database at
// path, or "" when there is none.
func UpgradeCopy(path string) string {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return ""
	}
	newest, when := "", time.Time{}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), filepath.Base(path)+".before-schema-") {
			continue
		}
		if info, err := e.Info(); err == nil && !info.ModTime().Before(when) {
			newest, when = filepath.Join(filepath.Dir(path), e.Name()), info.ModTime()
		}
	}
	return newest
}

// keepBeforeUpgrade saves a dated copy of an older database next to it at each
// upgrade, so that a new version never changes the only copy of the user's data.
func (d *DB) keepBeforeUpgrade(ctx context.Context, path string) error {
	var version int
	var err error
	for range 200 {
		if err = d.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); !busy(err) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil || version < 1 || version >= SchemaVersion {
		return err
	}
	base := fmt.Sprintf("%s.before-schema-%d-%s", path, SchemaVersion, time.Now().Format("20060102-150405"))
	copyPath := base
	for n := 2; ; n++ {
		if _, err := os.Stat(copyPath); os.IsNotExist(err) {
			break
		} else if err != nil {
			return err
		}
		copyPath = fmt.Sprintf("%s-%d", base, n)
	}
	dir, err := os.MkdirTemp(filepath.Dir(path), ".upgrade-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "copy.db")
	if _, err := d.db.ExecContext(ctx, "VACUUM INTO ?", tmp); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0600); err != nil {
		return err
	}
	// Another process may have upgraded meanwhile: that copy is of no use.
	if v, err := InspectSchema(ctx, tmp); err != nil || v >= SchemaVersion {
		return err
	}
	return os.Rename(tmp, copyPath)
}

func databaseURL(path, mode string, normal bool) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p}
	q := u.Query()
	q.Set("_busy_timeout", "5000")
	q.Set("mode", mode)
	if normal {
		q.Set("_txlock", "immediate")
		for _, pragma := range []string{"journal_mode(WAL)", "foreign_keys(1)", "synchronous(NORMAL)", "cache_size(-8000)"} {
			q.Add("_pragma", pragma)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func busy(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && (se.Code()&255 == 5 || se.Code()&255 == 6)
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }
func now() string              { return stamp(time.Now()) }
func invalid(msg string) error { return fmt.Errorf("%w: %s", core.ErrInvalid, msg) }

func (d *DB) Close() error { return d.db.Close() }

func (d *DB) write(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type scanner interface{ Scan(...any) error }

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func missing(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return core.ErrNotFound
	}
	return err
}

func affected(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return core.ErrNotFound
	}
	return err
}

func collect[T any](rows *sql.Rows, err error, scan func(scanner) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

const projectCols = "id, slug, name, description, root_dir, docs_dir, status, archived, created_at, updated_at, our_party, currency, weekend, holidays"

func scanProject(row scanner) (p core.Project, err error) {
	var weekend, holidays string
	err = missing(row.Scan(&p.ID, &p.Slug, &p.Name, &p.Description, &p.RootDir, &p.DocsDir, &p.Status, &p.Archived, &p.CreatedAt, &p.UpdatedAt, &p.OurParty, &p.Currency, &weekend, &holidays))
	if err == nil {
		err = json.Unmarshal([]byte(weekend), &p.Weekend)
	}
	if err == nil {
		err = json.Unmarshal([]byte(holidays), &p.Holidays)
	}
	return
}

var slugPattern = regexp.MustCompile(`^[a-z0-9-]{1,48}$`)

func projectFields(p core.Project) error {
	if err := validateCalendar(p); err != nil {
		return err
	}
	if strings.TrimSpace(p.Name) == "" {
		return invalid("project name is required")
	}
	switch p.Status {
	case "active", "on_hold", "done":
		return nil
	default:
		return invalid("unknown project status")
	}
}

// canonical also resolves existing ancestors of paths which do not exist yet.
func canonical(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", invalid("project paths must be absolute")
	}
	path = filepath.Clean(path)
	var tail []string
	for {
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved, nil
		}
		if !os.IsNotExist(err) || filepath.Dir(path) == path {
			return "", err
		}
		if info, statErr := os.Lstat(path); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", invalid("dangling project path symlink")
		}
		tail = append(tail, filepath.Base(path))
		path = filepath.Dir(path)
	}
}

func within(base, path string) bool {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		base, path = strings.ToLower(base), strings.ToLower(path)
	}
	rel, err := filepath.Rel(base, path)
	return err == nil && filepath.IsLocal(rel)
}

func (d *DB) CreateProject(ctx context.Context, p core.Project) (core.Project, error) {
	if !slugPattern.MatchString(p.Slug) {
		return core.Project{}, invalid("invalid project slug")
	}
	if p.Status == "" {
		p.Status = "active"
	}
	if err := projectFields(p); err != nil {
		return core.Project{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return core.Project{}, err
	}
	home, err = canonical(home)
	if err != nil {
		return core.Project{}, err
	}
	if p.RootDir == "" {
		p.RootDir = filepath.Join(home, "ProjectManager", p.Slug)
	}
	if p.Weekend == nil {
		p.Weekend = []int{5, 6}
	}
	if p.Holidays == nil {
		p.Holidays = []string{}
	}
	p.CreatedAt = now()
	p.UpdatedAt = p.CreatedAt
	err = d.write(ctx, func(tx *sql.Tx) error {
		p.RootDir, err = canonical(p.RootDir)
		if err != nil {
			return err
		}
		if filepath.Dir(p.RootDir) == p.RootDir || strings.EqualFold(p.RootDir, home) {
			return invalid("project root cannot be the filesystem root or home directory")
		}
		if p.DocsDir == "" {
			p.DocsDir = filepath.Join(p.RootDir, "docs")
		}
		p.DocsDir, err = canonical(p.DocsDir)
		if err != nil {
			return err
		}
		p.ID = 0 // a new project has none yet
		if err := checkFolders(ctx, tx, p); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `INSERT INTO projects(slug,name,description,root_dir,docs_dir,status,archived,created_at,updated_at,our_party,currency,weekend,holidays)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?) RETURNING id`, p.Slug, p.Name, p.Description, p.RootDir, p.DocsDir, p.Status, p.Archived, p.CreatedAt, p.UpdatedAt, p.OurParty, p.Currency, encodeJSON(p.Weekend), encodeJSON(p.Holidays)).Scan(&p.ID)
	})
	if err != nil {
		return core.Project{}, err
	}
	return p, nil
}

// checkFolders keeps the vault apart from the documents and every project's
// folders apart from the others. p.ID is 0 for a new project.
func checkFolders(ctx context.Context, tx *sql.Tx, p core.Project) error {
	// Keep the generated vault separate from source documents.
	vaultPath, err := canonical(filepath.Join(p.RootDir, "vault"))
	if err != nil {
		return err
	}
	if within(p.DocsDir, vaultPath) || within(vaultPath, p.DocsDir) {
		return invalid("project vault and documents folders overlap")
	}
	rows, err := tx.QueryContext(ctx, "SELECT root_dir, docs_dir, slug, name FROM projects WHERE id!=?", p.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var root, docs, slug, name string
		if err := rows.Scan(&root, &docs, &slug, &name); err != nil {
			return err
		}
		for _, stored := range []*string{&root, &docs} {
			resolved, err := canonical(*stored)
			if err != nil {
				return err
			}
			*stored = resolved
		}
		if slug == p.Slug || within(root, p.RootDir) && within(p.RootDir, root) {
			return core.ErrConflict
		}
		if within(docs, p.DocsDir) && within(p.DocsDir, docs) {
			return invalid(fmt.Sprintf("documents folder is already used by project %q", name))
		}
		for _, a := range []string{root, docs} {
			for _, b := range []string{p.RootDir, p.DocsDir} {
				if within(a, b) || within(b, a) {
					return invalid(fmt.Sprintf("project or documents folder overlaps project %q", name))
				}
			}
		}
	}
	return rows.Err()
}

// SetDocsDir points a project at another documents folder. An empty dir means
// the project's own docs folder.
func (d *DB) SetDocsDir(ctx context.Context, id int64, dir string) (core.Project, error) {
	var out core.Project
	err := d.write(ctx, func(tx *sql.Tx) error {
		p, err := scanProject(tx.QueryRowContext(ctx, "SELECT "+projectCols+" FROM projects WHERE id=?", id))
		if err != nil {
			return err
		}
		if dir == "" {
			dir = filepath.Join(p.RootDir, "docs")
		}
		if p.DocsDir, err = canonical(dir); err != nil {
			return err
		}
		if p.RootDir, err = canonical(p.RootDir); err != nil {
			return err
		}
		if err := checkFolders(ctx, tx, p); err != nil {
			return err
		}
		out, err = scanProject(tx.QueryRowContext(ctx, "UPDATE projects SET docs_dir=?,updated_at=? WHERE id=? RETURNING "+projectCols, p.DocsDir, now(), id))
		return err
	})
	return out, err
}

func (d *DB) UpdateProject(ctx context.Context, p core.Project) (core.Project, error) {
	return d.ApplyCalendar(ctx, p, "")
}

func (d *DB) Project(ctx context.Context, id int64) (core.Project, error) {
	return scanProject(d.db.QueryRowContext(ctx, "SELECT "+projectCols+" FROM projects WHERE id=?", id))
}

func (d *DB) Projects(ctx context.Context, includeArchived bool) ([]core.Project, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT "+projectCols+" FROM projects WHERE ? OR NOT archived ORDER BY id", includeArchived)
	return collect(rows, err, scanProject)
}

func (d *DB) DeleteProject(ctx context.Context, id int64) error {
	return d.write(ctx, func(tx *sql.Tx) error {
		for _, stmt := range []string{
			"DELETE FROM chunks_fts WHERE rowid IN (SELECT id FROM chunks WHERE project_id=?)",
			"DELETE FROM retrievals WHERE project_id=? OR session_id IN (SELECT id FROM sessions WHERE scope=?1)",
			"DELETE FROM turns WHERE scope=? OR session_id IN (SELECT id FROM sessions WHERE scope=?1)",
			"DELETE FROM sessions WHERE scope=?",
		} {
			if _, err := tx.ExecContext(ctx, stmt, id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key LIKE ?", fmt.Sprintf("project:%d:%%", id)); err != nil {
			return err
		}
		return affected(tx.ExecContext(ctx, "DELETE FROM projects WHERE id=?", id))
	})
}

func (d *DB) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := d.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return v, err
}

func (d *DB) SetSetting(ctx context.Context, key, value string) error {
	_, err := d.db.ExecContext(ctx, "INSERT INTO settings VALUES (?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, value)
	return err
}

func (d *DB) SettingsWithPrefix(ctx context.Context, prefix string) (map[string]string, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT key,value FROM settings WHERE substr(key,1,length(?1))=?1", prefix)
	type pair struct{ k, v string }
	all, err := collect(rows, err, func(r scanner) (p pair, err error) { err = r.Scan(&p.k, &p.v); return })
	out := map[string]string{}
	for _, p := range all {
		out[p.k] = p.v
	}
	return out, err
}

func (d *DB) DeleteSetting(ctx context.Context, key string) error {
	_, err := d.db.ExecContext(ctx, "DELETE FROM settings WHERE key=?", key)
	return err
}

func (d *DB) DocumentChunks(ctx context.Context, projectID, documentID int64) ([]core.Chunk, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT "+chunkCols+" FROM chunks c JOIN documents d ON d.id=c.document_id WHERE c.project_id=? AND c.document_id=? ORDER BY c.ord", projectID, documentID)
	return collect(rows, err, scanChunk)
}

func (d *DB) Backup(ctx context.Context, path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) {
		return core.ErrConflict
	}
	if err != nil {
		return err
	}
	if err = f.Close(); err == nil {
		_, err = d.db.ExecContext(ctx, "VACUUM INTO ?", path)
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}
