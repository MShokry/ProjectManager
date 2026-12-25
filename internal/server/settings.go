package server

import (
	"context"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"

	"projectmanager/internal/agent"
)

type settings struct {
	SetupBudget float64 `json:"setup_budget_usd"`
	UpdateCheck string  `json:"update_check"`
	Model       string  `json:"model"`
	Effort      string  `json:"effort"`
	Budget      float64 `json:"max_budget_usd"`
	Lang        string  `json:"language"`
	Focused     int64   `json:"focused_project"`
	RootExample string  `json:"root_example"`
	DocsExample string  `json:"docs_example"`
}

func (s *Server) settings(ctx context.Context) (settings, error) {
	defaults := []struct{ key, def string }{
		{"model", agent.DefaultModel}, {"effort", agent.DefaultEffort}, {"max_budget_usd", agent.DefaultBudget},
		{"setup_budget_usd", "1.00"}, {"update_check", "on"}, {"language", "en"}, {"focused_project", "0"},
	}
	v := map[string]string{}
	for _, d := range defaults {
		got, err := s.Store.Setting(ctx, d.key)
		if err != nil {
			return settings{}, err
		}
		if got == "" {
			got = d.def
		}
		v[d.key] = got
	}
	out := settings{UpdateCheck: v["update_check"], Model: v["model"], Effort: v["effort"], Lang: v["language"],
		RootExample: filepath.Join(s.ProjectsDir, "example-project"),
		DocsExample: filepath.Join(s.UserHome, "Documents", "Project files")}
	out.Budget, _ = strconv.ParseFloat(v["max_budget_usd"], 64) // only valid numbers are stored
	out.SetupBudget, _ = strconv.ParseFloat(v["setup_budget_usd"], 64)
	out.Focused, _ = strconv.ParseInt(v["focused_project"], 10, 64)
	return out, nil
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) error {
	v, err := s.settings(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, v)
	return nil
}

var modelPattern = regexp.MustCompile(`^[a-z][a-z0-9.\[\]-]{0,63}$`)

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		SetupBudget *float64 `json:"setup_budget_usd"`
		UpdateCheck *string  `json:"update_check"`
		Model       *string  `json:"model"`
		Effort      *string  `json:"effort"`
		Budget      *float64 `json:"max_budget_usd"`
		Lang        *string  `json:"language"`
		Focused     *int64   `json:"focused_project"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	set := map[string]string{}
	if in.UpdateCheck != nil {
		if *in.UpdateCheck != "on" && *in.UpdateCheck != "off" {
			return invalid("update_check must be on or off")
		}
		set["update_check"] = *in.UpdateCheck
	}
	if in.Model != nil {
		if !modelPattern.MatchString(*in.Model) {
			return invalid("unknown model name")
		}
		set["model"] = *in.Model
	}
	if in.Effort != nil {
		if !slices.Contains([]string{"low", "medium", "high"}, *in.Effort) {
			return invalid("effort must be low, medium or high")
		}
		set["effort"] = *in.Effort
	}
	if in.Budget != nil {
		if !(*in.Budget >= 0.05 && *in.Budget <= 10) {
			return invalid("the cost cap must be between 0.05 and 10 USD")
		}
		set["max_budget_usd"] = strconv.FormatFloat(*in.Budget, 'f', 2, 64)
	}
	if in.SetupBudget != nil {
		if !(*in.SetupBudget >= 0.05 && *in.SetupBudget <= 10) {
			return invalid("the setup cost cap must be between 0.05 and 10 USD")
		}
		set["setup_budget_usd"] = strconv.FormatFloat(*in.SetupBudget, 'f', 2, 64)
	}
	if in.Lang != nil {
		if *in.Lang != "en" && *in.Lang != "ar" {
			return invalid("language must be en or ar")
		}
		set["language"] = *in.Lang
	}
	ctx := detached(r.Context())
	if in.Focused != nil {
		if err := s.focus(ctx, *in.Focused); err != nil {
			return err
		}
	}
	for k, v := range set {
		if err := s.Store.SetSetting(ctx, k, v); err != nil {
			return err
		}
	}
	return s.getSettings(w, r.WithContext(ctx))
}

// probe checks the CLI at most twice a minute; it starts processes.
func (s *Server) probe(ctx context.Context) (agent.Health, error) {
	path, err := s.Store.Setting(ctx, "claude_path")
	if err != nil {
		return agent.Health{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// A failed check is repeated soon, so a fix shows up quickly.
	keep := 30 * time.Second
	if !s.health.Usable() || !s.health.LoggedIn {
		keep = 3 * time.Second
	}
	if time.Since(s.healthAt) > keep {
		s.mu.Unlock()
		h := agent.Probe(detached(ctx), path)
		s.mu.Lock()
		s.health, s.healthAt = h, time.Now()
	}
	return s.health, nil
}

func (s *Server) getHealth(w http.ResponseWriter, r *http.Request) error {
	h, err := s.probe(r.Context())
	if err != nil {
		return err
	}
	ocr := s.OCR
	ocr.Languages = list(ocr.Languages)
	writeJSON(w, 200, map[string]any{"version": s.Version, "agent": h, "ocr": ocr})
	return nil
}
