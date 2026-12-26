package ingest

import (
	"os"
	"path/filepath"
	"testing"

	"projectmanager/internal/core"
	"projectmanager/internal/store"
)

func TestUnderFolder(t *testing.T) {
	folders := []string{"old", "a/b"}
	for rel, want := range map[string]bool{"old": true, "old/x.txt": true, "a/b/c/d.txt": true, "older/x.txt": false, "a/x.txt": false, "x.txt": false} {
		if got := core.UnderFolder(rel, folders); got != want {
			t.Errorf("UnderFolder(%q) = %v", rel, got)
		}
	}
}

func TestIgnoredFolderAndMovedDocuments(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := db.CreateProject(ctx, core.Project{Slug: "site", Name: "Site", RootDir: filepath.Join(t.TempDir(), "site")})
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.CreateProject(ctx, core.Project{Slug: "two", Name: "Two", RootDir: filepath.Join(t.TempDir(), "two")})
	if err != nil {
		t.Fatal(err)
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(p.DocsDir, "keep.txt"), "keepword")
	write(filepath.Join(p.DocsDir, "drafts", "deep", "draft.txt"), "draftword")

	worker := New(db, nil, nil)
	// scan returns the status and chunk id of each file.
	scan := func() (map[string]string, map[string]int64) {
		t.Helper()
		var s core.IngestStatus
		if err := worker.scan(ctx, p.ID, false, &s); err != nil {
			t.Fatal(err)
		}
		docs, err := db.Documents(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		states, ids := map[string]string{}, map[string]int64{}
		for _, d := range docs {
			states[d.RelPath] = d.Status
		}
		for _, word := range []string{"keepword", "draftword"} {
			hits, err := db.Search(ctx, p.ID, word, 5)
			if err != nil {
				t.Fatal(err)
			}
			if len(hits) > 0 {
				ids[word] = hits[0].ID
			}
		}
		return states, ids
	}

	_, first := scan()
	if first["keepword"] == 0 || first["draftword"] == 0 {
		t.Fatalf("not indexed: %v", first)
	}
	if err := db.SetSetting(ctx, core.IgnoredKey(p.ID), `["drafts"]`); err != nil {
		t.Fatal(err)
	}
	states, ids := scan()
	if states["drafts/deep/draft.txt"] != "missing" || ids["draftword"] != 0 || ids["keepword"] != first["keepword"] {
		t.Fatalf("ignored folder: %v %v", states, ids)
	}
	if err := db.SetSetting(ctx, core.IgnoredKey(p.ID), `[]`); err != nil {
		t.Fatal(err)
	}
	if states, ids = scan(); states["drafts/deep/draft.txt"] != "ready" || ids["draftword"] == 0 {
		t.Fatalf("folder read again: %v %v", states, ids)
	}

	// The same files moved elsewhere keep their text, so sources still open.
	moved := filepath.Join(t.TempDir(), "moved")
	if err := os.Rename(p.DocsDir, moved); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{p.RootDir, filepath.Join(p.RootDir, "vault", "x"), other.DocsDir, filepath.Dir(other.RootDir)} {
		if _, err := db.SetDocsDir(ctx, p.ID, bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	changed, err := db.SetDocsDir(ctx, p.ID, moved)
	if err != nil {
		t.Fatal(err)
	}
	if states, ids = scan(); states["keep.txt"] != "ready" || ids["keepword"] != first["keepword"] {
		t.Fatalf("moved folder: %v %v", states, ids)
	}
	back, err := db.SetDocsDir(ctx, p.ID, "")
	if err != nil || back.DocsDir != p.DocsDir || changed.DocsDir == p.DocsDir {
		t.Fatal(back.DocsDir, err)
	}
}
