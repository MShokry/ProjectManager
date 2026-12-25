package server

import (
	"net/http"

	"projectmanager/internal/core"
)

func (s *Server) setDocumentType(w http.ResponseWriter, r *http.Request, p core.Project) error {
	id, err := pathID(r, "doc")
	if err != nil {
		return err
	}
	var in struct {
		Type *string `json:"type"`
	}
	if err = decode(r, &in); err != nil {
		return err
	}
	if in.Type == nil {
		return invalid("type is required; use an empty string to restore automatic document type")
	}
	out, err := s.Store.SetDocumentType(r.Context(), p.ID, id, *in.Type)
	if err != nil {
		return err
	}
	writeJSON(w, 200, out)
	return nil
}

func (s *Server) previewRecordDates(w http.ResponseWriter, r *http.Request, p core.Project) error {
	id, err := pathID(r, "rec")
	if err != nil {
		return err
	}
	in, err := patch(r)
	if err != nil {
		return err
	}
	out, err := s.Store.PreviewRecordDates(r.Context(), p.ID, id, in)
	if err != nil {
		return err
	}
	writeJSON(w, 200, out)
	return nil
}

func (s *Server) applyRecordDates(w http.ResponseWriter, r *http.Request, p core.Project) error {
	id, err := pathID(r, "rec")
	if err != nil {
		return err
	}
	var in struct {
		Fields core.RecordPatch `json:"fields"`
		Token  string           `json:"token"`
	}
	if err = decode(r, &in); err != nil {
		return err
	}
	if in.Token == "" {
		return invalid("the date preview token is required")
	}
	out, err := s.Store.ApplyRecordDates(r.Context(), p.ID, id, in.Fields, in.Token)
	if err != nil {
		return err
	}
	s.Vault.Request(p.ID)
	writeJSON(w, 200, out)
	return nil
}

func (s *Server) recordHistory(w http.ResponseWriter, r *http.Request, p core.Project) error {
	var id int64
	if r.PathValue("rec") != "" {
		var err error
		id, err = pathID(r, "rec")
		if err != nil {
			return err
		}
	}
	history, err := s.Store.RecordHistory(r.Context(), p.ID, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"history": list(history)})
	return nil
}

func (s *Server) previewCalendar(w http.ResponseWriter, r *http.Request, p core.Project) error {
	var in struct {
		Weekend  []int    `json:"weekend"`
		Holidays []string `json:"holidays"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	p.Weekend, p.Holidays = in.Weekend, in.Holidays
	preview, err := s.Store.PreviewCalendar(r.Context(), p)
	if err != nil {
		return err
	}
	writeJSON(w, 200, preview)
	return nil
}
