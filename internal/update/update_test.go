package update

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func releaseFixture(t *testing.T, version string, payload []byte, change func(*Manifest), serve func(http.ResponseWriter, *http.Request) bool) *Client {
	t.Helper()
	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	m := Manifest{Version: version, Published: "2026-12-25T00:00:00Z", Notes: "<plain>\nMore",
		Files: []File{{OS: runtime.GOOS, Arch: runtime.GOARCH, Name: "pm-test", Size: int64(len(payload)), SHA256: fmt.Sprintf("%x", sha256.Sum256(payload))}}}
	if change != nil {
		change(&m)
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(private, data))
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for key, values := range r.Header {
			if key != "User-Agent" || len(values) != 1 || values[0] != "pm" {
				t.Errorf("update request sent %s: %q", key, values)
			}
		}
		if r.UserAgent() != "pm" || r.URL.RawQuery != "" {
			t.Errorf("unexpected request for %s (%q)", r.URL, r.UserAgent())
		}
		if serve != nil && serve(w, r) {
			return
		}
		switch r.URL.Path {
		case "/latest/download/manifest.json":
			w.Write(data)
		case "/latest/download/manifest.json.sig":
			fmt.Fprintln(w, sig)
		case "/download/v" + version + "/pm-test":
			w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	transport := ts.Client().Transport.(*http.Transport)
	transport.DisableCompression = true
	return newClient(Config{Repo: "mshokry/projectmanager-app", PublicKey: base64.StdEncoding.EncodeToString(pub)}, ts.URL, transport)
}

func TestCheckRejectsInvalidReleases(t *testing.T) {
	for _, tt := range []struct {
		name, version, message string
		change                 func(*Manifest)
		serve                  func(http.ResponseWriter, *http.Request) bool
	}{
		{name: "bad signature checked before JSON", version: "2.0.0", message: "signature", serve: func(w http.ResponseWriter, r *http.Request) bool {
			if strings.HasSuffix(r.URL.Path, ManifestName) {
				fmt.Fprint(w, "invalid JSON")
				return true
			}
			return false
		}},
		{name: "wrong platform", version: "2.0.0", message: "platform", change: func(m *Manifest) { m.Files[0].OS = "other" }},
		{name: "unsafe filename", version: "2.0.0", message: "file entry", change: func(m *Manifest) { m.Files[0].Name = "../pm" }},
		{name: "downgrade", version: "0.9.9"},
		{name: "equal precedence", version: "1.0.0+extra"},
		{name: "prerelease downgrade", version: "1.0.0-rc.1"},
		{name: "redirect", version: "2.0.0", message: "untrusted address", serve: func(w http.ResponseWriter, r *http.Request) bool {
			http.Redirect(w, r, "https://github.com.evil.invalid/asset", http.StatusFound)
			return true
		}},
		{name: "HTTP redirect", version: "2.0.0", message: "untrusted address", serve: func(w http.ResponseWriter, r *http.Request) bool {
			http.Redirect(w, r, "http://github.com/asset", http.StatusFound)
			return true
		}},
		{name: "manifest size cap", version: "2.0.0", message: "size limit", serve: func(w http.ResponseWriter, r *http.Request) bool {
			fmt.Fprint(w, strings.Repeat("x", MaxManifest+1))
			return true
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := releaseFixture(t, tt.version, []byte("asset"), tt.change, tt.serve)
			got, err := c.Check(t.Context(), "1.0.0")
			if got != nil || tt.message == "" && err != nil || tt.message != "" && (err == nil || !strings.Contains(err.Error(), tt.message)) {
				t.Fatal(got, err)
			}
		})
	}
}

func TestApplyRejectsBadDownloads(t *testing.T) {
	payload := []byte("#!/bin/sh\necho 9.0.0\n")
	for _, tt := range []struct {
		name, message string
		change        func(*Manifest)
		unwritable    bool
	}{
		{name: "changed file", message: "checksum", change: func(m *Manifest) { m.Files[0].SHA256 = strings.Repeat("0", 64) }},
		{name: "wrong size", message: "wrong size", change: func(m *Manifest) { m.Files[0].Size++ }},
		{name: "failing self-test", message: "version self-test"},
		{name: "unwritable folder", message: "https://github.com/mshokry/projectmanager-app/releases", unwritable: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.unwritable && (runtime.GOOS == "windows" || os.Geteuid() == 0) {
				t.Skip("requires Unix directory write permissions")
			}
			dir, home := t.TempDir(), t.TempDir()
			path := filepath.Join(dir, "program")
			if err := os.WriteFile(path, []byte("original file"), 0700); err != nil {
				t.Fatal(err)
			}
			if tt.unwritable {
				if err := os.Chmod(dir, 0500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
			}
			c := releaseFixture(t, "2.0.0", payload, tt.change, nil)
			offer, err := c.Check(t.Context(), "1.0.0")
			if err != nil {
				t.Fatal(err)
			}
			err = c.Apply(t.Context(), *offer, path, home, nil)
			if err == nil || !strings.Contains(err.Error(), tt.message) {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != "original file" {
				t.Fatal(string(b), err)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
				t.Fatal(files, err)
			}
		})
	}
}

func TestInstallRestoresBothNamesOnFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pm")
	for name, contents := range map[string]string{path: "current", Previous(path): "previous"} {
		if err := os.WriteFile(name, []byte(contents), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := install(path, filepath.Join(dir, "missing")); err == nil {
		t.Fatal("install succeeded with no incoming binary")
	}
	for name, want := range map[string]string{path: "current", Previous(path): "previous"} {
		if got, err := os.ReadFile(name); err != nil || string(got) != want {
			t.Fatal(name, string(got), err)
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
}

func TestSemanticVersion(t *testing.T) {
	for _, v := range []string{"0.0.0", "1.2.3-beta.2+build.17", "1.2.3-0a"} {
		if !ValidVersion(v) {
			t.Errorf("rejected %q", v)
		}
	}
	for _, v := range []string{"dev", "v1.2.3", "1.2", "01.2.3", "1.2.3-01", "1.2.3+build..1", "1.2.3\n"} {
		if ValidVersion(v) {
			t.Errorf("accepted %q", v)
		}
	}
	ordered := []string{"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0"}
	for i := 1; i < len(ordered); i++ {
		a, b := ordered[i], ordered[i-1]
		if !newer(a, b) || newer(b, a) {
			t.Errorf("expected %s > %s", a, b)
		}
	}
}

func TestKeepThreeUpdateBackups(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "backups")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"before-1.0.0.db", "before-1.2.0.db", "before-1.10.0.db", "before-2.0.0.db", "manual.db", "before-not-semver.db", "saved-1.0.0.db"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		at := time.Unix(int64(i)+1, 0)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	pruneBackups(home, "2.0.0")
	if _, err := os.Stat(BackupPath(home, "1.0.0")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 6 {
		t.Fatal(files, err)
	}
}
