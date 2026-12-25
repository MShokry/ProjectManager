// Package vault maintains linked Markdown notes in a project's Obsidian vault.
package vault

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/google/uuid"

	"projectmanager/internal/core"
)

type Vault struct{ store core.Store }

var _ core.Vault = (*Vault)(nil)

func New(s core.Store) *Vault { return &Vault{store: s} }

var folders = []string{"Documents", "People", "Tasks", "Risks", "Decisions", "Milestones", "Meetings", "Changes", "Payments", "Obligations", "Terms", "Deliverables", "Topics", "Notes"}

const maxManagedSize = 3 << 20

type diskNote struct {
	path, id string
	current  [32]byte
	clean    bool
}

func (v *Vault) Sync(ctx context.Context, projectID int64) (core.VaultResult, error) {
	res := core.VaultResult{Kept: []string{}}
	p, err := v.store.Project(ctx, projectID)
	if err != nil {
		return res, err
	}
	root, err := v.openVault(ctx, p)
	if err != nil {
		return res, err
	}
	defer root.Close()
	lock, err := lockVault(ctx, root)
	if err != nil {
		return res, err
	}
	defer lock.Close()
	disk, err := inventory(ctx, root)
	if err != nil {
		return res, err
	}
	notes, err := v.build(ctx, p)
	if err != nil {
		return res, err
	}

	existing := make(map[string][]diskNote)
	for _, d := range disk {
		if d.id != "" {
			existing[d.id] = append(existing[d.id], d)
		}
	}
	for id := range existing {
		sort.Slice(existing[id], func(i, j int) bool { return existing[id][i].path < existing[id][j].path })
	}
	sort.Slice(notes, func(i, j int) bool { return notes[i].id < notes[j].id })
	assigned := make(map[string]string, len(notes))
	claimed := make(map[string]bool, len(notes))
	kept := make(map[string]bool)
	markKept := func(path string) {
		if !kept[path] {
			kept[path] = true
			res.Kept = append(res.Kept, path)
			sort.Strings(res.Kept)
		}
	}
	for _, n := range notes {
		for _, d := range existing[n.id] {
			if !d.clean && !claimed[pathKey(d.path)] {
				assigned[n.id] = d.path
				claimed[pathKey(d.path)] = true
				markKept(d.path)
				break
			}
		}
	}
	for _, n := range notes {
		if assigned[n.id] != "" {
			continue
		}
		name := n.path
		for index := 2; ; index++ {
			key := pathKey(name)
			if other, present := disk[key]; !claimed[key] && (!present || other.id == n.id) {
				if present {
					name = other.path
				}
				assigned[n.id] = name
				claimed[key] = true
				break
			}
			name = fmt.Sprintf("%s (%d).md", strings.TrimSuffix(n.path, ".md"), index)
		}
	}
	byID := make(map[string]*note, len(notes))
	for _, n := range notes {
		byID[n.id] = n
	}
	for _, n := range notes {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		name := assigned[n.id]
		if kept[name] {
			continue
		}
		previous, present := disk[pathKey(name)]
		data := n.render(assigned, byID)
		if len(data) > maxManagedSize {
			return res, fmt.Errorf("generated note exceeds size limit: %s", name)
		}
		if present && previous.current == sha256.Sum256(data) {
			continue
		}
		if err := writeNote(root, name, data, previous, present); err != nil {
			if errors.Is(err, core.ErrConflict) {
				markKept(name)
				continue
			}
			return res, err
		}
		res.Written++
	}
	for _, previous := range disk {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if previous.id == "" || claimed[pathKey(previous.path)] {
			continue
		}
		if !previous.clean {
			markKept(previous.path)
			continue
		}
		err := removeNote(root, previous)
		switch {
		case err == nil:
			res.Removed++
		case errors.Is(err, core.ErrConflict):
			markKept(previous.path)
		case !errors.Is(err, fs.ErrNotExist):
			return res, err
		}
	}
	return res, nil
}

func (v *Vault) openVault(ctx context.Context, p core.Project) (*os.Root, error) {
	dir := filepath.Join(p.RootDir, "vault")
	projects, err := v.store.Projects(ctx, true)
	if err != nil {
		return nil, err
	}
	// Check even archived projects, whose external document folder may overlap.
	for _, other := range append(projects, p) {
		if overlap(dir, other.DocsDir) {
			return nil, fmt.Errorf("%w: vault overlaps a documents folder", core.ErrInvalid)
		}
	}
	if !filepath.IsAbs(p.RootDir) {
		return nil, fmt.Errorf("%w: project root must be absolute", core.ErrInvalid)
	}
	project, err := openProjectRoot(p.RootDir)
	if err != nil {
		return nil, err
	}
	defer project.Close()
	root, err := openSubdir(project, "vault")
	if err != nil {
		return nil, err
	}
	for _, name := range folders {
		if name == "Notes" {
			// Preserve a user-provided Notes directory or link as-is.
			if _, err := root.Lstat(name); err == nil {
				continue
			}
		}
		sub, err := openSubdir(root, name)
		if err != nil {
			_ = root.Close()
			return nil, err
		}
		_ = sub.Close()
	}
	return root, nil
}

func overlap(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(b); err == nil {
		b = resolved
	}
	a, b = strings.ToLower(a), strings.ToLower(b)
	ab, e1 := filepath.Rel(a, b)
	ba, e2 := filepath.Rel(b, a)
	return e1 == nil && filepath.IsLocal(ab) || e2 == nil && filepath.IsLocal(ba)
}

