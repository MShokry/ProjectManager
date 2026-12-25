package store

import (
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateDocumentWeight(t *testing.T) {
	ctx := t.Context()
	if path := os.Getenv("PM_TEST_MIGRATE_DB"); path != "" {
		db, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		doc, err := db.Document(ctx, 1, 1)
		if err != nil || doc.Title != "Legacy plan" || doc.Main {
			t.Fatal(doc, err)
		}
		hits, err := db.Search(ctx, 1, "engineering", 3)
		if err != nil || len(hits) != 1 || hits[0].Main {
			t.Fatal(hits, err)
		}
		return
	}
	path := filepath.Join(t.TempDir(), "v1.db")
	schema, err := os.ReadFile("testdata/schema-v1.sql")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, string(schema)+`
		INSERT INTO projects (slug,name,root_dir,docs_dir,created_at,updated_at)
			VALUES ('plan','Plan','root','docs','','');
		INSERT INTO documents (project_id,source,rel_path,title,ext,size,mtime_ns,sha256,status)
			VALUES (1,'docs','plan.txt','Legacy plan','.txt',20,1,'hash','ready');
		INSERT INTO chunks (project_id,document_id,ord,locator,body)
			VALUES (1,1,0,'part 1','Engineering plan');
		INSERT INTO chunks_fts (rowid,title,heading,body)
			VALUES (1,'legacy plan','','engineering plan');`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMigrateDocumentWeight$")
			cmd.Env = append(os.Environ(), "PM_TEST_MIGRATE_DB="+path)
			out, err := cmd.CombinedOutput()
			if err != nil {
				err = fmt.Errorf("%w: %s", err, out)
			}
			results <- err
		}()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if v, err := InspectSchema(ctx, path); err != nil || v != SchemaVersion {
		t.Fatal(v, err)
	}
}

func TestMainDocumentRanking(t *testing.T) {
	db, _ := openTest(t)
	ctx := t.Context()
	p := projectTest(t, db, "weights")
	seedDoc(t, db, p.ID, "Alpha", []string{"equal bridge", "engineering placeholder"})
	seedDoc(t, db, p.ID, "Beta", []string{"equal bridge", "engineering engineering engineering"})
	docs, err := db.Documents(ctx, p.ID)
	if err != nil || len(docs) != 2 || docs[0].Main || docs[1].Main {
		t.Fatal(docs, err)
	}
	assertFirst := func(q, title string, main bool) {
		t.Helper()
		hits, err := db.Search(ctx, p.ID, q, 2)
		if err != nil || len(hits) != 2 || hits[0].DocTitle != title || hits[0].Main != main {
			t.Fatal(q, hits, err)
		}
		chunks, err := db.Chunks(ctx, p.ID, hits[0].ID, 0)
		if err != nil || len(chunks) != 1 || chunks[0].Main != main {
			t.Fatal(chunks, err)
		}
	}
	if _, err := db.SetDocumentMain(ctx, p.ID, docs[1].ID, true); err != nil {
		t.Fatal(err)
	}
	assertFirst("equal bridge", "Beta", true)
	if _, err := db.SetDocumentMain(ctx, p.ID, docs[1].ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetDocumentMain(ctx, p.ID, docs[0].ID, true); err != nil {
		t.Fatal(err)
	}
	assertFirst("engineering", "Beta", false)
}

func TestNewerDatabaseMessage(t *testing.T) {
	db, path := openTest(t)
	if _, err := db.db.Exec("PRAGMA user_version=99"); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(t.Context(), path); err == nil || !strings.Contains(err.Error(), "pm rollback --database") {
		t.Fatal(err)
	}
}
