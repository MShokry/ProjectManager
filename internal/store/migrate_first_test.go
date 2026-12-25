package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// The first builds of schema 1 had fewer columns under the same number. This
// was found by upgrading a real database of that time.
func TestMigrationOfTheFirstBuilds(t *testing.T) {
	ctx := context.Background()
	for _, missing := range [][]string{
		{"documents.warning"},
		{"documents.warning", "records.closed_at", "sessions.history_id"},
	} {
		path := oldDatabase(t, 1)
		raw, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
		if err != nil {
			t.Fatal(err)
		}
		for _, column := range missing {
			table, name := filepath.Ext(column), ""
			table, name = column[:len(column)-len(table)], table[1:]
			if _, err := raw.Exec("ALTER TABLE " + table + " DROP COLUMN " + name); err != nil {
				t.Fatal(column, err)
			}
		}
		_ = raw.Close()
		before, columns := dump(t, path, nil)
		db, err := Open(ctx, path)
		if err != nil {
			t.Fatalf("without %v: %v", missing, err)
		}
		after, _ := dump(t, path, columns)
		for table := range columns {
			if before[table] != after[table] {
				t.Errorf("%s changed:\n%s\nbecame:\n%s", table, before[table], after[table])
			}
		}
		var empty int
		if err := db.db.QueryRow("SELECT count(*) FROM sessions WHERE history_id=''").Scan(&empty); err != nil || empty != 0 {
			t.Error("sessions without a history:", empty, err)
		}
		_ = db.Close()
	}
}
