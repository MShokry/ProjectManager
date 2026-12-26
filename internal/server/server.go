// Package server is the local HTTP API and the dashboard. It listens on
// 127.0.0.1 only and accepts only the browser that was opened with its token.
package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"projectmanager/internal/agent"
	"projectmanager/internal/clock"
	"projectmanager/internal/core"
	"projectmanager/internal/desktop"
	"projectmanager/internal/rc"
	"projectmanager/internal/update"
	"projectmanager/internal/web"
)

const maxBody = 1 << 20

// Options wires the server to the rest of the program.
type Options struct {
	Store       core.Store
	Ingestor    core.Ingestor
	Vault       *Syncer
	Agent       *agent.Manager
	OCR         core.OCRInfo
	Home        string // data folder
	ProjectsDir string // parent of new project folders
	UserHome    string // never usable as a project folder
	PMPath      string
	Version     string
	Updater     *update.Client
	Restart     func()
	Token       string
	Launch      func(rc.Plan) error                                     // defaults to rc.Launch
	Today       func() string                                           // local date
	PickFolder  func(ctx context.Context, title string) (string, error) // defaults to desktop.PickFolder
	Open        func(target string) error                               // defaults to desktop.Open
}

// Server handles the API.
type Server struct {
	Options
	ping time.Duration

	updateOperation sync.Mutex
	updateState     sync.Mutex
	offer           *update.Offer
	applying        sync.RWMutex
	restarting      bool // guarded by applying

	picking  sync.Mutex // held while a folder dialog is open
	folderMu sync.Mutex // one change of the ignored folders at a time

	mailMu sync.Mutex // one change of a stored e-mail thread at a time
	itemMu sync.Mutex // one decision about an e-mail item at a time

	mu       sync.Mutex
	pair     pairing // guarded by mu
	port     int
	healthAt time.Time
	health   agent.Health
	stop     chan struct{}
	stopOnce sync.Once
}

// NewToken returns 32 random bytes as text.
func NewToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// New returns a server. SetPort must be called before it serves.
func New(o Options) *Server {
	if o.Launch == nil {
		o.Launch = rc.Launch
	}
	if o.PickFolder == nil {
		o.PickFolder = desktop.PickFolder
	}
	if o.Open == nil {
		o.Open = desktop.Open
	}
	if o.Today == nil {
		o.Today = clock.Today
	}
	return &Server{Options: o, ping: 15 * time.Second, stop: make(chan struct{})}
}

// SetPort tells the server which port it listens on.
func (s *Server) SetPort(p int) {
	s.mu.Lock()
	s.port = p
	s.mu.Unlock()
}

func (s *Server) listenPort() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.port
}

// Stop ends event streams so that the HTTP server can shut down.
func (s *Server) Stop() { s.stopOnce.Do(func() { close(s.stop) }) }

// HTTPServer returns a configured http.Server.
func (s *Server) HTTPServer() *http.Server {
	h := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	h.RegisterOnShutdown(s.Stop)
	return h
}

// Listen opens the loopback listener. Port 0 picks a free one.
func Listen(port int) (net.Listener, int, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return nil, 0, err
	}
	return l, l.Addr().(*net.TCPAddr).Port, nil
}

type apiError struct {
	status  int
	code    string
	message string
}

func (e *apiError) Error() string { return e.message }

func invalid(format string, a ...any) error {
	return &apiError{400, "invalid", fmt.Sprintf(format, a...)}
}

func conflict(msg string) error { return &apiError{409, "conflict", msg} }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write reply: %v", err)
	}
}

func userMessage(err error) string {
	msg := err.Error()
	for _, p := range []string{core.ErrInvalid.Error(), core.ErrConflict.Error(), agent.ErrUnavailable.Error()} {
		msg = strings.TrimPrefix(msg, p+": ")
	}
	return msg
}

func writeError(w http.ResponseWriter, err error) {
	var e *apiError
	var big *http.MaxBytesError
	switch {
	case errors.As(err, &e):
	case errors.As(err, &big):
		e = &apiError{400, "invalid", "the request is too large"}
	case errors.Is(err, core.ErrNotFound):
		e = &apiError{404, "not_found", "not found"}
	case errors.Is(err, core.ErrInvalid):
		e = &apiError{400, "invalid", userMessage(err)}
	case errors.Is(err, core.ErrConflict):
		e = &apiError{409, "conflict", userMessage(err)}
	case errors.Is(err, agent.ErrUnavailable):
		e = &apiError{503, "agent_unavailable", userMessage(err)}
	default:
		log.Printf("internal error: %v", err)
		e = &apiError{500, "internal", "something went wrong; the program log has the details"}
	}
	writeJSON(w, e.status, map[string]any{"error": map[string]string{"code": e.code, "message": e.message}})
}

