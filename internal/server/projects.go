package server

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"projectmanager/internal/agent"
	"projectmanager/internal/core"
)

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, core.ErrNotFound
	}
	return id, nil
}

// project loads {id} before calling h.
func (s *Server) project(h func(http.ResponseWriter, *http.Request, core.Project) error) handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		p, err := s.Store.Project(r.Context(), id)
		if err != nil {
			return err
		}
		return h(w, r, p)
	}
}

// list makes sure an empty list is written as [] and not null.
func list[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) error {
	ps, err := s.Store.Projects(r.Context(), r.URL.Query().Get("archived") == "1")
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"projects": list(ps)})
	return nil
}

// slugFor makes [a-z0-9-] from the latin letters of a name.
func slugFor(name string, taken []core.Project) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		} else {
			dash = true
		}
	}
	base := b.String()
	if len(base) > 40 {
		base = strings.TrimRight(base[:40], "-")
	}
	if base == "" {
		base = "project"
	}
	// Names Windows reserves cannot be folder names.
	if reserved(base) {
		base += "-project"
	}
	slug := base
	for n := 2; slices.ContainsFunc(taken, func(p core.Project) bool { return p.Slug == slug }); n++ {
		slug = base + "-" + strconv.Itoa(n)
	}
	return slug
}

// canonical resolves symlinks of the part of the path that exists.
func canonical(path string) (string, error) {
	path = filepath.Clean(path)
	var tail []string
	for {
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil {
			return filepath.Join(append([]string{resolved}, tail...)...), nil
		}
		if !errors.Is(err, fs.ErrNotExist) || filepath.Dir(path) == path {
			return "", err
		}
		tail = append([]string{filepath.Base(path)}, tail...)
		path = filepath.Dir(path)
	}
}

func fold(p string) string {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.ToLower(p)
	}
	return p
}

// within reports whether path is base or inside it.
func within(base, path string) bool {
	rel, err := filepath.Rel(fold(base), fold(path))
	return err == nil && filepath.IsLocal(rel)
}

// folder validates a folder the user gave.
func (s *Server) folder(path, label string) (string, error) {
	path = strings.TrimSpace(path)
	if rest, ok := strings.CutPrefix(filepath.ToSlash(path), "~/"); ok {
		path = filepath.Join(s.UserHome, rest)
	}
	if !filepath.IsAbs(path) {
		return "", invalid("the %s must be a full path", label)
	}
	path, err := canonical(path)
	if err != nil {
		return "", invalid("the %s cannot be used: %v", label, err)
	}
	home, err := canonical(s.UserHome)
	if err != nil {
		return "", err
	}
	data, err := canonical(s.Home)
	if err != nil {
		return "", err
	}
	switch {
	case filepath.Dir(path) == path || within(path, home):
		return "", invalid("the %s cannot be the disk root, your home folder or a folder above it", label)
	case within(data, path) || within(path, data):
		return "", invalid("the %s cannot overlap the app's data folder", label)
	}
	return path, nil
}

