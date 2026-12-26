package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"projectmanager/internal/clock"
	"projectmanager/internal/core"
	"projectmanager/internal/ground"
	"projectmanager/internal/insight"
	"projectmanager/internal/mcpserver"
)

// Limits of section 6 and 10 of the architecture.
const (
	MaxRunning       = 2
	MaxSessionTurns  = 20
	MaxContextTokens = 60000
	DefaultModel     = "sonnet"
	DefaultEffort    = "low"
	DefaultBudget    = "0.50"
	defaultTimeout   = 180 * time.Second
	defaultKillDelay = 3 * time.Second
)

// ErrBusy means the scope already has a running turn, or two turns are running.
var ErrBusy = fmt.Errorf("%w: the agent is busy; wait for the current answer or cancel it", core.ErrConflict)

// ErrUnavailable means the CLI cannot be used; the message says how to fix it.
var ErrUnavailable = errors.New("agent unavailable")

var (
	errCancelled = errors.New("cancelled by the user")
	errTimeout   = errors.New("timed out")
	errMCP       = errors.New("tool server failed")
	errTool      = errors.New("a run without tools used one")
)

// Config is what the manager needs.
type Config struct {
	Store     core.Store
	Home      string // data folder
	PMPath    string // this executable, started by claude as the tool server
	Timeout   time.Duration
	KillDelay time.Duration
	OnDone    func(scope int64) // called after a turn is saved
}

// Run is one question in progress.
type Run struct {
	TurnID string
	Scope  int64

	mu      sync.Mutex
	acts    []Activity
	done    *core.Turn
	changed chan struct{}
	cancel  context.CancelCauseFunc
}

// Next returns the activities from index i, the finished turn if there is one,
// and a channel that closes on the next change.
func (r *Run) Next(i int) ([]Activity, *core.Turn, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var acts []Activity
	if i < len(r.acts) {
		acts = append(acts, r.acts[i:]...)
	}
	return acts, r.done, r.changed
}

func (r *Run) update(fn func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn()
	close(r.changed)
	r.changed = make(chan struct{})
}

// Manager starts and tracks turns.
type Manager struct {
	cfg Config
	ctx context.Context
	end context.CancelFunc
	wg  sync.WaitGroup

	mu       sync.Mutex
	runs     map[string]*Run // by turn id
	busy     map[int64]bool
	versions map[string]string // path+mtime -> version
	maps     map[string]uint32 // session -> sum of the last map sent
}

// NewManager returns a manager. Close stops it.
func NewManager(cfg Config) *Manager {
	if cfg.Timeout == 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.KillDelay == 0 {
		cfg.KillDelay = defaultKillDelay
	}
	ctx, end := context.WithCancel(context.Background())
	return &Manager{cfg: cfg, ctx: ctx, end: end, runs: map[string]*Run{}, busy: map[int64]bool{}, versions: map[string]string{}, maps: map[string]uint32{}}
}

// Close cancels running turns and waits until their processes are gone.
func (m *Manager) Close() {
	m.mu.Lock()
	m.end()
	m.mu.Unlock()
	m.wg.Wait()
}

// Run returns a turn that is still in progress.
func (m *Manager) Run(turnID string) (*Run, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[turnID]
	return r, ok
}

func (m *Manager) AnyBusy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.busy) != 0
}

// Busy reports whether the scope has a running turn.
func (m *Manager) Busy(scope int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.busy[scope]
}

// Cancel stops a running turn. It reports whether there was one.
func (m *Manager) Cancel(turnID string) bool {
	r, ok := m.Run(turnID)
	if ok {
		r.cancel(errCancelled)
	}
	return ok
}

func (m *Manager) reserve(scope int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return fmt.Errorf("%w: the program is stopping", ErrUnavailable)
	}
	if m.busy[scope] || len(m.busy) >= MaxRunning {
		return ErrBusy
	}
	m.busy[scope] = true
	m.wg.Add(1)
	return nil
}

func (m *Manager) release(scope int64, turnID string) {
	m.free(scope, turnID)
	m.wg.Done()
}

