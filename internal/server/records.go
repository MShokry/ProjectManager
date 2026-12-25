package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"projectmanager/internal/core"
)

func checkDate(v, name string) error {
	if v == "" {
		return nil
	}
	if _, err := time.Parse("2006-01-02", v); err != nil {
		return invalid("%s must be a date like 2026-01-31", name)
	}
	return nil
}

func (s *Server) listRecords(w http.ResponseWriter, r *http.Request, p core.Project) error {
	q := r.URL.Query()
	f := core.RecordFilter{ProjectID: p.ID, Kind: q.Get("kind"), Status: q.Get("status"), Owner: q.Get("owner"),
		DueBefore: q.Get("due_before"), Text: q.Get("q"), Limit: 500}
	if f.Kind != "" && core.Statuses[f.Kind] == nil {
		return invalid("unknown kind %q", f.Kind)
	}
	if err := checkDate(f.DueBefore, "due_before"); err != nil {
		return err
	}
	var rs []core.Record
	var err error
	if q.Get("links") != "" {
		// What a form can link to is never cut off at the list limit.
		if rs, err = s.Store.AllRecords(r.Context(), p.ID); err == nil {
			rs = slices.DeleteFunc(rs, func(x core.Record) bool { return !linkKinds[x.Kind] })
		}
	} else {
		rs, err = s.Store.Records(r.Context(), f)
	}
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"records": list(rs)})
	return nil
}

var linkKinds = map[string]bool{"milestone": true, "deliverable": true, "obligation": true, "payment": true, "change": true}

// patch reads a RecordPatch; the store validates the values.
func patch(r *http.Request) (core.RecordPatch, error) {
	var p core.RecordPatch
	if err := decode(r, &p); err != nil {
		return p, err
	}
	for _, v := range []*string{p.Title, p.Owner} {
		if v != nil && len([]rune(*v)) > 500 {
			return p, invalid("title and owner are limited to 500 characters")
		}
	}
	return p, nil
}

func (s *Server) createRecord(w http.ResponseWriter, r *http.Request, p core.Project) error {
	in, err := patch(r)
	if err != nil {
		return err
	}
	rec, err := s.Store.CreateRecord(r.Context(), p.ID, in)
	if err != nil {
		return err
	}
	s.Vault.Request(p.ID)
	writeJSON(w, 201, rec)
	return nil
}

func (s *Server) getRecord(w http.ResponseWriter, r *http.Request, p core.Project) error {
	id, err := pathID(r, "rec")
	if err != nil {
		return err
	}
	rec, err := s.Store.Record(r.Context(), p.ID, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, rec)
	return nil
}

func (s *Server) patchRecord(w http.ResponseWriter, r *http.Request, p core.Project) error {
	id, err := pathID(r, "rec")
	if err != nil {
		return err
	}
	in, err := patch(r)
	if err != nil {
		return err
	}
	rec, err := s.Store.UpdateRecord(r.Context(), p.ID, id, in)
	if err != nil {
		return err
	}
	s.Vault.Request(p.ID)
	writeJSON(w, 200, rec)
	return nil
}

func (s *Server) deleteRecord(w http.ResponseWriter, r *http.Request, p core.Project) error {
	id, err := pathID(r, "rec")
	if err != nil {
		return err
	}
	if err := s.Store.DeleteRecord(r.Context(), p.ID, id); err != nil {
		return err
	}
	s.Vault.Request(p.ID)
	w.WriteHeader(204)
	return nil
}

type approvalCard struct {
	core.Proposal
	Previous *core.Record `json:"previous,omitempty"`
}

func (s *Server) approvalCards(ctx context.Context, pid int64, status string) ([]approvalCard, error) {
	props, err := s.Store.Proposals(ctx, pid, status)
	if err != nil {
		return nil, err
	}
	cards := make([]approvalCard, 0, len(props))
	for _, p := range props {
		card := approvalCard{Proposal: p}
		if p.Action == "update" && p.Status == "pending" {
			previous, err := s.Store.Record(ctx, pid, p.RecordID)
			if err == nil {
				card.Previous = &previous
			} else if !errors.Is(err, core.ErrNotFound) {
				return nil, err
			}
		}
		cards = append(cards, card)
	}
	return cards, nil
}

func (s *Server) listProposals(w http.ResponseWriter, r *http.Request, p core.Project) error {
	status := r.URL.Query().Get("status")
	if status != "" && !slices.Contains([]string{"pending", "accepted", "rejected"}, status) {
		return invalid("status must be pending, accepted or rejected")
	}
	ps, err := s.approvalCards(r.Context(), p.ID, status)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"proposals": list(ps)})
	return nil
}

func (s *Server) decideProposal(w http.ResponseWriter, r *http.Request, p core.Project) error {
	id, err := pathID(r, "prop")
	if err != nil {
		return err
	}
	var in struct {
		Accept *bool `json:"accept"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Accept == nil {
		return invalid("accept is required")
	}
	prop, rec, err := s.Store.DecideProposal(detached(r.Context()), p.ID, id, *in.Accept)
	if err != nil {
		return err
	}
	out := map[string]any{"proposal": prop, "record": nil}
	if *in.Accept {
		out["record"] = rec
		s.Vault.Request(p.ID)
	}
	writeJSON(w, 200, out)
	return nil
}
