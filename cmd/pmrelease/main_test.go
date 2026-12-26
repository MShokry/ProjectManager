package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"projectmanager/internal/update"
)

func TestKeygenAndSignedManifest(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	config := update.Config{Repo: "mshokry/projectmanager-app"}
	if err := os.MkdirAll(filepath.Dir(configPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte(`{"repo":"mshokry/projectmanager-app","public_key":""}`), 0644); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(root, "private", "test.key")
	if err := keygen(key, config); err != nil {
		t.Fatal(err)
	}
	if err := keygen(key, config); !os.IsExist(err) {
		t.Fatalf("expected an existing-key error: %v", err)
	}
	if runtime.GOOS != "windows" {
		for p, mode := range map[string]os.FileMode{filepath.Dir(key): 0700, key: 0600} {
			if info, err := os.Stat(p); err != nil || info.Mode().Perm() != mode {
				t.Fatal(p, info, err)
			}
		}
	}
	if data, err := os.ReadFile(configPath); err != nil || json.Unmarshal(data, &config) != nil || config.PublicKey == "" {
		t.Fatal("expected the public key in the test configuration", err)
	}
	private, public, err := signingKey(key, config)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	notes := filepath.Join(root, "notes.txt")
	if err := os.WriteFile(notes, []byte("Test release"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pm-darwin-arm64", "pm-darwin-amd64", "pm-windows-amd64.exe"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := manifest("0.2.0", notes, dir, allTargets, private, public); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dir, update.ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	sig, err := os.ReadFile(filepath.Join(dir, update.SignatureName))
	if err != nil {
		t.Fatal(err)
	}
	m, err := update.Verify(body, sig, public)
	if err != nil || m.Version != "0.2.0" || m.Notes != "Test release" || len(m.Files) != 3 {
		t.Fatal(m, err)
	}
	for _, f := range m.Files {
		if f.Size != int64(len(f.Name)) || f.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(f.Name))) {
			t.Fatal(f)
		}
	}
}
