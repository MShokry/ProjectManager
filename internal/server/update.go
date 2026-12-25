package server

import (
	"context"
	"log"
	"net/http"
	"time"

	"projectmanager/internal/update"
)

type updateStatus struct {
	Version   string        `json:"version"`
	Enabled   bool          `json:"enabled"`
	Automatic bool          `json:"automatic"`
	Available *update.Offer `json:"available"`
	Dismissed bool          `json:"dismissed"`
}

func (s *Server) updateStatus(ctx context.Context) (updateStatus, error) {
	v := updateStatus{Version: s.Version, Enabled: s.Updater.Enabled()}
	setting, err := s.Store.Setting(ctx, "update_check")
	if err != nil {
		return v, err
	}
	v.Automatic = setting != "off"
	s.updateState.Lock()
	offer := s.offer
	s.updateState.Unlock()
	if offer != nil {
		dismissed, err := s.Store.Setting(ctx, "update_dismissed")
		if err != nil {
			return v, err
		}
		v.Dismissed = offer.Version == dismissed
		if !v.Dismissed {
			v.Available = offer
		}
	}
	return v, nil
}

func (s *Server) getUpdate(w http.ResponseWriter, r *http.Request) error {
	v, err := s.updateStatus(r.Context())
	if err == nil {
		writeJSON(w, 200, v)
	}
	return err
}

// LoadUpdate restores a previously verified offer before the server starts.
func (s *Server) LoadUpdate(ctx context.Context) {
	if !s.Updater.Enabled() {
		return
	}
	data, err := s.Store.Setting(ctx, "update_offer")
	if err == nil {
		s.offer, err = s.Updater.Cached(s.Version, data)
	}
	if err != nil {
		log.Printf("load saved update offer: %v", err)
	}
}

func (s *Server) runCheck(ctx context.Context, manual bool) error {
	if !s.Updater.Enabled() || !update.ValidVersion(s.Version) {
		if manual {
			_, err := s.Updater.Check(ctx, s.Version)
			return err
		}
		return nil
	}
	if !s.updateOperation.TryLock() {
		if manual {
			return conflict("an update operation is already running")
		}
		return nil
	}
	defer s.updateOperation.Unlock()
	if !manual {
		enabled, err := s.Store.Setting(ctx, "update_check")
		if err != nil || enabled == "off" {
			return err
		}
		last, err := s.Store.Setting(ctx, "update_last_check")
		if err != nil {
			return err
		}
		if at, err := time.Parse(time.RFC3339, last); err == nil && time.Since(at) < 24*time.Hour {
			return nil
		}
	}
	if err := s.Store.SetSetting(ctx, "update_last_check", time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	offer, err := s.Updater.Check(ctx, s.Version)
	if err == nil {
		s.updateState.Lock()
		s.offer = offer
		s.updateState.Unlock()
		err = s.Store.SetSetting(ctx, "update_offer", offer.Signed())
	}
	return err
}

// CheckUpdates checks at startup and after a day has elapsed, including across restarts.
func (s *Server) CheckUpdates(ctx context.Context) {
	if !s.Updater.Enabled() || !update.ValidVersion(s.Version) {
		return
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := s.runCheck(ctx, false); err != nil && ctx.Err() == nil {
			log.Printf("daily update check: %v", err)
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

func updateError(code string, err error) error {
	if api, ok := err.(*apiError); ok {
		return api
	}
	log.Printf("%s: %v", code, err)
	return &apiError{502, code, err.Error()}
}

func (s *Server) checkUpdate(w http.ResponseWriter, r *http.Request) error {
	if err := s.runCheck(r.Context(), true); err != nil {
		return updateError("update_check_failed", err)
	}
	return s.getUpdate(w, r)
}

func (s *Server) dismissUpdate(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Version string `json:"version"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	s.updateState.Lock()
	defer s.updateState.Unlock()
	if s.offer == nil || s.offer.Version != in.Version {
		return conflict("this update is no longer offered")
	}
	if err := s.Store.SetSetting(detached(r.Context()), "update_dismissed", in.Version); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) applyUpdate(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Version string `json:"version"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if !s.applying.TryLock() {
		return conflict("pm is busy; try the update again when it is idle")
	}
	defer s.applying.Unlock()
	if s.restarting {
		return conflict("pm is restarting")
	}
	if s.Agent != nil && s.Agent.AnyBusy() {
		return &apiError{409, "update_busy", "wait for the running question to finish before updating"}
	}
	if i, ok := s.Ingestor.(interface{ Busy() bool }); ok && i.Busy() {
		return &apiError{409, "update_busy", "wait for documents to finish being read before updating"}
	}
	if !s.updateOperation.TryLock() {
		return conflict("an update operation is already running")
	}
	defer s.updateOperation.Unlock()
	v, err := s.updateStatus(r.Context())
	if err != nil {
		return err
	}
	if s.Restart == nil || v.Available == nil || v.Available.Version != in.Version {
		return conflict("this update is no longer offered")
	}
	// Once approved, finish even if the browser closes.
	ctx, cancel := context.WithTimeout(detached(r.Context()), 16*time.Minute)
	defer cancel()
	go func() {
		select {
		case <-s.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	if err := s.Updater.Apply(ctx, *v.Available, s.PMPath, s.Home, s.Store.Backup); err != nil {
		return updateError("update_apply_failed", err)
	}
	s.restarting = true
	writeJSON(w, 202, map[string]bool{"restarting": true})
	s.Restart()
	return nil
}
