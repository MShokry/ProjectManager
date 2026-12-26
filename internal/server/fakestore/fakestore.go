// Package fakestore is an in-memory core.Store used only by tests.
package fakestore

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"projectmanager/internal/core"
)

// Store is a minimal in-memory core.Store. Exported fields may be set by tests
// before use.
type Store struct {
	core.FoundationStore // Integration tests use the SQLite store for V2 operations.

	mu         sync.Mutex
	next       int64
	projects   map[int64]core.Project
	Docs       []core.Document
	ChunkList  []core.Chunk
	records    map[int64]core.Record
	proposals  map[int64]core.Proposal
	sessions   map[string]core.Session
	active     map[int64]string
	turns      []core.Turn
	Retrievals []core.Retrieval
	settings   map[string]string

	LogErr error // returned by LogRetrievals when set
}

var _ core.Store = (*Store)(nil)

// New returns an empty store.
func New() *Store {
	return &Store{
		projects: map[int64]core.Project{}, records: map[int64]core.Record{},
		proposals: map[int64]core.Proposal{}, sessions: map[string]core.Session{},
		active: map[int64]string{}, settings: map[string]string{},
	}
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (s *Store) id() int64 { s.next++; return s.next }

// AddChunk adds a chunk and returns its id.
func (s *Store) AddChunk(projectID int64, title, locator, body string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.id()
	s.ChunkList = append(s.ChunkList, core.Chunk{ID: id, ProjectID: projectID, DocumentID: id + 1000,
		DocTitle: title, Locator: locator, Body: body})
	return id
}

// RemoveChunk deletes a chunk, as a re-scan would.
func (s *Store) RemoveChunk(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ChunkList = slices.DeleteFunc(s.ChunkList, func(c core.Chunk) bool { return c.ID == id })
}

func (s *Store) CreateProject(_ context.Context, p core.Project) (core.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.projects {
		if o.Slug == p.Slug || o.RootDir == p.RootDir {
			return core.Project{}, core.ErrConflict
		}
	}
	p.ID = s.id()
	if p.Status == "" {
		p.Status = "active"
	}
	p.CreatedAt, p.UpdatedAt = now(), now()
	s.projects[p.ID] = p
	return p, nil
}

func (s *Store) SetDocsDir(_ context.Context, id int64, dir string) (core.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[id]
	if !ok {
		return p, core.ErrNotFound
	}
	if dir == "" {
		dir = filepath.Join(p.RootDir, "docs")
	}
	p.DocsDir = dir
	s.projects[id] = p
	return p, nil
}

func (s *Store) UpdateProject(_ context.Context, p core.Project) (core.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.projects[p.ID]
	if !ok {
		return o, core.ErrNotFound
	}
	if p.Name == "" || !slices.Contains([]string{"active", "on_hold", "done"}, p.Status) {
		return o, fmt.Errorf("%w: bad project", core.ErrInvalid)
	}
	o.Name, o.Description, o.Status, o.Archived, o.UpdatedAt = p.Name, p.Description, p.Status, p.Archived, now()
	s.projects[p.ID] = o
	return o, nil
}

func (s *Store) Project(_ context.Context, id int64) (core.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[id]
	if !ok {
		return p, core.ErrNotFound
	}
	return p, nil
}

func (s *Store) Projects(_ context.Context, all bool) ([]core.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listProjects(all), nil
}

func (s *Store) listProjects(all bool) []core.Project {
	var out []core.Project
	for _, p := range s.projects {
		if all || !p.Archived {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Store) DeleteProject(_ context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.projects[id]; !ok {
		return core.ErrNotFound
	}
	delete(s.projects, id)
	return nil
}

func (s *Store) Documents(_ context.Context, pid int64) ([]core.Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []core.Document
	for _, d := range s.Docs {
		if d.ProjectID == pid {
			out = append(out, d)
		}
	}
	return out, nil
}

func (s *Store) Document(_ context.Context, pid, id int64) (core.Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.Docs {
		if d.ProjectID == pid && d.ID == id {
			return d, nil
		}
	}
	return core.Document{}, core.ErrNotFound
}

func (s *Store) SetDocumentMain(_ context.Context, pid, id int64, main bool) (core.Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, d := range s.Docs {
		if d.ProjectID == pid && d.ID == id {
			s.Docs[i].Main = main
			return s.Docs[i], nil
		}
	}
	return core.Document{}, core.ErrNotFound
}

func (s *Store) ExcludeDocument(_ context.Context, pid, id int64, ex bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, d := range s.Docs {
		if d.ProjectID == pid && d.ID == id {
			s.Docs[i].Status = "pending"
			if ex {
				s.Docs[i].Status = "excluded"
				s.Docs[i].Error, s.Docs[i].Warning = "", ""
			}
			return nil
		}
	}
	return core.ErrNotFound
}

func (s *Store) Search(_ context.Context, pid int64, q string, limit int) ([]core.Hit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []core.Hit
	words := strings.Fields(strings.ToLower(q))
	for _, c := range s.ChunkList {
		if c.ProjectID != pid {
			continue
		}
		score := 0
		for _, w := range words {
			if strings.Contains(strings.ToLower(c.DocTitle+" "+c.Body), w) {
				score++
			}
		}
		if score > 0 && len(out) < limit {
			ex := []rune(c.Body)
			if len(ex) > 500 {
				ex = ex[:500]
			}
			out = append(out, core.Hit{Chunk: c, Excerpt: string(ex), Score: float64(score)})
		}
	}
	return out, nil
}

func (s *Store) Chunks(_ context.Context, pid, id int64, around int) ([]core.Chunk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.ChunkList {
		if c.ID == id && c.ProjectID == pid {
			var out []core.Chunk
			for _, o := range s.ChunkList {
				if o.ProjectID == pid && o.DocTitle == c.DocTitle && o.Ord >= c.Ord-around && o.Ord <= c.Ord+around &&
					(o.ID == c.ID || around > 0) {
					out = append(out, o)
				}
			}
			return out, nil
		}
	}
	return nil, core.ErrNotFound
}

func apply(r *core.Record, p core.RecordPatch) error {
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	set(&r.Title, p.Title)
	set(&r.Body, p.Body)
	set(&r.Status, p.Status)
	set(&r.Owner, p.Owner)
	set(&r.Due, p.Due)
	set(&r.Priority, p.Priority)
	if p.Probability != nil {
		r.Probability = *p.Probability
	}
	if p.Impact != nil {
		r.Impact = *p.Impact
	}
	if p.Extra != nil {
		r.Extra = p.Extra
	}
	if p.Sources != nil {
		r.Sources = *p.Sources
	}
	st, ok := core.Statuses[r.Kind]
	if !ok || strings.TrimSpace(r.Title) == "" || !slices.Contains(st, r.Status) ||
		r.Probability < 0 || r.Probability > 5 || r.Impact < 0 || r.Impact > 5 {
		return fmt.Errorf("%w: bad record", core.ErrInvalid)
	}
	if r.Due != "" {
		if _, err := time.Parse("2006-01-02", r.Due); err != nil {
			return fmt.Errorf("%w: bad date", core.ErrInvalid)
		}
	}
	return nil
}

func (s *Store) newRecord(pid int64, p core.RecordPatch) (core.Record, error) {
	r := core.Record{ProjectID: pid, Extra: json.RawMessage(`{}`), Sources: []core.Source{}}
	if p.Kind != nil {
		r.Kind = *p.Kind
	}
	if st := core.Statuses[r.Kind]; len(st) > 0 {
		r.Status = st[0]
	}
	return r, apply(&r, p)
}

func (s *Store) CreateRecord(_ context.Context, pid int64, p core.RecordPatch) (core.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.createRecord(pid, p)
}

func (s *Store) createRecord(pid int64, p core.RecordPatch) (core.Record, error) {
	if _, ok := s.projects[pid]; !ok {
		return core.Record{}, core.ErrNotFound
	}
	r, err := s.newRecord(pid, p)
	if err != nil {
		return core.Record{}, err
	}
	r.ID = s.id()
	r.CreatedAt, r.UpdatedAt = now(), now()
	if core.IsClosed(r.Kind, r.Status) {
		r.ClosedAt = r.CreatedAt
	}
	s.records[r.ID] = r
	return r, nil
}

func (s *Store) UpdateRecord(_ context.Context, pid, id int64, p core.RecordPatch) (core.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updateRecord(pid, id, p)
}

func (s *Store) updateRecord(pid, id int64, p core.RecordPatch) (core.Record, error) {
	r, ok := s.records[id]
	if !ok || r.ProjectID != pid {
		return core.Record{}, core.ErrNotFound
	}
	if p.Kind != nil && *p.Kind != r.Kind {
		return r, fmt.Errorf("%w: kind cannot change", core.ErrInvalid)
	}
	if err := apply(&r, p); err != nil {
		return core.Record{}, err
	}
	r.UpdatedAt = now()
	if !core.IsClosed(r.Kind, r.Status) {
		r.ClosedAt = ""
	} else if r.ClosedAt == "" {
		r.ClosedAt = r.UpdatedAt
	}
	s.records[id] = r
	return r, nil
}

func (s *Store) Record(_ context.Context, pid, id int64) (core.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.records[id]
	if !ok || r.ProjectID != pid {
		return core.Record{}, core.ErrNotFound
	}
	return r, nil
}

func (s *Store) Records(_ context.Context, f core.RecordFilter) ([]core.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []core.Record
	for _, r := range s.records {
		p, ok := s.projects[r.ProjectID]
		if !ok || (f.ProjectID != 0 && r.ProjectID != f.ProjectID) || (f.ProjectID == 0 && p.Archived) {
			continue
		}
		if f.Kind != "" && r.Kind != f.Kind {
			continue
		}
		if f.Status == "open" && core.IsClosed(r.Kind, r.Status) || f.Status != "" && f.Status != "open" && r.Status != f.Status {
			continue
		}
		if f.Owner != "" && !strings.EqualFold(f.Owner, r.Owner) {
			continue
		}
		if f.DueBefore != "" && (r.Due == "" || r.Due > f.DueBefore) {
			continue
		}
		text := strings.ToLower(r.Title + " " + r.Body)
		if slices.ContainsFunc(strings.Fields(strings.ToLower(f.Text)), func(w string) bool { return !strings.Contains(text, w) }) {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	limit := f.Limit
	if limit <= 0 {
		limit = 200
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *Store) DeleteRecord(_ context.Context, pid, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.records[id]
	if !ok || r.ProjectID != pid {
		return core.ErrNotFound
	}
	delete(s.records, id)
	return nil
}

func (s *Store) CreateProposal(_ context.Context, p core.Proposal) (core.Proposal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch p.Action {
	case "create":
		if _, err := s.newRecord(p.ProjectID, p.Fields); err != nil {
			return p, err
		}
	case "update":
		r, ok := s.records[p.RecordID]
		if !ok || r.ProjectID != p.ProjectID {
			return p, core.ErrNotFound
		}
		if err := apply(&r, p.Fields); err != nil {
			return p, err
		}
	default:
		return p, core.ErrInvalid
	}
	p.ID, p.Status, p.CreatedAt = s.id(), "pending", now()
	s.proposals[p.ID] = p
	return p, nil
}

func (s *Store) Proposals(_ context.Context, pid int64, status string) ([]core.Proposal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []core.Proposal
	for _, p := range s.proposals {
		if p.ProjectID == pid && (status == "" || p.Status == status) {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *Store) DecideProposal(_ context.Context, pid, id int64, accept bool) (core.Proposal, core.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.proposals[id]
	if !ok || p.ProjectID != pid {
		return core.Proposal{}, core.Record{}, core.ErrNotFound
	}
	if p.Status != "pending" {
		return p, core.Record{}, core.ErrConflict
	}
	var r core.Record
	var err error
	p.Status = "rejected"
	if accept {
		p.Status = "accepted"
		if p.Action == "create" {
			r, err = s.createRecord(pid, p.Fields)
		} else {
			r, err = s.updateRecord(pid, p.RecordID, p.Fields)
		}
		if err != nil {
			return core.Proposal{}, core.Record{}, err
		}
	}
	p.DecidedAt = now()
	s.proposals[id] = p
	return p, r, nil
}

func (s *Store) ActiveSession(_ context.Context, scope int64) (core.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.active[scope]
	if !ok {
		return core.Session{}, core.ErrNotFound
	}
	return s.sessions[id], nil
}

func (s *Store) StartSession(_ context.Context, v core.Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v.CreatedAt = now()
	if v.HistoryID == "" {
		v.HistoryID = v.ID
	}
	s.sessions[v.ID] = v
	s.active[v.Scope] = v.ID
	return nil
}

func (s *Store) ReplaceTurnSession(_ context.Context, t core.Turn, v core.Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.Scope != v.Scope {
		return core.ErrInvalid
	}
	for i, old := range s.turns {
		if old.ID == t.ID && old.SessionID == t.SessionID && old.Status == "running" {
			v.CreatedAt = now()
			if v.HistoryID == "" {
				v.HistoryID = v.ID
			}
			s.sessions[v.ID] = v
			s.active[v.Scope] = v.ID
			s.turns[i].SessionID = v.ID
			return nil
		}
	}
	return core.ErrNotFound
}

func (s *Store) CreateTurn(_ context.Context, t core.Turn) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.CreatedAt == "" {
		t.CreatedAt = now()
	}
	s.turns = append(s.turns, t)
	return nil
}

func (s *Store) FinishTurn(_ context.Context, t core.Turn, ctxTokens int, cost float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.turns {
		if s.turns[i].ID != t.ID {
			continue
		}
		s.turns[i] = t
		if v, ok := s.sessions[t.SessionID]; ok {
			v.Turns++
			v.ContextTokens, v.CostTotal = ctxTokens, cost
			s.sessions[t.SessionID] = v
		}
		return nil
	}
	return core.ErrNotFound
}

func (s *Store) Turn(_ context.Context, id string) (core.Turn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.turns {
		if t.ID == id {
			return t, nil
		}
	}
	return core.Turn{}, core.ErrNotFound
}

func (s *Store) Turns(_ context.Context, scope int64, limit int) ([]core.Turn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []core.Turn
	for _, t := range s.turns {
		if t.Scope == scope {
			out = append(out, t)
		}
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

func (s *Store) SessionHistory(_ context.Context, scope int64, historyID string, limit int) ([]core.Turn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []core.Turn
	for _, t := range s.turns {
		if t.Scope != scope || s.sessions[t.SessionID].HistoryID != historyID {
			continue
		}
		switch t.Status {
		case "grounded", "partial", "not_found", "refused":
			out = append(out, t)
		}
	}
	return out[max(len(out)-limit, 0):], nil
}

func (s *Store) AbortRunningTurns(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.turns {
		if s.turns[i].Status == "running" {
			s.turns[i].Status = "error"
		}
	}
	return nil
}

func (s *Store) LogRetrievals(_ context.Context, rs []core.Retrieval) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.LogErr != nil {
		return s.LogErr
	}
	s.Retrievals = append(s.Retrievals, rs...)
	return nil
}

func (s *Store) Retrieved(_ context.Context, sid string) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := map[string]string{}
	for _, r := range s.Retrievals {
		if r.SessionID != sid {
			continue
		}
		if m[r.Ref] != "" {
			m[r.Ref] += "\n"
		}
		m[r.Ref] += r.Text
	}
	return m, nil
}

func (s *Store) Summaries(_ context.Context, today string) ([]core.ProjectSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []core.ProjectSummary
	for _, p := range s.listProjects(false) {
		sum := core.ProjectSummary{Project: p, Health: "green"}
		for _, r := range s.records {
			if r.ProjectID == p.ID && r.Due != "" && r.Due < today && !core.IsClosed(r.Kind, r.Status) && (r.Kind == "task" || r.Kind == "milestone") {
				sum.Overdue++
				if r.Kind == "task" {
					sum.OverdueTasks++
				}
				sum.Health = "amber"
			}
		}
		out = append(out, sum)
	}
	return out, nil
}

func (s *Store) UsageByScope(context.Context, string) ([]core.Usage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := map[int64]*core.Usage{}
	var out []core.Usage
	for _, t := range s.turns {
		u := m[t.Scope]
		if u == nil {
			u = &core.Usage{Scope: t.Scope}
			m[t.Scope] = u
		}
		u.Turns++
		u.CostUSD += t.CostUSD
		u.InputTokens += t.InputTokens
		u.OutputTokens += t.OutputTokens
		u.CacheRead += t.CacheReadTokens
	}
	for _, u := range m {
		out = append(out, *u)
	}
	return out, nil
}

func (s *Store) Setting(_ context.Context, k string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings[k], nil
}

func (s *Store) SettingsWithPrefix(_ context.Context, prefix string) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for k, v := range s.settings {
		if strings.HasPrefix(k, prefix) {
			out[k] = v
		}
	}
	return out, nil
}

func (s *Store) DeleteSetting(_ context.Context, k string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.settings, k)
	return nil
}

func (s *Store) DocumentChunks(context.Context, int64, int64) ([]core.Chunk, error) {
	return nil, nil
}

func (s *Store) SetSetting(_ context.Context, k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings[k] = v
	return nil
}

func (s *Store) Backup(_ context.Context, path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return core.ErrConflict
	}
	return f.Close()
}

func (s *Store) Close() error { return nil }

func (s *Store) ReportSections(_ context.Context, pid int64, today, since string) (core.ReportSections, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out core.ReportSections
	var rows []core.Record
	for _, r := range s.records {
		if r.ProjectID == pid {
			rows = append(rows, r)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		last := func(k string) bool { return k == "milestone" || k == "dependency" }
		if last(a.Kind) != last(b.Kind) {
			return last(b.Kind)
		}
		if a.Due != b.Due {
			return b.Due == "" || a.Due != "" && a.Due < b.Due
		}
		return a.ID < b.ID
	})
	first, _ := time.ParseInLocation(time.DateOnly, since, time.Local)
	last, _ := time.ParseInLocation(time.DateOnly, today, time.Local)
	recent := func(at string) bool {
		t, err := time.Parse(time.RFC3339, at)
		return err == nil && !t.Before(first) && t.Before(last.AddDate(0, 0, 1))
	}
	for _, r := range rows {
		open := !core.IsClosed(r.Kind, r.Status)
		switch r.Kind {
		case "task", "milestone", "dependency":
			if r.Kind == "task" && open {
				out.OpenTasks++
				if r.Status == "blocked" {
					out.BlockedTasks++
				}
			}
			if r.Kind != "dependency" {
				if r.Status == "done" && recent(r.ClosedAt) {
					out.Completed = append(out.Completed, r)
				}
				if open && r.Due != "" && r.Due < today {
					out.Overdue = append(out.Overdue, r)
				}
			}
			if r.Kind != "milestone" && r.Status == "blocked" {
				out.Blocked = append(out.Blocked, r)
			}
			if r.Kind == "milestone" && open && len(out.Milestones) < 5 {
				out.Milestones = append(out.Milestones, r)
			}
		case "risk":
			if open {
				out.Risks = append(out.Risks, r)
			}
		case "issue":
			if open {
				out.Issues = append(out.Issues, r)
			}
		case "decision":
			if r.Status == "proposed" || recent(r.UpdatedAt) {
				out.Decisions = append(out.Decisions, r)
			}
		}
	}
	slices.SortStableFunc(out.Risks, func(a, b core.Record) int { return b.Probability*b.Impact - a.Probability*a.Impact })
	return out, nil
}

// AllRecords returns every record of a project.
func (s *Store) AllRecords(ctx context.Context, projectID int64) ([]core.Record, error) {
	return s.Records(ctx, core.RecordFilter{ProjectID: projectID})
}

// RecordHistory is empty here; integration tests use the SQLite store.
func (s *Store) RecordHistory(context.Context, int64, int64) ([]core.HistoryEntry, error) {
	return nil, nil
}
