package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"projectmanager/internal/core"
)

// oldDatabase builds a database as schema 1 or 2 left it, with data in every table.
func oldDatabase(t *testing.T, version int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pm.db")
	db, err := sql.Open("sqlite", databaseURL(path, "rwc", true))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ddl := schema
	if version == 1 {
		ddl = strings.Replace(ddl, "  main INTEGER NOT NULL DEFAULT 0,\n", "", 1)
		ddl = strings.Replace(ddl, "PRAGMA user_version = 2;", "PRAGMA user_version = 1;", 1)
	}
	if _, err := db.Exec(ddl); err != nil {
		t.Fatal(err)
	}
	main := ""
	if version == 2 {
		main = "UPDATE documents SET main=1 WHERE id=7;"
	}
	_, err = db.Exec(`
INSERT INTO projects VALUES(3,'site','Site','d','/tmp/pm-old/site','/tmp/pm-old/site/docs','active',0,'2026-01-01T00:00:00Z','2026-01-02T00:00:00Z');
INSERT INTO documents(id,project_id,source,rel_path,title,ext,size,mtime_ns,sha256,status,warning,meta) VALUES
 (7,3,'docs','Contract.md','Contract','.md',10,1,'x','ready','part not read','{}'),
 (8,3,'docs','Plan Rev 1.txt','Plan Rev 1','.txt',10,1,'y','excluded','','{}');
INSERT INTO chunks(id,project_id,document_id,ord,locator,heading,body) VALUES
 (21,3,7,0,'part 1','Contract','Contract signed on 6 September 2026.
6.1 Advance payment.
6.7 Payment within 45 days.'),
 (22,3,7,1,'part 2','Contract','continued text
12.2 Damages are limited to 10%.'),
 (23,3,7,2,'part 3','Contract','more of the same clause');
INSERT INTO chunks_fts(rowid,title,heading,body) VALUES(21,'contract','contract','payment within 45 days');
INSERT INTO records VALUES(31,3,'milestone','Handover','b','done','Omar','2026-03-01','high',0,0,'{"a":1}','[{"ref":"c:21","doc_title":"Contract","locator":"p"}]','2026-01-01T00:00:00Z','2026-03-02T00:00:00Z','2026-03-02T00:00:00Z'),
 (32,3,'risk','Late','','open','','','',4,5,'{}','[]','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','');
INSERT INTO proposals VALUES(41,3,'update',32,'{"owner":"Salma","due":"2026-04-01"}','[]','why','pending','2026-01-01T00:00:00Z','');
INSERT INTO sessions VALUES('s1','h1',3,'sonnet',4,2,100,0.5,1,'2026-01-01T00:00:00Z');
INSERT INTO turns(id,session_id,scope,question,answer,status,citations,created_at) VALUES('t1','s1',3,'q','a [1]','grounded','[{"n":1,"ref":"c:21"}]','2026-01-01T00:00:00Z');
INSERT INTO retrievals VALUES(51,'s1','t1',3,'c:21','shown','2999-01-01T00:00:00Z');
INSERT INTO settings VALUES('language','ar');
` + main)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// dump returns every row of every ordinary table, limited to the given columns.
func dump(t *testing.T, path string, columns map[string]string) (map[string]string, map[string]string) {
	t.Helper()
	db, err := sql.Open("sqlite", databaseURL(path, "ro", false))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if columns == nil {
		columns = map[string]string{}
		for _, table := range []string{"projects", "documents", "chunks", "records", "proposals", "sessions", "turns", "retrievals", "settings"} {
			var list string
			if err := db.QueryRow("SELECT group_concat(name) FROM pragma_table_info(?)", table).Scan(&list); err != nil {
				t.Fatal(err)
			}
			columns[table] = list
		}
	}
	out := map[string]string{}
	for table, list := range columns {
		rows, err := db.Query("SELECT " + list + " FROM " + table + " ORDER BY 1")
		if err != nil {
			t.Fatal(err)
		}
		names, _ := rows.Columns()
		for rows.Next() {
			values := make([]any, len(names))
			pointers := make([]any, len(names))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				t.Fatal(err)
			}
			out[table] += fmt.Sprintln(values...)
		}
		rows.Close()
	}
	return out, columns
}

