package desktop

import (
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestObsidianURL(t *testing.T) {
	path := "/Users/x/My Projects/برج + a&b/vault/Home.md"
	u, err := url.Parse(ObsidianURL(path))
	if err != nil || u.Scheme != "obsidian" || u.Host != "open" || u.Query().Get("path") != path {
		t.Fatalf("%v %v", u, err)
	}
}

func TestCleanPath(t *testing.T) {
	if got := cleanPath("\n"); got != "" {
		t.Errorf("cancel gives %q", got)
	}
	want := filepath.FromSlash("/a/b c")
	if got := cleanPath(want + string(filepath.Separator) + "\n"); got != want {
		t.Errorf("%q", got)
	}
}

func TestMacScriptCompiles(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	out, err := exec.Command("/usr/bin/osacompile", "-o", filepath.Join(t.TempDir(), "x.scpt"), "-e", macScript).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
}
