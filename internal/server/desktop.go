package server

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"projectmanager/internal/core"
	"projectmanager/internal/desktop"
)

// pickFolder shows the system's folder dialog on this computer. A page cannot
// learn a full path by itself. Closing the page closes the dialog.
func (s *Server) pickFolder(w http.ResponseWriter, r *http.Request) error {
	if !s.picking.TryLock() {
		return conflict("a folder dialog is already open")
	}
	defer s.picking.Unlock()
	lang, err := s.Store.Setting(r.Context(), "language")
	if err != nil {
		return err
	}
	title := "Choose a folder"
	if lang == "ar" {
		title = "اختر مجلدا"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	go func() { // shutdown does not wait for the user
		select {
		case <-s.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	path, err := s.PickFolder(ctx, title)
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		path = ""
	case err != nil:
		return conflict(err.Error())
	}
	writeJSON(w, 200, map[string]string{"path": path})
	return nil
}

func (s *Server) vaultOpen(w http.ResponseWriter, r *http.Request, p core.Project) error {
	var in struct {
		With string `json:"with"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	dir := filepath.Join(p.RootDir, "vault")
	target := dir
	switch in.With {
	case "folder":
	case "obsidian":
		target = desktop.ObsidianURL(filepath.Join(dir, "Home.md"))
	default:
		return invalid("with must be folder or obsidian")
	}
	if s.Vault == nil {
		return conflict("the vault is not available")
	}
	if _, err := s.Vault.Now(r.Context(), p.ID); err != nil { // the folder may not exist yet
		return err
	}
	if err := s.Open(target); err != nil {
		if in.With == "obsidian" {
			return conflict("Obsidian did not open. Install it from obsidian.md, then try again")
		}
		return conflict("the folder did not open: " + dir)
	}
	writeJSON(w, 200, map[string]string{"folder": dir})
	return nil
}
