// Package agent runs the user's own claude CLI for one question at a time.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// MinVersion is the oldest CLI with cumulative resumed-session cost.
const MinVersion = "2.1.277"

// ErrNotInstalled means no claude executable was found.
var ErrNotInstalled = errors.New("the claude command was not found; install Claude Code, then run `claude` once to sign in")

// Find locates claude: the configured path, then PATH, then ~/.local/bin.
func Find(configured string) (string, error) {
	if configured != "" {
		if st, err := os.Stat(configured); err == nil && !st.IsDir() {
			return filepath.Abs(configured)
		}
		return "", fmt.Errorf("the configured claude_path %q does not exist", configured)
	}
	names := []string{"claude"}
	if runtime.GOOS == "windows" {
		names = []string{"claude.exe", "claude"}
	}
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return filepath.Abs(p)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, n := range names {
			p := filepath.Join(home, ".local", "bin", n)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, nil
			}
		}
	}
	return "", ErrNotInstalled
}

// Health describes the CLI. It never reads credential files: it asks the CLI.
type Health struct {
	Found      bool   `json:"found"`
	Path       string `json:"path"`
	Version    string `json:"version"`
	LoggedIn   bool   `json:"logged_in"`
	AuthMethod string `json:"auth_method"`
	Plan       string `json:"plan"`
	APIKeyEnv  string `json:"api_key_env"` // name of the variable, never its value
	Problem    string `json:"problem"`
}

// Usable reports whether a question can be sent.
func (h Health) Usable() bool { return h.Found && VersionAtLeast(h.Version, MinVersion) }

// APIKeyEnv names a set variable that would redirect billing, or "".
func APIKeyEnv() string {
	for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"} {
		if os.Getenv(k) != "" {
			return k
		}
	}
	return ""
}

// Probe checks the version and the sign-in state.
func Probe(ctx context.Context, configured string) Health {
	h := Health{APIKeyEnv: APIKeyEnv()}
	path, err := Find(configured)
	if err != nil {
		h.Problem = err.Error()
		return h
	}
	h.Found, h.Path = true, path
	h.Version, err = Version(ctx, path)
	if err != nil {
		h.Problem = "claude did not report its version: " + err.Error()
		return h
	}
	if !VersionAtLeast(h.Version, MinVersion) {
		h.Problem = fmt.Sprintf("claude %s is too old; version %s or newer is needed. Run `claude update`.", h.Version, MinVersion)
		return h
	}
	out, err := output(ctx, path, "auth", "status") // exits 1 when signed out
	var st struct {
		LoggedIn         bool   `json:"loggedIn"`
		AuthMethod       string `json:"authMethod"`
		SubscriptionType string `json:"subscriptionType"`
	}
	if jsonErr := json.Unmarshal(out, &st); jsonErr != nil {
		h.Problem = "could not read the sign-in state from `claude auth status`"
		if err != nil {
			h.Problem += ": " + err.Error()
		}
		return h
	}
	h.LoggedIn, h.AuthMethod, h.Plan = st.LoggedIn, st.AuthMethod, st.SubscriptionType
	if !h.LoggedIn {
		h.Problem = "claude is not signed in. Run `claude` in a terminal and sign in."
	}
	return h
}

func output(ctx context.Context, path string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := exec.Command(path, args...)
	cmd.WaitDelay = 2 * time.Second
	var out bytes.Buffer
	cmd.Stdout = &out
	cleanup, err := startTree(cmd)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return out.Bytes(), err
	case <-ctx.Done():
		cleanup()
		<-done
		return nil, ctx.Err()
	}
}

var versionPattern = regexp.MustCompile(`\d+\.\d+\.\d+`)

// Version returns the CLI version number.
func Version(ctx context.Context, path string) (string, error) {
	out, err := output(ctx, path, "--version")
	if err != nil {
		return "", err
	}
	v := versionPattern.FindString(string(out))
	if v == "" {
		return "", errors.New("unexpected version output")
	}
	return v, nil
}

// VersionAtLeast compares dotted version numbers.
func VersionAtLeast(v, want string) bool {
	a, b := strings.Split(v, "."), strings.Split(want, ".")
	for i := range b {
		var x, y int
		var err error
		if i < len(a) {
			if x, err = strconv.Atoi(a[i]); err != nil {
				return false
			}
		}
		y, _ = strconv.Atoi(b[i])
		if x != y {
			return x > y
		}
	}
	return true
}
