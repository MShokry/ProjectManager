package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"projectmanager/internal/core"
	"projectmanager/internal/server"
	"projectmanager/internal/store"
	"projectmanager/internal/update"
)

func TestReleaseUpdateRestartsAndKeepsData(t *testing.T) {
	if testing.Short() {
		t.Skip("builds two release executables")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	dir, home := t.TempDir(), t.TempDir()
	t.Setenv("PM_HOME", home)
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	type assets struct{ manifest, signature, program []byte }
	release := make(chan assets, 1)
	download, proceed := make(chan struct{}, 1), make(chan struct{})
	var checks atomic.Int64
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var a assets
		select {
		case a = <-release:
			release <- a
		case <-r.Context().Done():
			return
		}
		switch r.URL.Path {
		case "/latest/download/manifest.json":
			checks.Add(1)
			w.Write(a.manifest)
		case "/latest/download/manifest.json.sig":
			w.Write(a.signature)
		case "/download/v0.2.0/pm-darwin":
			download <- struct{}{}
			select {
			case <-proceed:
				w.Write(a.program)
			case <-r.Context().Done():
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	unblocked := false
	defer func() {
		if !unblocked {
			close(proceed)
		}
	}()
	build := func(version, path string) {
		t.Helper()
		args := []string{"go", "build", "-tags=pm_update_test", "-ldflags",
			"-X main.version=" + version +
				" -X projectmanager/internal/update.testReleaseURL=" + ts.URL +
				" -X projectmanager/internal/update.testCert=" + base64.StdEncoding.EncodeToString(ts.Certificate().Raw) +
				" -X projectmanager/internal/update.testPublicKey=" + base64.StdEncoding.EncodeToString(pub),
			"-o", path, "."}
		cmd := exec.CommandContext(ctx, args[0], args[1:]...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build pm %s: %v\n%s", version, err, b)
		}
	}
	current, next := filepath.Join(dir, "pm"), filepath.Join(dir, "release-0.2.0")
	build("0.1.0", current)
	build("0.2.0", next)
	program, err := os.ReadFile(next)
	if err != nil {
		t.Fatal(err)
	}
	m := update.Manifest{Version: "0.2.0", Published: time.Now().UTC().Format(time.RFC3339), Notes: "Test update",
		Files: []update.File{{OS: runtime.GOOS, Arch: runtime.GOARCH, Name: "pm-darwin", Size: int64(len(program)), SHA256: fmt.Sprintf("%x", sha256.Sum256(program))}}}
	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	release <- assets{manifest, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, manifest))), program}
	db, err := store.Open(ctx, filepath.Join(home, "pm.db"))
	if err != nil {
		t.Fatal(err)
	}
	project, err := db.CreateProject(ctx, core.Project{Slug: "preserved", Name: "Preserved project", RootDir: filepath.Join(home, "project")})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(dir, "launch-pm")
	if err := os.Symlink(current, link); err != nil {
		t.Fatal(err)
	}
	logFile, err := os.Create(filepath.Join(home, "process.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	cmd := exec.CommandContext(ctx, link, "serve", "--no-open")
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	stopped := false
	defer func() {
		if !stopped {
			_ = cmd.Process.Kill()
			<-exited
		}
		if t.Failed() {
			log, _ := os.ReadFile(logFile.Name())
			t.Logf("pm process: %s", log)
		}
	}()

	// Each instance is authenticated with its own token from the temporary home.
	waitInstance := func(after string) server.Instance {
		t.Helper()
		deadline := time.Now().Add(12 * time.Second)
		for time.Now().Before(deadline) && ctx.Err() == nil {
			var i server.Instance
			b, err := os.ReadFile(filepath.Join(home, "server.json"))
			if err == nil && json.Unmarshal(b, &i) == nil && i.Port > 0 && i.Token != "" && i.Token != after {
				return i
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("server did not publish a fresh instance")
		return server.Instance{}
	}
	type reply struct {
		status int
		body   []byte
		err    error
	}
	client := &http.Client{Timeout: 20 * time.Second}
	request := func(i server.Instance, method, path, input string) reply {
		base := fmt.Sprintf("http://127.0.0.1:%d", i.Port)
		req, err := http.NewRequestWithContext(ctx, method, base+path, strings.NewReader(input))
		if err != nil {
			return reply{err: err}
		}
		req.AddCookie(&http.Cookie{Name: fmt.Sprintf("pm_%d", i.Port), Value: i.Token})
		req.Header.Set("Origin", base)
		res, err := client.Do(req)
		if err != nil {
			return reply{err: err}
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		return reply{res.StatusCode, b, err}
	}
	verify := func(r reply, status int, contains string) {
		t.Helper()
		if r.err != nil || r.status != status || !bytes.Contains(r.body, []byte(contains)) {
			t.Fatalf("wanted HTTP %d and %q, got %d: %s (%v)", status, contains, r.status, r.body, r.err)
		}
	}
	first := waitInstance("")
	for deadline := time.Now().Add(5 * time.Second); ; {
		got := request(first, "GET", "/api/update", "")
		if bytes.Contains(got.body, []byte(`"notes":"Test update"`)) {
			verify(got, 200, `"version":"0.1.0"`)
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("automatic check did not offer the update: %s (%v)", got.body, got.err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	verify(request(first, "POST", "/api/update/check", ""), 200, `"notes":"Test update"`)
	result := make(chan reply, 1)
	go func() { result <- request(first, "POST", "/api/update/apply", `{"version":"0.2.0"}`) }()
	select {
	case <-download:
	case got := <-result:
		t.Fatalf("update finished before download: %+v (%s)", got, got.body)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	verify(request(first, "POST", "/api/update/apply", `{"version":"0.2.0"}`), 409, "busy")
	close(proceed)
	unblocked = true
	verify(<-result, 202, `"restarting":true`)
	second := waitInstance(first.Token)
	if first.Port != second.Port || first.PID != second.PID {
		t.Fatalf("restart changed port or process: %d/%d -> %d/%d", first.Port, first.PID, second.Port, second.PID)
	}
	verify(request(second, "GET", "/api/update", ""), 200, `"version":"0.2.0"`)
	verify(request(second, "GET", "/api/update", ""), 200, `"available":null`)
	verify(request(second, "GET", fmt.Sprintf("/api/projects/%d", project.ID), ""), 200, project.Name)
	if v, err := update.ProgramValue(ctx, update.Previous(current), "version"); err != nil || v != "0.1.0" {
		t.Fatal(v, err)
	}
	backup, err := store.Open(ctx, update.BackupPath(home, "0.2.0"))
	if err != nil {
		t.Fatal(err)
	}
	if p, err := backup.Project(ctx, project.ID); err != nil || p.Name != project.Name {
		t.Fatal(p, err)
	}
	if err := backup.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	select {
	case waitErr := <-exited:
		stopped = true
		if waitErr != nil {
			t.Fatal(waitErr)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if got := checks.Load(); got != 2 {
		t.Fatalf("manifest requested %d times; expected one automatic and one manual check", got)
	}
	rollback := exec.CommandContext(ctx, current, "rollback")
	if b, err := rollback.CombinedOutput(); err != nil || !strings.Contains(string(b), "Restored pm 0.1.0") {
		t.Fatalf("rollback: %s (%v)", b, err)
	}
	if got, err := update.ProgramValue(ctx, current, "version"); err != nil || got != "0.1.0" {
		t.Fatal(got, err)
	}
}
