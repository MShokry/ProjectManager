package extension

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestManifestAndID(t *testing.T) {
	data, err := files.ReadFile("files/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Key         string
		Permissions []string
		Hosts       []string `json:"host_permissions"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	key, err := base64.StdEncoding.DecodeString(m.Key)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(key)
	var id strings.Builder
	for _, b := range sum[:16] {
		id.WriteByte('a' + b>>4)
		id.WriteByte('a' + b&15)
	}
	if id.String() != ID {
		t.Fatal("ID does not follow from the key", id.String())
	}
	for _, h := range m.Hosts {
		if h == "<all_urls>" || strings.HasPrefix(h, "*://*/") || strings.HasPrefix(h, "https://*/") {
			t.Fatal("too wide", h)
		}
	}
}

func TestNoMarkupFromText(t *testing.T) {
	for _, name := range []string{"panel.js", "readers.js", "background.js", "panel.html"} {
		data, err := files.ReadFile("files/" + name)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "https://"} {
			if strings.Contains(string(data), bad) {
				t.Errorf("%s holds %s", name, bad)
			}
		}
	}
}

func TestUnpackAndReaders(t *testing.T) {
	dir := t.TempDir()
	if err := Unpack(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"manifest.json", "panel.js", "readers.js"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	if out, err := exec.Command(node, "testdata/readers.cjs").CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
}
