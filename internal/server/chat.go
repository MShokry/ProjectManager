package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"projectmanager/internal/agent"
	"projectmanager/internal/core"
	"projectmanager/internal/rc"
)

func (s *Server) vaultSync(w http.ResponseWriter, r *http.Request, p core.Project) error {
	if s.Vault == nil {
		return conflict("the vault is not available")
	}
	res, err := s.Vault.Now(r.Context(), p.ID)
	if err != nil {
		return err
	}
	writeJSON(w, 200, res)
	return nil
}

func (s *Server) remoteControl(w http.ResponseWriter, r *http.Request, p core.Project) error {
	path, err := s.Store.Setting(r.Context(), "claude_path")
	if err != nil {
		return err
	}
	health := agent.Probe(r.Context(), path)
	if !health.Usable() || !health.LoggedIn {
		return fmt.Errorf("%w: %s", agent.ErrUnavailable, health.Problem)
	}
	if health.AuthMethod != "claude.ai" && health.AuthMethod != "oauth" {
		return fmt.Errorf("%w: sign in with a Claude subscription to use Remote Control", agent.ErrUnavailable)
	}
	if err := os.MkdirAll(p.RootDir, 0o700); err != nil {
		return err
	}
	instructions, err := agent.Instructions(r.Context(), s.Store, p.ID)
	if err != nil {
		return err
	}
	plan, err := rc.Setup(rc.Options{Project: p, Instructions: instructions, Home: s.Home, PMPath: s.PMPath, Claude: health.Path})
	if err != nil {
		return err
	}
	if err := s.Launch(plan); err != nil {
		return conflict("the terminal did not open: " + userMessage(err) + ". Open a terminal and run: " + plan.Command)
	}
	writeJSON(w, 200, map[string]any{"terminal_opened": true, "command": plan.Command, "folder": plan.Folder})
	return nil
}

// scope reads {scope}: a project id or "portfolio" (0).
func (s *Server) scope(r *http.Request) (int64, error) {
	if r.PathValue("scope") == "portfolio" {
		return 0, nil
	}
	id, err := strconv.ParseInt(r.PathValue("scope"), 10, 64)
	if err != nil || id <= 0 {
		return 0, core.ErrNotFound
	}
	if _, err := s.Store.Project(r.Context(), id); err != nil {
		return 0, err
	}
	return id, nil
}

func (s *Server) getChat(w http.ResponseWriter, r *http.Request) error {
	scope, err := s.scope(r)
	if err != nil {
		return err
	}
	limit, err := intParam(r, "limit", 50, 1, 200)
	if err != nil {
		return err
	}
	var session *core.Session
	v, err := s.Store.ActiveSession(r.Context(), scope)
	switch {
	case err == nil:
		session = &v
	case !errors.Is(err, core.ErrNotFound):
		return err
	}
	turns, err := s.Store.Turns(r.Context(), scope, limit)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"session": session, "turns": list(turns)})
	return nil
}

func (s *Server) postChat(w http.ResponseWriter, r *http.Request) error {
	scope, err := s.scope(r)
	if err != nil {
		return err
	}
	var in struct {
		Question string `json:"question"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	q := strings.TrimSpace(in.Question)
	if n := len([]rune(q)); n < 1 || n > 4000 {
		return invalid("the question must have 1 to 4,000 characters")
	}
	id, err := s.Agent.Start(detached(r.Context()), scope, q)
	if err != nil {
		return err
	}
	writeJSON(w, 202, map[string]string{"turn_id": id})
	return nil
}

func (s *Server) resetChat(w http.ResponseWriter, r *http.Request) error {
	scope, err := s.scope(r)
	if err != nil {
		return err
	}
	if err := s.Agent.Reset(detached(r.Context()), scope); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) cancelTurn(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("turn")
	if !s.Agent.Cancel(id) {
		if _, err := s.Store.Turn(r.Context(), id); err != nil {
			return err
		}
	}
	w.WriteHeader(204)
	return nil
}

func sendEvent(w http.ResponseWriter, name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b)
	return err
}

// events streams the activity of a turn and then the checked result. A new
// connection gets the activity from the start.
func (s *Server) events(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("turn")
	run, running := s.Agent.Run(id)
	var stored core.Turn
	if !running {
		// The manager saves a turn before it forgets it, so the store is current.
		var err error
		if stored, err = s.Store.Turn(r.Context(), id); err != nil {
			return err
		}
		if stored.Status == "running" {
			stored.Status, stored.Error = "error", "restart|The program restarted before the answer was ready."
		}
		if stored.Citations == nil {
			stored.Citations = []core.Citation{}
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	flush := http.NewResponseController(w)
	w.WriteHeader(200)
	// From here on errors mean the browser left; there is nothing to report.
	if !running {
		if sendEvent(w, "done", stored) == nil {
			_ = flush.Flush()
		}
		return nil
	}
	ping := time.NewTicker(s.ping)
	defer ping.Stop()
	sent := 0
	for {
		acts, done, changed := run.Next(sent)
		for _, a := range acts {
			if sendEvent(w, "activity", a) != nil {
				return nil
			}
		}
		sent += len(acts)
		if done != nil {
			if sendEvent(w, "done", done) == nil {
				_ = flush.Flush()
			}
			return nil
		}
		if flush.Flush() != nil {
			return nil
		}
		select {
		case <-changed:
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return nil
			}
		case <-r.Context().Done():
			return nil
		case <-s.stop:
			return nil
		}
	}
}
