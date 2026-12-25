package vault

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"projectmanager/internal/core"
	"projectmanager/internal/store"
)

func TestSyncLinksEditsRemovalAndWindowsNames(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := db.CreateProject(ctx, core.Project{Name: "Mixed project", Slug: "mixed", RootDir: filepath.Join(t.TempDir(), "project")})
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"بريد", "Plan [A]"} {
		err := db.ReplaceFile(ctx, store.FileState{}, store.FileState{Document: core.Document{ProjectID: p.ID, Status: "ready", Source: "docs",
			Title: title, RelPath: title + ".txt", Ext: ".txt", Meta: []byte(`{"from":"Alice <alice@example.test>","to":"أحمد <ahmad@example.test>"}`)}},
			[]core.Chunk{{Locator: "part 1", Heading: "Budget", Body: "Sensitive body only in the database"}})
		if err != nil {
			t.Fatal(err)
		}
	}
	hits, err := db.Search(ctx, p.ID, "sensitive", 1)
	if err != nil || len(hits) != 1 {
		t.Fatal(hits, err)
	}
	task, title, owner, due := "task", "CON?.", "أحمد", "2026-12-28"
	sources := []core.Source{{Ref: "c:9999999999999"}, {Ref: id("c", hits[0].ID)}}
	r, err := db.CreateRecord(ctx, p.ID, core.RecordPatch{Kind: &task, Title: &title, Owner: &owner, Due: &due, Sources: &sources})
	if err != nil {
		t.Fatal(err)
	}
	stakeholder, alice := "stakeholder", "Alice"
	if _, err := db.CreateRecord(ctx, p.ID, core.RecordPatch{Kind: &stakeholder, Title: &alice}); err != nil {
		t.Fatal(err)
	}
	vaultDir := filepath.Join(p.RootDir, "vault")
	if err := os.MkdirAll(filepath.Join(vaultDir, "Tasks"), 0700); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(vaultDir, "Tasks", "foreign.md")
	if err := os.WriteFile(foreign, []byte("user [[unrelated]]"), 0600); err != nil {
		t.Fatal(err)
	}
	docs, err := db.Documents(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetDocumentMain(ctx, p.ID, docs[1].ID, true); err != nil {
		t.Fatal(err)
	}
	v := New(db)
	res, err := v.Sync(ctx, p.ID)
	if err != nil || res.Written != 8 {
		t.Fatalf("first sync: %#v %v", res, err)
	}
	home, err := os.ReadFile(filepath.Join(vaultDir, "Home.md"))
	if err != nil || !strings.Contains(string(home), "## Tasks\n- [[Tasks/_CON (r1)|CON?.]] · todo · Due "+due) ||
		!strings.Contains(string(home), "## Documents") || !strings.Contains(string(home), "|بريد]]") {
		t.Fatalf("Home.md: %v\n%s", err, home)
	}
	mainLink := strings.Index(string(home), "|بريد]] · Main document")
	supportLink := strings.Index(string(home), "|Plan A]]")
	if mainLink < 0 || supportLink < 0 || mainLink >= supportLink {
		t.Fatalf("main document should come first:\n%s", home)
	}
	link := regexp.MustCompile(`\[\[([^\]]+)\]\]`)
	err = filepath.WalkDir(vaultDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || path == foreign || filepath.Ext(path) != ".md" {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if name, clean := managed(data); name == "" || !clean {
			t.Errorf("invalid management hash: %s", path)
		}
		if filepath.Base(filepath.Dir(path)) == "Documents" {
			weight := "Supporting"
			if strings.Contains(string(data), "pm_id: d1") {
				weight = "Main"
			}
			if !strings.Contains(string(data), "- Weight: "+weight) {
				t.Errorf("wrong weight in %s: %s", path, data)
			}
		}
		if strings.Contains(string(data), "Sensitive body") {
			t.Errorf("body leaked into %s", path)
		}
		for _, m := range link.FindAllStringSubmatch(string(data), -1) {
			pathPart, title, aliased := strings.Cut(m[1], "|")
			if !aliased || title == "" {
				t.Errorf("missing readable link in %s: %s", path, m[1])
			}
			target := filepath.Join(vaultDir, filepath.FromSlash(pathPart+".md"))
			if _, err := os.Stat(target); err != nil {
				t.Errorf("%s: broken link %s", path, m[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err = v.Sync(ctx, p.ID)
	if err != nil || res.Written != 0 || res.Removed != 0 || len(res.Kept) != 0 {
		t.Fatalf("second sync: %#v %v", res, err)
	}
	editPath := filepath.Join("Tasks", "_CON ("+id("r", r.ID)+").md")
	path := filepath.Join(vaultDir, editPath)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte("\nuser's notes")...)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteRecord(ctx, p.ID, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.ExcludeDocument(ctx, p.ID, docs[1].ID, true); err != nil {
		t.Fatal(err)
	}
	res, err = v.Sync(ctx, p.ID)
	if err != nil || !slices.Contains(res.Kept, editPath) || res.Removed != 3 { // أحمد is only a mail contact once his task is gone
		t.Fatalf("removals: %#v %v", res, err)
	}
	if current, err := os.ReadFile(path); err != nil || string(current) != string(data) {
		t.Fatalf("edit overwritten: %v", err)
	}
	if current, err := os.ReadFile(foreign); err != nil || string(current) != "user [[unrelated]]" {
		t.Fatalf("foreign file changed: %v", err)
	}
	for _, test := range []string{"COM¹", "CON.txt", "LPT9", "NUL", "abc. ", `<>:"/\|?*[]`, "أحمد"} {
		name := filename(test)
		if name == "" || strings.HasSuffix(name, ".") || strings.ContainsAny(name, `<>:"/\|?*`) || reserved[strings.Split(name, ".")[0]] {
			t.Errorf("invalid Windows name %q from %q", name, test)
		}
	}
}

func id(prefix string, value int64) string {
	if prefix == "c" {
		return idFor("c:", value)
	}
	return idFor(prefix, value)
}

func TestSyncCancelsWhileVaultLockIsHeld(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := db.CreateProject(ctx, core.Project{Slug: "test", Name: "Test", RootDir: filepath.Join(t.TempDir(), "project")})
	if err != nil {
		t.Fatal(err)
	}
	v := New(db)
	root, err := v.openVault(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	lock, err := lockVault(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()

	deadline, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := v.Sync(deadline, p.ID)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected the held lock to honor the deadline: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("sync did not cancel while waiting for the OS lock")
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if res, err := v.Sync(ctx, p.ID); err != nil || res.Written != 1 {
		t.Fatalf("sync after releasing the lock: %+v %v", res, err)
	}
}

func TestSyncLongUnicodeFilename(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "pm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := db.CreateProject(ctx, core.Project{Slug: "emoji", Name: "Emoji", RootDir: filepath.Join(t.TempDir(), "root")})
	if err != nil {
		t.Fatal(err)
	}
	kind, title := "task", strings.Repeat("📌", 70)
	r, err := db.CreateRecord(ctx, p.ID, core.RecordPatch{Kind: &kind, Title: &title})
	if err != nil {
		t.Fatal(err)
	}
	got, err := New(db).Sync(ctx, p.ID)
	if err != nil || got.Written != 2 {
		t.Fatalf("%#v %v", got, err)
	}
	path := filepath.Join(p.RootDir, "vault", notePath("Tasks", title, " ("+idFor("r", r.ID)+")"))
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), title) {
		t.Fatalf("%s: %v", path, err)
	}
}

func TestCompanyRolesAreNotPeople(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := db.CreateProject(ctx, core.Project{Name: "Roles", Slug: "roles", RootDir: filepath.Join(t.TempDir(), "project")})
	if err != nil {
		t.Fatal(err)
	}
	task := "task"
	for _, owner := range []string{"Client", "Contractor", "المقاول", "Salma Adel"} {
		if _, err := db.CreateRecord(ctx, p.ID, core.RecordPatch{Kind: &task, Title: &owner, Owner: &owner}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := New(db).Sync(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	people, err := os.ReadDir(filepath.Join(p.RootDir, "vault", "People"))
	if err != nil || len(people) != 1 || people[0].Name() != "Salma Adel.md" {
		t.Fatal(people, err)
	}
}