func TestMigrationLosesNothing(t *testing.T) {
	ctx := context.Background()
	for _, version := range []int{1, 2} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			path := oldDatabase(t, version)
			before, columns := dump(t, path, nil)
			db, err := Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			after, _ := dump(t, path, columns)
			for table := range columns {
				if before[table] != after[table] {
					t.Errorf("%s changed:\n%s\nbecame:\n%s", table, before[table], after[table])
				}
			}
			copyPath := UpgradeCopy(path)
			copied, _ := dump(t, copyPath, columns)
			if v, err := InspectSchema(ctx, copyPath); err != nil || v != version {
				t.Fatal("copy before upgrade:", v, err)
			}
			for table := range columns {
				if before[table] != copied[table] {
					t.Errorf("copy of %s differs", table)
				}
			}
			p, err := db.Project(ctx, 3)
			if err != nil || p.OurParty != "" || fmt.Sprint(p.Weekend) != "[5 6]" || p.Holidays == nil {
				t.Fatalf("project: %+v %v", p, err)
			}
			r, err := db.Record(ctx, 3, 31)
			if err != nil || r.ClosedAt != "2026-03-02T00:00:00Z" || r.DoneOn != "" || r.Baseline != "" || r.Due != "2026-03-01" || r.DateRule != nil || r.Repeat != nil {
				t.Fatalf("record: %+v %v", r, err)
			}
			docs, err := db.Documents(ctx, 3)
			if err != nil || len(docs) != 2 {
				t.Fatal(docs, err)
			}
			for _, d := range docs {
				if d.ID == 7 && (d.Type != "contract" || !d.Current || d.DocDate != "2026-09-06" || d.Main != (version == 2)) {
					t.Fatalf("contract metadata: %+v", d)
				}
			}
			chunks, err := db.Chunks(ctx, 3, 22, 1)
			if err != nil || chunks[0].Clause != "intro" || chunks[1].Clause != "6.7" || chunks[2].Clause != "12.2" {
				t.Fatalf("clauses: %+v %v", chunks, err)
			}
			// A proposal made before the upgrade can still be accepted.
			if _, got, err := db.DecideProposal(ctx, 3, 41, true); err != nil || got.Owner != "Salma" || got.Due != "2026-04-01" {
				t.Fatal(got, err)
			}
			// Editing an old dated record keeps its old date as the contract date.
			due := "2026-05-01"
			got, err := db.UpdateRecord(ctx, 3, 31, patchDue(due))
			if err != nil || got.Baseline != "2026-03-01" || got.Due != due {
				t.Fatal("old date lost:", got.Baseline, got.Due, err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			again, err := Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			_ = again.Close()
		})
	}
}

func TestFailedMigrationChangesNothing(t *testing.T) {
	path := oldDatabase(t, 2)
	db, err := sql.Open("sqlite", databaseURL(path, "rw", true))
	if err != nil {
		t.Fatal(err)
	}
	// The last step of the migration collides with this table.
	if _, err := db.Exec("CREATE TABLE setup_items(x)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	before, columns := dump(t, path, nil)
	if d, err := Open(context.Background(), path); err == nil {
		d.Close()
		t.Fatal("migration should fail")
	}
	after, now := dump(t, path, nil)
	if fmt.Sprint(columns) != fmt.Sprint(now) || fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatal("a failed migration changed the database")
	}
	if v, err := InspectSchema(context.Background(), path); err != nil || v != 2 {
		t.Fatal(v, err)
	}
	if _, err := os.Stat(UpgradeCopy(path)); err != nil {
		t.Fatal(err)
	}
}

func patchDue(date string) core.RecordPatch { return core.RecordPatch{Due: &date} }