// free lets the scope take its next question. Close still waits until release.
func (m *Manager) free(scope int64, turnID string) {
	m.mu.Lock()
	delete(m.busy, scope)
	delete(m.runs, turnID)
	m.mu.Unlock()
}

// Reset makes the next question of a scope start a new session.
func (m *Manager) Reset(ctx context.Context, scope int64) error {
	if err := m.reserve(scope); err != nil {
		return err
	}
	defer m.release(scope, "")
	if _, err := m.cfg.Store.ActiveSession(ctx, scope); errors.Is(err, core.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	_, err := m.newSession(ctx, scope, m.setting(ctx, "model", DefaultModel), "")
	return err
}

func (m *Manager) setting(ctx context.Context, key, def string) string {
	v, err := m.cfg.Store.Setting(ctx, key)
	if err != nil {
		log.Printf("read setting %s: %v", key, err)
	}
	if v == "" {
		return def
	}
	return v
}

// claude returns a usable CLI path.
func (m *Manager) claude(ctx context.Context) (string, error) {
	path, err := Find(m.setting(ctx, "claude_path", ""))
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	key := path
	if st, err := os.Stat(path); err == nil {
		key += st.ModTime().String()
	}
	m.mu.Lock()
	v := m.versions[key]
	m.mu.Unlock()
	if v == "" {
		if v, err = Version(ctx, path); err != nil {
			return "", fmt.Errorf("%w: claude did not start: %v", ErrUnavailable, err)
		}
		m.mu.Lock()
		m.versions[key] = v
		m.mu.Unlock()
	}
	if !VersionAtLeast(v, MinVersion) {
		return "", fmt.Errorf("%w: claude %s is too old, %s or newer is needed. Run `claude update`", ErrUnavailable, v, MinVersion)
	}
	return path, nil
}

func (m *Manager) newSession(ctx context.Context, scope int64, model, historyID string) (core.Session, error) {
	instructions, err := Instructions(ctx, m.cfg.Store, scope)
	if err != nil {
		return core.Session{}, err
	}
	s := core.Session{ID: uuid.NewString(), Scope: scope, Model: model, PromptVersion: promptVersion(instructions), HistoryID: historyID}
	if s.HistoryID == "" {
		s.HistoryID = s.ID
	}
	return s, m.cfg.Store.StartSession(ctx, s)
}

// session returns the active session, or a new one if it must be replaced.
func (m *Manager) session(ctx context.Context, scope int64, model string) (core.Session, string, error) {
	s, err := m.cfg.Store.ActiveSession(ctx, scope)
	if errors.Is(err, core.ErrNotFound) {
		next, err := m.newSession(ctx, scope, model, "")
		return next, "", err
	}
	if err != nil {
		return s, "", err
	}
	instructions, err := Instructions(ctx, m.cfg.Store, scope)
	if err != nil {
		return s, "", err
	}
	if s.Turns >= MaxSessionTurns || s.ContextTokens > MaxContextTokens || s.Model != model || s.PromptVersion != promptVersion(instructions) {
		next, err := m.newSession(ctx, scope, model, s.HistoryID)
		return next, s.HistoryID, err
	}
	return s, "", nil
}

// Start saves a turn and answers it in the background.
func (m *Manager) Start(ctx context.Context, scope int64, question string) (string, error) {
	path, err := m.claude(ctx)
	if err != nil {
		return "", err
	}
	if err := m.reserve(scope); err != nil {
		return "", err
	}
	model := m.setting(ctx, "model", DefaultModel)
	sess, carry, err := m.session(ctx, scope, model)
	if err != nil {
		m.release(scope, "")
		return "", err
	}
	t := core.Turn{ID: uuid.NewString(), SessionID: sess.ID, Scope: scope, Question: question, Status: "running",
		Citations: []core.Citation{}, CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	if err := m.cfg.Store.CreateTurn(ctx, t); err != nil {
		m.release(scope, "")
		return "", err
	}
	runCtx, cancel := context.WithCancelCause(m.ctx)
	r := &Run{TurnID: t.ID, Scope: scope, changed: make(chan struct{}), cancel: cancel}
	m.mu.Lock()
	m.runs[t.ID] = r
	m.mu.Unlock()
	go m.answer(runCtx, r, path, sess, carry, t)
	return t.ID, nil
}

// turnState accumulates what the runs of one turn cost.
type turnState struct {
	sess          core.Session
	carry         string
	costTotal     float64 // last total reported by the CLI
	contextTokens int
}

func (s *turnState) add(t *core.Turn, o outcome) {
	if o.contextTokens > 0 {
		s.contextTokens = o.contextTokens
	}
	if !o.sawResult {
		return
	}
	d := o.totalCost - s.costTotal
	if d < 0 {
		d = o.totalCost
	}
	t.CostUSD += d
	s.costTotal = o.totalCost
	t.InputTokens += o.usage.Input + o.usage.CacheCreation
	t.CacheReadTokens += o.usage.CacheRead
	t.OutputTokens += o.usage.Output
}

func (m *Manager) answer(ctx context.Context, r *Run, path string, sess core.Session, carry string, t core.Turn) {
	defer m.wg.Done()
	defer r.cancel(nil)
	st := &turnState{sess: sess, carry: carry, costTotal: sess.CostTotal, contextTokens: sess.ContextTokens}

	ctx, stop := context.WithTimeoutCause(ctx, m.cfg.Timeout, errTimeout)
	defer stop()
	if err := m.ask(ctx, r, path, st, &t); err != nil {
		if ctx.Err() != nil {
			err = m.stopped(ctx)
		}
		var visible *turnError
		if !errors.As(err, &visible) {
			log.Printf("turn %s failed: %v", t.ID, err)
			err = &turnError{"internal", "The answer could not be checked.", err}
		}
		t.Status, t.Answer, t.Citations = "error", "", []core.Citation{}
		if errors.Is(err, errCancelled) || m.ctx.Err() != nil {
			t.Status = "cancelled"
		}
		t.Error = err.Error()
	}
	t.FinishedAt = time.Now().UTC().Format(time.RFC3339)

	// The turn is saved even when it was cancelled.
	save, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := m.cfg.Store.FinishTurn(save, t, st.contextTokens, st.costTotal); err != nil {
		log.Printf("save turn %s: %v", t.ID, err)
		t.Status, t.Error = "error", "save|The answer could not be saved."
		t.Answer, t.Citations = "", []core.Citation{}
	}
	// Free the scope first: a caller that sees the answer may ask again at once.
	m.free(r.Scope, t.ID)
	done := t
	r.update(func() { r.done = &done })
	if m.cfg.OnDone != nil {
		m.cfg.OnDone(r.Scope)
	}
}

// turnError is stored as "code|message" so the interface can translate it.
type turnError struct {
	code, msg string
	cause     error
}

func (e *turnError) Error() string { return e.code + "|" + e.msg }
func (e *turnError) Unwrap() error { return e.cause }

func errorCode(err error) string {
	var e *turnError
	if errors.As(err, &e) {
		return e.code
	}
	return ""
}

func (m *Manager) projects(ctx context.Context, scope int64) ([]int64, error) {
	if scope != 0 {
		return []int64{scope}, nil
	}
	list, err := m.cfg.Store.Projects(ctx, false)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(list))
	for i, p := range list {
		ids[i] = p.ID
	}
	return ids, nil
}

func (m *Manager) pending(ctx context.Context, scope int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	if scope == 0 {
		return out, nil
	}
	list, err := m.cfg.Store.Proposals(ctx, scope, "pending")
	for _, p := range list {
		out[p.ID] = true
	}
	return out, err
}

// ask runs the CLI, checks the answer and fills the turn.
func (m *Manager) ask(ctx context.Context, r *Run, path string, st *turnState, t *core.Turn) error {
	ids, err := m.projects(ctx, r.Scope)
	if err != nil {
		return err
	}
	before, err := m.pending(ctx, r.Scope)
	if err != nil {
		return err
	}
	out, err := m.fresh(ctx, r, path, st, t)
	if err != nil {
		return err
	}
	check := func(raw string) (ground.Result, error) {
		now, err := m.pending(ctx, r.Scope)
		if err != nil {
			return ground.Result{}, err
		}
		proposed := false
		for id := range now {
			proposed = proposed || !before[id]
		}
		return ground.Check(ctx, m.cfg.Store, st.sess.ID, ids, r.Scope == 0, proposed, t.Question, raw)
	}
	t.RawAnswer = out.result
	res, err := check(out.result)
	if err != nil {
		return err
	}
	if res.Status == ground.Refused {
		again, err := m.invoke(ctx, r, path, st.sess, t, true, retryPrompt)
		st.add(t, again)
		switch {
		case errors.Is(err, errCancelled), errors.Is(err, errTimeout):
			return err
		case errorCode(err) == "usage_limit":
			return err
		case err != nil: // keep the refusal
			log.Printf("retry of turn %s: %v", t.ID, err)
		default:
			t.RawAnswer = again.result
			if res, err = check(again.result); err != nil {
				return err
			}
		}
	}
	t.Status, t.Answer, t.Citations, t.Removed = res.Status, res.Answer, res.Citations, res.Removed
	return nil
}

// fresh asks the question. If the CLI no longer has the conversation, it starts
// it again once in a new session with a fresh retrieval history.
func (m *Manager) fresh(ctx context.Context, r *Run, path string, st *turnState, t *core.Turn) (outcome, error) {
	resume := st.sess.Turns > 0
	for attempt := 0; ; attempt++ {
		question := t.Question
		if !resume && st.carry != "" {
			prev, err := m.cfg.Store.SessionHistory(ctx, r.Scope, st.carry, 3)
			if err != nil {
				return outcome{}, err
			}
			question = history(prev) + question
		}
		pmap, sum, err := m.projectMap(ctx, r.Scope, st.sess.ID, t.ID)
		if err != nil {
			return outcome{}, err
		}
		out, err := m.invoke(ctx, r, path, st.sess, t, resume, pmap+question)
		if err == nil && pmap != "" {
			m.mu.Lock()
			m.maps[st.sess.ID] = sum
			m.mu.Unlock()
		}
		if attempt == 0 {
			switch {
			case resume && errorCode(err) == "lost_session":
				next := core.Session{ID: uuid.NewString(), Scope: st.sess.Scope, Model: st.sess.Model, PromptVersion: st.sess.PromptVersion, HistoryID: st.sess.HistoryID}
				if err := m.cfg.Store.ReplaceTurnSession(ctx, *t, next); err != nil {
					return outcome{}, err
				}
				st.carry = st.sess.HistoryID
				t.SessionID = next.ID
				st.sess, st.costTotal, st.contextTokens, resume = next, 0, 0, false
				continue
			case !resume && errorCode(err) == "session_in_use":
				resume = true
				continue
			}
		}
		st.add(t, out)
		return out, err
	}
}

type mcpServer struct {
	Command    string            `json:"command"`
	Args       []string          `json:"args"`
	Env        map[string]string `json:"env"`
	AlwaysLoad bool              `json:"alwaysLoad"`
}

// arguments builds the command line of section 6.
func arguments(model, effort, budget, mcpFile, promptFile, sessionID string, portfolio, resume bool) []string {
	var tools []string
	for _, n := range mcpserver.ToolNames(portfolio) {
		tools = append(tools, mcpserver.Prefix+n)
	}
	args := []string{"-p", "--output-format", "stream-json", "--verbose",
		"--model", model, "--effort", effort,
		"--tools", "", "--disable-slash-commands",
		"--strict-mcp-config", "--mcp-config", mcpFile,
		"--allowedTools", strings.Join(tools, ","),
		"--permission-mode", "dontAsk", "--permission-prompts", "none",
		"--setting-sources", "",
		"--settings", `{"autoMemoryEnabled":false,"enableArtifact":false,"disableClaudeAiConnectors":true}`,
		"--system-prompt-file", promptFile, "--max-turns", "20", "--max-budget-usd", budget}
	if resume {
		return append(args, "--resume", sessionID)
	}
	return append(args, "--session-id", sessionID)
}

// invoke runs the CLI once with question on standard input.
func (m *Manager) invoke(ctx context.Context, r *Run, path string, sess core.Session, t *core.Turn, resume bool, question string) (outcome, error) {
	portfolio := r.Scope == 0
	name := "portfolio"
	if !portfolio {
		name = strconv.FormatInt(r.Scope, 10)
	}
	// The working folder is always empty, so no project settings load.
	dir := filepath.Join(m.cfg.Home, "agent", name)
	runDir := filepath.Join(m.cfg.Home, "run")
	if err := os.RemoveAll(dir); err != nil {
		return outcome{}, fmt.Errorf("empty the agent folder: %w", err)
	}
	for _, d := range []string{dir, runDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return outcome{}, fmt.Errorf("create the agent folder: %w", err)
		}
	}
	mcpArgs := []string{"mcp", "--portfolio"}
	if !portfolio {
		mcpArgs = []string{"mcp", "--project", name}
	}
	conf, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"pm": mcpServer{
		Command: m.cfg.PMPath, Args: mcpArgs, AlwaysLoad: true,
		Env: map[string]string{"PM_SESSION_ID": sess.ID, "PM_TURN_ID": t.ID, "PM_HOME": m.cfg.Home},
	}}})
	if err != nil {
		return outcome{}, err
	}
	mcpFile := filepath.Join(runDir, t.ID+".mcp.json")
	promptFile := filepath.Join(runDir, t.ID+".prompt.txt")
	defer os.Remove(mcpFile)
	defer os.Remove(promptFile)
	if err := os.WriteFile(mcpFile, conf, 0o600); err != nil {
		return outcome{}, fmt.Errorf("write the tool config: %w", err)
	}
	instructions, err := Instructions(ctx, m.cfg.Store, r.Scope)
	if err != nil {
		return outcome{}, err
	}
	if err := os.WriteFile(promptFile, []byte(SystemPrompt(portfolio, instructions)), 0o600); err != nil {
		return outcome{}, fmt.Errorf("write the prompt: %w", err)
	}
	args := arguments(sess.Model, m.setting(ctx, "effort", DefaultEffort), m.setting(ctx, "max_budget_usd", DefaultBudget),
		mcpFile, promptFile, sess.ID, portfolio, resume)

	onActivity := func(a Activity) { r.update(func() { r.acts = append(r.acts, a) }) }
	return m.exec(ctx, path, args, dir, question, onActivity)
}

