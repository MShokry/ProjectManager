//go:build unix

package main

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"projectmanager/internal/server"
	"projectmanager/internal/store"
	"projectmanager/internal/update"
)

func TestRollbackRestoresCompatibleBackup(t *testing.T) {
	ctx := t.Context()
	home, dir := t.TempDir(), t.TempDir()
	path := filepath.Join(dir, "pm")
	old := "#!/bin/sh\ncase $1 in version) echo 0.1.0;; schema-version) echo 1;; esac\n"
	for file, content := range map[string]string{path: "new binary", update.Previous(path): old} {
		if err := os.WriteFile(file, []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	backup := update.BackupPath(home, "0.2.0")
	if err := os.MkdirAll(filepath.Dir(backup), 0700); err != nil {
		t.Fatal(err)
	}
	schema, err := os.ReadFile("../../internal/store/testdata/schema-v1.sql")
	if err != nil {
		t.Fatal(err)
	}
	source, err := sql.Open("sqlite", backup)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.Exec(string(schema) + "INSERT INTO settings VALUES ('marker','before update');"); err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(home, "pm.db")
	db, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(ctx, "marker", "after update"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	var output bytes.Buffer
	lock, err := server.AcquireInstance(home)
	if err != nil || lock == nil {
		t.Fatal(err)
	}
	if err := rollback(ctx, home, path, "0.2.0", false, &output); err == nil || !strings.Contains(err.Error(), "stop pm") {
		t.Error(err)
	}
	server.ReleaseInstance(lock)
	if err := rollback(ctx, home, path, "0.2.0", false, &output); err == nil || !strings.Contains(err.Error(), "--database") {
		t.Fatal(err)
	}
	if err := rollback(ctx, home, path, "0.2.0", true, &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "Current database saved") || !strings.Contains(output.String(), "Restored pm 0.1.0") {
		t.Fatal(output.String())
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != old {
		t.Fatal(string(got), err)
	}
	if got, err := os.ReadFile(update.Previous(path)); err != nil || string(got) != "new binary" {
		t.Fatal(string(got), err)
	}
	copies, err := filepath.Glob(filepath.Join(home, "backups", "saved-*.db"))
	if err != nil || len(copies) != 1 {
		t.Fatal(copies, err)
	}
	for _, check := range []struct {
		path, value string
		version     int
	}{{dbPath, "before update", 1}, {copies[0], "after update", store.SchemaVersion}} {
		if got, err := store.InspectSchema(ctx, check.path); err != nil || got != check.version {
			t.Fatal(got, err)
		}
		db, err := sql.Open("sqlite", check.path)
		if err != nil {
			t.Fatal(err)
		}
		var value string
		err = db.QueryRow("SELECT value FROM settings WHERE key='marker'").Scan(&value)
		db.Close()
		if err != nil || value != check.value {
			t.Fatal(value, err)
		}
	}
}