func openSubdir(root *os.Root, name string) (*os.Root, error) {
	err := root.Mkdir(name, 0700)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: %s must be a real directory", core.ErrConflict, name)
	}
	sub, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := sub.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		_ = sub.Close()
		return nil, fmt.Errorf("%w: %s changed while opening", core.ErrConflict, name)
	}
	return sub, nil
}

func inventory(ctx context.Context, root *os.Root) (map[string]diskNote, error) {
	out := make(map[string]diskNote)
	for _, dir := range append([]string{"."}, folders...) {
		if dir == "Notes" {
			continue
		}
		entries, err := fs.ReadDir(root.FS(), dir)
		if err != nil {
			return nil, err
		}
		for _, ent := range entries {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !strings.EqualFold(filepath.Ext(ent.Name()), ".md") {
				continue
			}
			path := filepath.Join(dir, ent.Name())
			value := diskNote{path: path}
			if ent.Type().IsRegular() {
				b, err := readNote(root, path)
				if err != nil && !errors.Is(err, errOversize) {
					return nil, err
				}
				value.id, value.clean = managed(b)
				value.current = sha256.Sum256(b)
			}
			key := pathKey(path)
			if _, exists := out[key]; exists {
				// Preserve ambiguous names on case-sensitive disks.
				value.id, value.clean = "", false
			}
			out[key] = value
		}
	}
	return out, nil
}

func pathKey(path string) string { return strings.ToLower(filepath.ToSlash(path)) }

var errOversize = errors.New("note exceeds managed file size limit")

func readNote(root *os.Root, name string) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, core.ErrConflict
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, actual) {
		return nil, core.ErrConflict
	}
	data, err := io.ReadAll(io.LimitReader(f, maxManagedSize+1))
	if err == nil && len(data) > maxManagedSize {
		return data[:min(1024, len(data))], errOversize
	}
	return data, err
}

func managed(data []byte) (string, bool) {
	// Match management keys only within front matter, preserving every byte
	// of the original file when comparing its hash.
	first, rest, ok := bytes.Cut(data, []byte{'\n'})
	if !ok || string(bytes.TrimSuffix(first, []byte{'\r'})) != "---" {
		return "", false
	}
	var enabled, closed, duplicate bool
	var id string
	var begin, finish int
	var hash []byte
	offset := len(first) + 1
	for offset < len(data) && offset <= 1024 {
		raw, tail, ok := bytes.Cut(rest, []byte{'\n'})
		if !ok {
			break
		}
		field := bytes.TrimSuffix(raw, []byte{'\r'})
		next := offset + len(raw) + 1
		if string(field) == "---" {
			closed = true
			break
		}
		switch {
		case string(field) == "pm_managed: true":
			duplicate = duplicate || enabled
			enabled = true
		case bytes.HasPrefix(field, []byte("pm_id: ")):
			duplicate = duplicate || id != ""
			id = string(field[len("pm_id: "):])
		case bytes.HasPrefix(field, []byte("pm_hash: ")):
			duplicate = duplicate || hash != nil
			hash = field[len("pm_hash: "):]
			begin, finish = offset, next
		}
		offset, rest = next, tail
	}
	if !closed || !enabled || id == "" {
		return "", false
	}
	if duplicate || len(hash) != 64 {
		return id, false
	}
	h := sha256.New()
	h.Write(data[:begin])
	h.Write(data[finish:])
	return id, string(hash) == hex.EncodeToString(h.Sum(nil))
}

func unchanged(root *os.Root, previous diskNote) bool {
	data, err := readNote(root, previous.path)
	return err == nil && sha256.Sum256(data) == previous.current
}

func writeNote(root *os.Root, name string, data []byte, previous diskNote, exists bool) error {
	var tmp string
	if dir := filepath.Dir(name); dir != "." {
		folder, err := openSubdir(root, dir)
		if err != nil {
			return err
		}
		defer folder.Close()
		root, name, previous.path = folder, filepath.Base(name), filepath.Base(previous.path)
	}
	tmp = ".pm-note-" + uuid.NewString()
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if !exists {
		if err := root.Link(tmp, name); errors.Is(err, fs.ErrExist) {
			return core.ErrConflict
		} else {
			return err
		}
	}
	if !unchanged(root, previous) {
		return core.ErrConflict
	}
	return root.Rename(tmp, name)
}

func openProjectRoot(path string) (*os.Root, error) {
	path = filepath.Clean(path)
	var missing []string
	for {
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) && filepath.Dir(path) != path {
			missing = append(missing, filepath.Base(path))
			path = filepath.Dir(path)
			continue
		}
		if err != nil {
			return nil, err
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, err
		}
		same := path == resolved || runtime.GOOS == "windows" && strings.EqualFold(path, resolved)
		if !info.IsDir() || !same {
			return nil, fmt.Errorf("%w: project root resolves through a symlink", core.ErrInvalid)
		}
		root, err := os.OpenRoot(path)
		if err != nil {
			return nil, err
		}
		opened, err := root.Stat(".")
		if err != nil || !os.SameFile(info, opened) {
			_ = root.Close()
			return nil, fmt.Errorf("%w: project root changed while opening", core.ErrConflict)
		}
		for i := len(missing) - 1; i >= 0; i-- {
			next, err := openSubdir(root, missing[i])
			_ = root.Close()
			if err != nil {
				return nil, err
			}
			root = next
		}
		return root, nil
	}
}

func removeNote(root *os.Root, previous diskNote) error {
	if dir := filepath.Dir(previous.path); dir != "." {
		sub, err := openSubdir(root, dir)
		if err != nil {
			return err
		}
		defer sub.Close()
		root, previous.path = sub, filepath.Base(previous.path)
	}
	if !unchanged(root, previous) {
		return core.ErrConflict
	}
	return root.Remove(previous.path)
}