// projectMap returns the map to send with a question: on the first question of
// a session and again when it changes. Its lines are logged as shown, so their
// refs can be cited.
func (m *Manager) projectMap(ctx context.Context, scope int64, sessionID, turnID string) (string, uint32, error) {
	if scope == 0 {
		return "", 0, nil
	}
	project, err := m.cfg.Store.Project(ctx, scope)
	if err != nil {
		return "", 0, err
	}
	records, err := m.cfg.Store.AllRecords(ctx, scope)
	if err != nil {
		return "", 0, err
	}
	documents, err := m.cfg.Store.Documents(ctx, scope)
	if err != nil {
		return "", 0, err
	}
	text, lines := insight.ProjectMap(project, records, documents, clock.Today())
	if text == "" {
		return "", 0, nil
	}
	sum := crc32.ChecksumIEEE([]byte(text))
	m.mu.Lock()
	last, sent := m.maps[sessionID]
	m.mu.Unlock()
	if sent && last == sum {
		return "", sum, nil
	}
	var shown []core.Retrieval
	for _, l := range lines {
		if l.Ref != "" {
			shown = append(shown, core.Retrieval{SessionID: sessionID, TurnID: turnID, ProjectID: scope, Ref: l.Ref, Text: l.Text})
		}
	}
	if len(shown) > 0 {
		if err := m.cfg.Store.LogRetrievals(ctx, shown); err != nil {
			return "", 0, err
		}
	}
	return "Project map, made by the app (where to look; cite a record by its ref):\n" + text + "\nQuestion:\n", sum, nil
}
