package server

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"projectmanager/internal/core"
)

func TestChangeAndIgnoreFolders(t *testing.T) {
	e := newEnv(t)
	p := e.newProject("Folders")
	base := fmt.Sprintf("/api/projects/%d", p.ID)

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var got core.Project
	e.want(200, "PATCH", base, fmt.Sprintf(`{"docs_dir":%q}`, dir), &got)
	if got.DocsDir != dir {
		t.Fatal(got.DocsDir)
	}
	for _, bad := range []string{"relative", filepath.Join(dir, "none"), e.home, "/"} {
		e.want(400, "PATCH", base, fmt.Sprintf(`{"docs_dir":%q}`, bad), nil)
	}
	e.want(200, "PATCH", base, `{"docs_dir":""}`, &got)
	if _, err := os.Stat(got.DocsDir); err != nil || got.DocsDir != p.DocsDir {
		t.Fatal(got.DocsDir, err)
	}

	for _, bad := range []string{`{"path":"..","ignored":true}`, `{"path":".","ignored":true}`, `{"path":"a/../b","ignored":true}`, `{"path":"/a","ignored":true}`, `{"path":"a"}`} {
		e.want(400, "POST", base+"/folders", bad, nil)
	}
	var out struct {
		Ignored []string `json:"ignored"`
		Folders []folder `json:"folders"`
	}
	e.want(200, "POST", base+"/folders", `{"path":"a/b","ignored":true}`, &out)
	// Ignoring the parent covers what was ignored inside it.
	e.want(200, "POST", base+"/folders", `{"path":"a","ignored":true}`, &out)
	if len(out.Ignored) != 1 || out.Ignored[0] != "a" {
		t.Fatal(out.Ignored)
	}
	e.want(200, "GET", base+"/documents", "", &out)
	if len(out.Folders) != 1 || out.Folders[0] != (folder{"a", true}) {
		t.Fatal(out.Folders)
	}
	e.want(200, "POST", base+"/folders", `{"path":"a","ignored":false}`, &out)
	if len(out.Ignored) != 0 {
		t.Fatal(out.Ignored)
	}
}
