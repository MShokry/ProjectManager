package server

// Pairing of the browser extension, and the routes under /ext/ that only it
// may use. The cookie of the dashboard does not work there, and the token of
// the extension does not work under /api/.

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"projectmanager/internal/extension"
)

const (
	extTokenKey = "ext_token_sha256"
	pairLife    = 5 * time.Minute
	pairTries   = 5
)

type pairing struct {
	code  string
	until time.Time
	tries int
}

func extOrigin() string { return "chrome-extension://" + extension.ID }

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// extAllowed applies the rules of /ext/. Host was checked before.
func (s *Server) extAllowed(r *http.Request) error {
	if r.Method != http.MethodPost || r.Header.Get("Origin") != extOrigin() {
		return &apiError{403, "forbidden", "unknown origin"}
	}
	if r.URL.Path == "/ext/hello" || r.URL.Path == "/ext/pair" {
		return nil
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	want, err := s.Store.Setting(r.Context(), extTokenKey)
	if err != nil {
		return err
	}
	if !ok || want == "" || subtle.ConstantTimeCompare([]byte(digest(token)), []byte(want)) != 1 {
		return &apiError{401, "unpaired", "connect the extension again from the settings of pm"}
	}
	return nil
}

// extHello lets the extension check that pm holds its token before it sends
// any mail text: another program on the same port cannot make the proof.
func (s *Server) extHello(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Nonce string `json:"nonce"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	key, err := s.Store.Setting(r.Context(), extTokenKey)
	if err != nil {
		return err
	}
	proof := ""
	if key != "" && len(in.Nonce) <= 100 {
		h := hmac.New(sha256.New, []byte(key))
		h.Write([]byte(in.Nonce))
		proof = hex.EncodeToString(h.Sum(nil))
	}
	writeJSON(w, 200, map[string]any{"version": s.Version, "extension_version": extension.Version(), "proof": proof})
	return nil
}

func (s *Server) extPair(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Code string `json:"code"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, code, _ := strings.Cut(strings.ToUpper(strings.TrimSpace(in.Code)), "-")
	s.mu.Lock()
	p := s.pair
	ok := p.code != "" && time.Now().Before(p.until) && subtle.ConstantTimeCompare([]byte(code), []byte(p.code)) == 1
	if ok || p.tries+1 >= pairTries {
		s.pair = pairing{}
	} else {
		s.pair.tries++
	}
	s.mu.Unlock()
	if !ok {
		return &apiError{403, "bad_code", "the code is wrong or too old; make a new one in the settings of pm"}
	}
	token, err := NewToken()
	if err != nil {
		return err
	}
	if err := s.Store.SetSetting(r.Context(), extTokenKey, digest(token)); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"token": token})
	return nil
}

func (s *Server) extensionDir() string { return filepath.Join(s.Home, "extension") }

func (s *Server) getExtension(w http.ResponseWriter, r *http.Request) error {
	token, err := s.Store.Setting(r.Context(), extTokenKey)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"connected": token != "", "folder": s.extensionDir()})
	return nil
}

// extensionPair makes a code that connects one browser.
func (s *Server) extensionPair(w http.ResponseWriter, r *http.Request) error {
	if err := extension.Unpack(s.extensionDir()); err != nil {
		return err
	}
	b := make([]byte, 5)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	const letters = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	code := make([]byte, 8)
	n := uint64(0)
	for _, x := range b {
		n = n<<8 | uint64(x)
	}
	for i := range code {
		code[i] = letters[n&31]
		n >>= 5
	}
	port := strconv.Itoa(s.listenPort())
	// The extension keeps the port, so pm should use it again.
	if err := s.Store.SetSetting(r.Context(), "port", port); err != nil {
		return err
	}
	s.mu.Lock()
	s.pair = pairing{code: string(code), until: time.Now().Add(pairLife)}
	s.mu.Unlock()
	writeJSON(w, 200, map[string]any{"code": fmt.Sprintf("%s-%s", port, code)})
	return nil
}

func (s *Server) extensionDisconnect(w http.ResponseWriter, r *http.Request) error {
	if err := s.Store.DeleteSetting(r.Context(), extTokenKey); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) extensionFolder(w http.ResponseWriter, _ *http.Request) error {
	if err := extension.Unpack(s.extensionDir()); err != nil {
		return err
	}
	if err := s.Open(s.extensionDir()); err != nil {
		return &apiError{500, "open_failed", "the folder could not be opened"}
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) extProjects(w http.ResponseWriter, r *http.Request) error {
	all, err := s.Store.Projects(context.WithoutCancel(r.Context()), false)
	if err != nil {
		return err
	}
	type item struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	out := []item{}
	for _, p := range all {
		out = append(out, item{p.ID, p.Name})
	}
	writeJSON(w, 200, map[string]any{"projects": out})
	return nil
}
