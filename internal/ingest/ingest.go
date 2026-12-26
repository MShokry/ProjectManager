// Package ingest scans project documents and notes with one background worker.
package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"projectmanager/internal/core"
	"projectmanager/internal/extract"
	"projectmanager/internal/ocr"
	"projectmanager/internal/store"
)

type Ingestor struct {
	db     *store.DB
	engine *ocr.Engine
	onDone func(int64)

	mu      sync.Mutex
	wake    chan struct{}
	queue   []int64
	pending map[int64]bool
	status  map[int64]core.IngestStatus
	working bool
}

var _ core.Ingestor = (*Ingestor)(nil)

func New(db *store.DB, eng *ocr.Engine, onDone func(projectID int64)) *Ingestor {
	return &Ingestor{db: db, engine: eng, onDone: onDone, wake: make(chan struct{}, 1),
		pending: make(map[int64]bool), status: make(map[int64]core.IngestStatus)}
}

func (i *Ingestor) Request(projectID int64, force bool) {
	i.mu.Lock()
	old, exists := i.pending[projectID]
	if !exists {
		i.queue = append(i.queue, projectID)
	}
	i.pending[projectID] = old || force
	i.mu.Unlock()
	select {
	case i.wake <- struct{}{}:
	default:
	}
}

func (i *Ingestor) Status(projectID int64) core.IngestStatus {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.status[projectID]
}

// Busy includes queued scans so a scan cannot start during an update.
func (i *Ingestor) Busy() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	if len(i.queue) != 0 {
		return true
	}
	for _, status := range i.status {
		if status.Running {
			return true
		}
	}
	return false
}

func (i *Ingestor) update(projectID int64, s core.IngestStatus) {
	i.mu.Lock()
	i.status[projectID] = s
	i.mu.Unlock()
}

func (i *Ingestor) pop() (int64, bool, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if len(i.queue) == 0 {
		return 0, false, false
	}
	id := i.queue[0]
	i.queue = i.queue[1:]
	force := i.pending[id]
	delete(i.pending, id)
	s := i.status[id]
	s.Running = true
	i.status[id] = s
	return id, force, true
}

func (i *Ingestor) Run(ctx context.Context) error {
	i.mu.Lock()
	if i.working {
		i.mu.Unlock()
		return fmt.Errorf("%w: ingest worker is already running", core.ErrConflict)
	}
	i.working = true
	i.mu.Unlock()
	defer func() {
		i.mu.Lock()
		i.working = false
		i.mu.Unlock()
	}()
	for ctx.Err() == nil {
		id, force, ok := i.pop()
		if !ok {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-i.wake:
				continue
			}
		}
		s := core.IngestStatus{Running: true, LastScan: i.Status(id).LastScan}
		i.update(id, s)
		if err := i.scan(ctx, id, force, &s); err != nil {
			s.Error = err.Error()
		}
		s.Running, s.Current = false, ""
		if ctx.Err() == nil {
			s.LastScan = time.Now().UTC().Format(time.RFC3339)
		}
		i.update(id, s)
		if i.onDone != nil && ctx.Err() == nil {
			done := make(chan struct{})
			go func() {
				defer close(done)
				i.onDone(id)
			}()
			select {
			case <-done:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	return ctx.Err()
}

type candidate struct {
	source, rel string
	info        fs.FileInfo
	root        *os.Root
}

type fileKey struct{ source, path string }

func (i *Ingestor) scan(ctx context.Context, id int64, force bool, s *core.IngestStatus) error {
	project, err := i.db.Project(ctx, id)
	if err != nil {
		return err
	}
	states, err := i.db.FileStates(ctx, id)
	if err != nil {
		return err
	}
	old := make(map[fileKey]store.FileState, len(states))
	for _, state := range states {
		old[fileKey{state.Source, state.RelPath}] = state
	}
	value, err := i.db.Setting(ctx, core.IgnoredKey(id))
	if err != nil {
		return err
	}
	ignored := core.IgnoredFolders(value)
	type source struct{ name, path string }
	sources := []source{{"docs", project.DocsDir}, {"notes", filepath.Join(project.RootDir, "vault", "Notes")}}
	var files []candidate
	var problems []error
	safe := make(map[string]bool)
	for _, src := range sources {
		if err := ctx.Err(); err != nil {
			return err
		}
		root, err := openSource(src.path)
		if errors.Is(err, os.ErrNotExist) {
			safe[src.name] = true
			continue
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", src.name, err))
			continue
		}
		defer root.Close()
		var skip []string
		if src.name == "docs" {
			skip = ignored
		}
		entries, err := walk(ctx, root, src.name, skip)
		files = append(files, entries...)
		safe[src.name] = err == nil
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", src.name, err))
		}
	}
	s.Total = len(files)
	i.update(id, *s)
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		key := fileKey{file.source, file.rel}
		prev := old[key]
		delete(old, key)
		s.Current = file.rel
		i.update(id, *s)
		processed, failed, err := i.process(ctx, id, file, prev, force)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if processed {
			s.Processed++
		}
		if failed || err != nil {
			s.Failed++
		}
		if err != nil && len(problems) < 10 {
			problems = append(problems, fmt.Errorf("%s: %w", file.rel, err))
		}
		s.Done++
		i.update(id, *s)
	}
	for _, state := range old {
		if !safe[state.Source] || state.Status == "missing" || state.Status == "excluded" {
			continue
		}
		if err := i.db.MarkMissing(ctx, state); err != nil && len(problems) < 10 {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

func openSource(path string) (*os.Root, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if !samePath(path, resolved) {
		return nil, errors.New("scanner source resolves through a symlink")
	}
	original, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !original.IsDir() {
		return nil, errors.New("scanner source must be a directory")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	resolved, resolveErr := filepath.EvalSymlinks(path)
	if err != nil || resolveErr != nil || !os.SameFile(original, opened) || !samePath(path, resolved) {
		_ = root.Close()
		return nil, errors.New("scanner source changed while opening")
	}
	return root, nil
}

func walk(ctx context.Context, root *os.Root, source string, skip []string) ([]candidate, error) {
	var out []candidate
	var walkErr error
	err := fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if walkErr == nil {
				walkErr = err
			}
			return nil
		}
		if path != "." && (strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "~$")) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() && core.UnderFolder(path, skip) {
			return fs.SkipDir
		}
		if path == "." || !d.IsDir() && (!d.Type().IsRegular() || !extract.Supported(filepath.Ext(path))) {
			return nil
		}
		// Recheck through the rooted descriptor. DirEntry.Info may rely on
		// paths whose ancestors have changed since the directory was read.
		info, err := root.Lstat(filepath.FromSlash(path))
		if err != nil {
			if walkErr == nil {
				walkErr = err
			}
			return nil
		}
		if d.IsDir() && (!info.IsDir() || hidden(info)) {
			return fs.SkipDir
		}
		if hidden(info) {
			return nil
		}
		if info.Mode().IsRegular() && info.Size() <= extract.MaxFileSize {
			out = append(out, candidate{source: source, rel: path, info: info, root: root})
		}
		return nil
	})
	return out, errors.Join(err, walkErr)
}