func checkName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 120 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", invalid("the project name must have 1 to 120 characters on one line")
	}
	return name, nil
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		RootDir     string   `json:"root_dir"`
		DocsDir     string   `json:"docs_dir"`
		OurParty    string   `json:"our_party"`
		Currency    string   `json:"currency"`
		Weekend     []int    `json:"weekend"`
		Holidays    []string `json:"holidays"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	name, err := checkName(in.Name)
	if err != nil {
		return err
	}
	ctx := detached(r.Context())
	all, err := s.Store.Projects(ctx, true)
	if err != nil {
		return err
	}
	p := core.Project{Name: name, Description: strings.TrimSpace(in.Description), Slug: slugFor(name, all), Status: "active", OurParty: strings.TrimSpace(in.OurParty), Currency: strings.TrimSpace(in.Currency), Weekend: in.Weekend, Holidays: in.Holidays}
	root := in.RootDir
	if strings.TrimSpace(root) == "" {
		// Do not adopt a folder that already holds something else.
		for n := 2; ; n++ {
			root = filepath.Join(s.ProjectsDir, p.Slug)
			if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
				break
			}
			p.Slug = slugFor(name, append(all, core.Project{Slug: p.Slug}))
			all = append(all, core.Project{Slug: filepath.Base(root)})
			if n > 100 {
				return conflict("choose a project folder")
			}
		}
	}
	if p.RootDir, err = s.folder(root, "project folder"); err != nil {
		return err
	}
	if strings.TrimSpace(in.DocsDir) != "" {
		if p.DocsDir, err = s.folder(in.DocsDir, "documents folder"); err != nil {
			return err
		}
		if st, serr := os.Stat(p.DocsDir); serr != nil || !st.IsDir() {
			return invalid("the documents folder does not exist")
		}
		if within(p.DocsDir, filepath.Join(p.RootDir, "vault")) || within(filepath.Join(p.RootDir, "vault"), p.DocsDir) {
			return invalid("the documents folder cannot overlap the project's vault folder")
		}
	}
	if p.DocsDir == "" {
		p.DocsDir, err = s.folder(filepath.Join(p.RootDir, "docs"), "documents folder")
		if err != nil {
			return err
		}
	}
	created, err := s.Store.CreateProject(ctx, p)
	if err != nil {
		return err
	}
	dirs := []string{created.RootDir, filepath.Join(created.RootDir, "vault", "Notes")}
	if strings.TrimSpace(in.DocsDir) == "" && within(created.RootDir, created.DocsDir) {
		dirs = append(dirs, created.DocsDir)
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			if derr := s.Store.DeleteProject(ctx, created.ID); derr != nil {
				return errors.Join(err, derr)
			}
			return invalid("the project folder could not be created: %v", err)
		}
	}
	s.Ingestor.Request(created.ID, false)
	writeJSON(w, 201, created)
	return nil
}

func (s *Server) getProject(w http.ResponseWriter, _ *http.Request, p core.Project) error {
	writeJSON(w, 200, p)
	return nil
}

func (s *Server) patchProject(w http.ResponseWriter, r *http.Request, p core.Project) error {
	var in struct {
		Name        *string   `json:"name"`
		Description *string   `json:"description"`
		Status      *string   `json:"status"`
		Archived    *bool     `json:"archived"`
		OurParty    *string   `json:"our_party"`
		Currency    *string   `json:"currency"`
		Weekend     *[]int    `json:"weekend"`
		Holidays    *[]string `json:"holidays"`
		DocsDir     *string   `json:"docs_dir"`
		// CalendarToken confirms the date moves of a new calendar.
		CalendarToken string `json:"calendar_token"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Name != nil {
		n, err := checkName(*in.Name)
		if err != nil {
			return err
		}
		p.Name = n
	}
	if in.Description != nil {
		p.Description = strings.TrimSpace(*in.Description)
	}
	if in.Status != nil {
		if !slices.Contains([]string{"active", "on_hold", "done"}, *in.Status) {
			return invalid("status must be active, on_hold or done")
		}
		p.Status = *in.Status
	}
	if in.Archived != nil {
		p.Archived = *in.Archived
	}
	if in.OurParty != nil {
		p.OurParty = strings.TrimSpace(*in.OurParty)
	}
	if in.Currency != nil {
		p.Currency = strings.TrimSpace(*in.Currency)
	}
	if in.Weekend != nil {
		p.Weekend = *in.Weekend
	}
	if in.Holidays != nil {
		p.Holidays = *in.Holidays
	}
	// The folder is checked before anything is saved.
	docsDir := ""
	if in.DocsDir != nil && strings.TrimSpace(*in.DocsDir) != "" {
		dir, err := s.folder(*in.DocsDir, "documents folder")
		if err != nil {
			return err
		}
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return invalid("the documents folder does not exist")
		}
		docsDir = dir
	}
	var out core.Project
	var err error
	if in.DocsDir != nil {
		if docsDir == "" {
			own, err := s.folder(filepath.Join(p.RootDir, "docs"), "documents folder")
			if err != nil {
				return err
			}
			if err := os.MkdirAll(own, 0o700); err != nil {
				return invalid("the documents folder could not be created: %v", err)
			}
		}
		if out, err = s.Store.SetDocsDir(r.Context(), p.ID, docsDir); err != nil {
			return err
		}
		p.DocsDir = out.DocsDir
		// Unchanged files keep their text, so saved sources still open.
		s.Ingestor.Request(p.ID, false)
	}
	if in.CalendarToken != "" {
		out, err = s.Store.ApplyCalendar(r.Context(), p, in.CalendarToken)
	} else {
		out, err = s.Store.UpdateProject(r.Context(), p)
	}
	if err != nil {
		return err
	}
	s.Vault.Request(p.ID)
	writeJSON(w, 200, out)
	return nil
}

type instructions struct {
	Text string `json:"instructions"`
}

func (s *Server) getInstructions(w http.ResponseWriter, r *http.Request, p core.Project) error {
	text, err := agent.Instructions(r.Context(), s.Store, p.ID)
	if err != nil {
		return err
	}
	writeJSON(w, 200, instructions{text})
	return nil
}

func (s *Server) putInstructions(w http.ResponseWriter, r *http.Request, p core.Project) error {
	var in instructions
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx := detached(r.Context())
	if err := agent.SaveInstructions(ctx, s.Store, p.ID, in.Text); err != nil {
		return err
	}
	return s.getInstructions(w, r.WithContext(ctx), p)
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request, p core.Project) error {
	var in struct {
		Confirm string `json:"confirm"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Confirm != p.Slug {
		return invalid("type %q to confirm", p.Slug)
	}
	if s.Agent.Busy(p.ID) {
		return conflict("cancel the running question of this project first")
	}
	ctx := detached(r.Context())
	if err := s.Store.DeleteProject(ctx, p.ID); err != nil {
		return err
	}
	if focused, err := s.Store.Setting(ctx, "focused_project"); err == nil && focused == strconv.FormatInt(p.ID, 10) {
		if err := s.Store.SetSetting(ctx, "focused_project", ""); err != nil {
			return err
		}
	}
	w.WriteHeader(204)
	return nil
}

// focused remembers the open project and scans it.
func (s *Server) focus(ctx context.Context, id int64) error {
	v := ""
	if id != 0 {
		if _, err := s.Store.Project(ctx, id); err != nil {
			return err
		}
		v = strconv.FormatInt(id, 10)
	}
	if err := s.Store.SetSetting(ctx, "focused_project", v); err != nil {
		return err
	}
	if id != 0 {
		s.Ingestor.Request(id, false)
	}
	return nil
}
