package store

import (
	"context"
	"path/filepath"
	"testing"

	"projectmanager/internal/core"
)

func TestDeletingAProjectRemovesItsSettings(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	db, err := Open(ctx, filepath.Join(dir, "pm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := db.CreateProject(ctx, core.Project{Slug: "a", Name: "A", RootDir: filepath.Join(dir, "a")})
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != 1 {
		t.Fatalf("id = %d", p.ID)
	}
	for _, k := range []string{"project:1:instructions", "project:11:instructions"} {
		if err := db.SetSetting(ctx, k, "x"); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DeleteProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if v, _ := db.Setting(ctx, "project:1:instructions"); v != "" {
		t.Error("instructions of a deleted project are kept")
	}
	if v, _ := db.Setting(ctx, "project:11:instructions"); v != "x" {
		t.Error("another project's instructions were removed")
	}
}