// decode reads one JSON object.
func decode(r *http.Request, v any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			return err
		}
		return invalid("the request is not valid JSON: %v", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return invalid("the request holds more than one JSON value")
	}
	return nil
}

type handler func(w http.ResponseWriter, r *http.Request) error

// Handler returns the routes behind the security checks.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	handle := func(pattern string, h handler) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if err := h(w, r); err != nil {
				writeError(w, err)
			}
		})
	}
	const p = "/api/projects/{id}"
	handle("GET /api/health", s.getHealth)
	handle("GET /api/settings", s.getSettings)
	handle("GET /api/update", s.getUpdate)
	handle("POST /api/update/check", s.checkUpdate)
	handle("POST /api/update/apply", s.applyUpdate)
	handle("POST /api/update/dismiss", s.dismissUpdate)
	handle("PUT /api/settings", s.putSettings)
	handle("POST /api/pick-folder", s.pickFolder)
	handle("GET /api/projects", s.listProjects)
	handle("POST /api/projects", s.createProject)
	handle("GET "+p, s.project(s.getProject))
	handle("PATCH "+p, s.project(s.patchProject))
	handle("DELETE "+p, s.project(s.deleteProject))
	handle("GET "+p+"/instructions", s.project(s.getInstructions))
	handle("PUT "+p+"/instructions", s.project(s.putInstructions))
	handle("GET "+p+"/documents", s.project(s.listDocuments))
	handle("POST "+p+"/documents", s.project(s.upload))
	handle("POST "+p+"/folders", s.project(s.ignoreFolder))
	handle("POST "+p+"/documents/{doc}/exclude", s.project(s.exclude))
	handle("POST "+p+"/documents/{doc}/main", s.project(s.setDocumentMain))
	handle("POST "+p+"/documents/{doc}/type", s.project(s.setDocumentType))
	handle("POST "+p+"/setup/estimate", s.project(s.setupEstimate))
	handle("GET "+p+"/setup", s.project(s.setupLatest))
	handle("POST "+p+"/setup", s.project(s.setupStart))
	handle("GET "+p+"/setup/{run}", s.project(s.setupStatus))
	handle("POST "+p+"/setup/{run}/read-more", s.project(s.setupMore))
	handle("GET "+p+"/setup/{run}/items", s.project(s.setupItems))
	handle("GET "+p+"/setup/{run}/clauses/{ref}", s.project(s.setupClause))
	handle("POST "+p+"/setup/{run}/decide", s.project(s.setupDecide))
	handle("POST "+p+"/scan", s.project(s.scan))
	handle("GET "+p+"/search", s.project(s.search))
	handle("GET "+p+"/chunks/{chunk}", s.project(s.chunks))
	handle("GET "+p+"/records", s.project(s.listRecords))
	handle("POST "+p+"/records", s.project(s.createRecord))
	handle("GET "+p+"/records/{rec}", s.project(s.getRecord))
	handle("PATCH "+p+"/records/{rec}", s.project(s.patchRecord))
	handle("POST "+p+"/records/{rec}/dates/preview", s.project(s.previewRecordDates))
	handle("POST "+p+"/calendar/preview", s.project(s.previewCalendar))
	handle("POST "+p+"/records/{rec}/dates/apply", s.project(s.applyRecordDates))
	handle("GET "+p+"/records/{rec}/history", s.project(s.recordHistory))
	handle("GET "+p+"/record-history", s.project(s.recordHistory))
	handle("DELETE "+p+"/records/{rec}", s.project(s.deleteRecord))
	handle("GET "+p+"/proposals", s.project(s.listProposals))
	handle("POST "+p+"/proposals/{prop}", s.project(s.decideProposal))
	handle("GET "+p+"/today", s.project(s.today))
	handle("GET "+p+"/report", s.project(s.report))
	handle("POST "+p+"/vault/sync", s.project(s.vaultSync))
	handle("POST "+p+"/vault/open", s.project(s.vaultOpen))
	handle("POST "+p+"/rc", s.project(s.remoteControl))
	handle("GET /api/portfolio", s.portfolio)
	handle("GET /api/usage", s.usage)
	handle("GET /api/chat/{scope}", s.getChat)
	handle("POST /api/chat/{scope}", s.postChat)
	handle("POST /api/chat/{scope}/reset", s.resetChat)
	handle("GET /api/turns/{turn}/events", s.events)
	handle("POST /api/turns/{turn}/cancel", s.cancelTurn)
	handle("GET /api/extension", s.getExtension)
	handle("POST /api/extension/pair", s.extensionPair)
	handle("POST /api/extension/disconnect", s.extensionDisconnect)
	handle("POST /api/extension/folder", s.extensionFolder)
	handle("POST /ext/hello", s.extHello)
	handle("POST /ext/pair", s.extPair)
	handle("POST /ext/projects", s.extProjects)
	handle("POST /ext/mail/thread", s.extThread)
	handle("POST /ext/mail/read", s.extSummarise)
	handle("POST /ext/mail/ask", s.extAsk)
	handle("POST /ext/mail/item", s.extItem)
	handle("POST /ext/mail/forget", s.extForget)
	handle("POST /ext/mail/attachment", s.extAttachment)
	handle("POST /ext/mail/eml", s.extEML)
	handle("/ext/", func(http.ResponseWriter, *http.Request) error { return core.ErrNotFound })
	handle("/api/", func(http.ResponseWriter, *http.Request) error { return core.ErrNotFound })

	static, err := fs.Sub(web.Static, "static")
	if err != nil {
		panic(err) // the folder is embedded at build time
	}
	files := http.FileServerFS(static)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, core.ErrNotFound)
			return
		}
		if t := r.URL.Query().Get("t"); r.URL.Path == "/" && t != "" {
			if s.validToken(t) {
				http.SetCookie(w, &http.Cookie{Name: s.cookieName(), Value: s.Token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			}
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
	return s.secure(mux)
}

func (s *Server) cookieName() string { return "pm_" + strconv.Itoa(s.listenPort()) }

func (s *Server) validToken(t string) bool {
	return s.Token != "" && subtle.ConstantTimeCompare([]byte(t), []byte(s.Token)) == 1
}

// secure applies the Host, Origin, session and body rules of section 11.
func (s *Server) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		api := strings.HasPrefix(r.URL.Path, "/api/")
		if api {
			h.Set("Cache-Control", "no-store")
		}
		port := strconv.Itoa(s.listenPort())
		if r.Host != "127.0.0.1:"+port && r.Host != "localhost:"+port {
			writeError(w, &apiError{403, "forbidden", "unknown host"})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/ext/") {
			h.Set("Cache-Control", "no-store")
			if err := s.extAllowed(r); err != nil {
				writeError(w, err)
				return
			}
			// The two file routes set their own limits.
			switch r.URL.Path {
			case "/ext/mail/attachment", "/ext/mail/eml":
			case "/ext/mail/thread", "/ext/mail/read":
				r.Body = http.MaxBytesReader(w, r.Body, maxThread)
			default:
				r.Body = http.MaxBytesReader(w, r.Body, maxBody)
			}
			if !s.applying.TryRLock() {
				writeError(w, conflict("an update is being installed"))
				return
			}
			defer s.applying.RUnlock()
			if s.restarting {
				writeError(w, conflict("pm is restarting"))
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		safe := r.Method == http.MethodGet || r.Method == http.MethodHead
		if !safe && r.Header.Get("Origin") != "http://"+r.Host {
			writeError(w, &apiError{403, "forbidden", "unknown origin"})
			return
		}
		if api {
			c, err := r.Cookie(s.cookieName())
			if err != nil || !s.validToken(c.Value) {
				writeError(w, &apiError{401, "unauthorized", "this page has no session; open the app again with the pm command"})
				return
			}
		}
		upload := r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/projects/") && strings.HasSuffix(r.URL.Path, "/documents")
		if !safe && !upload {
			r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		}
		if api && !safe && r.URL.Path != "/api/update/apply" {
			if !s.applying.TryRLock() {
				writeError(w, conflict("an update is being installed"))
				return
			}
			defer s.applying.RUnlock()
			if s.restarting {
				writeError(w, conflict("pm is restarting"))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// detached is for work that must finish even if the browser goes away.
func detached(ctx context.Context) context.Context { return context.WithoutCancel(ctx) }