func (i *Ingestor) process(ctx context.Context, projectID int64, file candidate, old store.FileState, force bool) (bool, bool, error) {
	if old.Status == "excluded" {
		return false, false, nil
	}
	eligible := old.ID != 0 && old.Status != "pending" && old.Status != "processing" && old.Status != "missing"
	mtime := file.info.ModTime().UnixNano()
	if !force && eligible && old.Size == file.info.Size() && old.MTime == mtime {
		return false, old.Status == "failed", nil
	}
	ext := strings.ToLower(filepath.Ext(file.rel))
	tmp, err := os.MkdirTemp("", "pm-ingest-")
	if err != nil {
		return false, true, err
	}
	defer os.RemoveAll(tmp)
	snapshot := filepath.Join(tmp, "document"+ext)
	hash, err := copyDocument(ctx, file, snapshot)
	if err != nil {
		return false, true, err
	}
	if !force && eligible && old.Hash == hash {
		return false, old.Status == "failed", i.db.TouchFile(ctx, old, mtime)
	}
	doc := store.FileState{Document: core.Document{ProjectID: projectID, Source: file.source, RelPath: file.rel,
		Title: strings.TrimSuffix(filepath.Base(file.rel), filepath.Ext(file.rel)), Ext: ext, Size: file.info.Size()},
		MTime: mtime, Hash: hash}
	result, err := extract.File(ctx, snapshot, i.engine)
	if ctx.Err() != nil {
		return true, false, ctx.Err()
	}
	var chunks []core.Chunk
	switch {
	case err != nil:
		doc.Status, doc.Error = "failed", trimRunes(err.Error(), 2000)
	default:
		chunks, err = chunk(ctx, result.Parts)
		if err != nil {
			return true, true, err
		}
		doc.Status = "ready"
		if result.NeedsOCR {
			doc.Status = "needs_ocr"
		}
		doc.Warning = trimRunes(result.Warning, 2000)
		doc.Error, doc.Pages, doc.OCRPages, doc.Meta = trimRunes(result.Error, 2000), result.Pages, result.OCRPages, result.Meta
	}
	return true, doc.Status == "failed", i.db.ReplaceFile(ctx, old, doc, chunks)
}

type scanReader struct {
	ctx context.Context
	io.Reader
}

func (r scanReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func copyDocument(ctx context.Context, file candidate, snapshot string) (string, error) {
	name := filepath.FromSlash(file.rel)
	reader, err := openRegular(file.root, name)
	if err != nil {
		return "", err
	}
	defer reader.Close()
	before, err := reader.Stat()
	if err != nil {
		return "", err
	}
	if !before.Mode().IsRegular() || !os.SameFile(before, file.info) || before.Size() != file.info.Size() || before.ModTime() != file.info.ModTime() {
		return "", errors.New("document changed during scan")
	}
	writer, err := os.OpenFile(snapshot, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(writer, h), io.LimitReader(scanReader{ctx, reader}, extract.MaxFileSize+1))
	if err := errors.Join(err, writer.Close()); err != nil {
		return "", err
	}
	after, err := reader.Stat()
	if err != nil {
		return "", err
	}
	current, err := file.root.Lstat(name)
	if err != nil {
		return "", err
	}
	if !os.SameFile(before, current) || n != before.Size() || n != after.Size() || before.ModTime() != after.ModTime() {
		return "", errors.New("document changed during scan")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
