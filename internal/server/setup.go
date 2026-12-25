package server

import (
	"errors"
	"net/http"

	"projectmanager/internal/core"
)

func (s *Server) setupEstimate(w http.ResponseWriter, r *http.Request, p core.Project) error {
	var in struct {
		DocumentIDs []int64 `json:"document_ids"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	out, err := s.Store.EstimateSetup(r.Context(), p.ID, in.DocumentIDs)
	if err != nil {
		return err
	}
	writeJSON(w, 200, out)
	return nil
}

func (s *Server) setupStart(w http.ResponseWriter, r *http.Request, p core.Project) error {
	var in struct {
		DocumentIDs []int64 `json:"document_ids"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	out, err := s.Agent.StartSetup(r.Context(), p.ID, in.DocumentIDs)
	if err != nil {
		return err
	}
	writeJSON(w, 202, out)
	return nil
}

// setupLatest answers {"run":null} for a project that never ran setup.
func (s *Server) setupLatest(w http.ResponseWriter, r *http.Request, p core.Project) error {
	run, err := s.Store.LatestSetup(r.Context(), p.ID)
	if errors.Is(err, core.ErrNotFound) {
		writeJSON(w, 200, map[string]any{"run": nil})
		return nil
	}
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"run": run})
	return nil
}

func (s *Server) setupStatus(w http.ResponseWriter, r *http.Request, p core.Project) error {
	id, err := pathID(r, "run")
	if err != nil {
		return err
	}
	out, err := s.Store.SetupStatus(r.Context(), p.ID, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, out)
	return nil
}

func (s *Server) setupMore(w http.ResponseWriter, r *http.Request, p core.Project) error {
	id, err := pathID(r, "run")
	if err != nil {
		return err
	}
	var in struct {
		Refs []string `json:"refs"`
	}
	if err = decode(r, &in); err != nil {
		return err
	}
	out, err := s.Agent.ReadMoreSetup(r.Context(), p.ID, id, in.Refs)
	if err != nil {
		return err
	}
	writeJSON(w, 202, out)
	return nil
}

func (s *Server) setupItems(w http.ResponseWriter, r *http.Request, p core.Project) error {
	id, err := pathID(r, "run")
	if err != nil {
		return err
	}
	items, err := s.Store.SetupItems(r.Context(), p.ID, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"items": list(items)})
	return nil
}

func (s *Server) setupClause(w http.ResponseWriter, r *http.Request, p core.Project) error {
	id, err := pathID(r, "run")
	if err != nil {
		return err
	}
	c, err := s.Store.SetupClause(r.Context(), p.ID, id, r.PathValue("ref"))
	if err != nil {
		return err
	}
	writeJSON(w, 200, c)
	return nil
}

func (s *Server) setupDecide(w http.ResponseWriter, r *http.Request, p core.Project) error {
	id, err := pathID(r, "run")
	if err != nil {
		return err
	}
	var in core.SetupDecision
	if err = decode(r, &in); err != nil {
		return err
	}
	items, err := s.Store.DecideSetup(r.Context(), p.ID, id, in)
	if err != nil {
		return err
	}
	s.Vault.Request(p.ID)
	writeJSON(w, 200, map[string]any{"items": list(items)})
	return nil
}
