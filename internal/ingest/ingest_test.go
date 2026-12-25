package ingest

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"projectmanager/internal/core"
	"projectmanager/internal/extract"
	"projectmanager/internal/ocr"
	"projectmanager/internal/store"
)

func TestScanLifecycleAndReadOnlySources(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := db.CreateProject(ctx, core.Project{Slug: "site", Name: "Site", RootDir: filepath.Join(t.TempDir(), "site")})
	if err != nil {
		t.Fatal(err)
	}
	notes := filepath.Join(p.RootDir, "vault", "Notes")
	for _, dir := range []string{p.DocsDir, notes} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(dir, name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	good := write(p.DocsDir, "original.txt", "خطة المشروع engineering")
	bad := write(p.DocsDir, "broken.pdf", "%PDF-broken bytes")
	ignored := write(p.DocsDir, ".hidden.txt", "hiddenword")
	lockfile := write(p.DocsDir, "~$lock.txt", "lockword")
	note := write(notes, "note.md", "# Operations\nobservations أحمد")
	outside := write(t.TempDir(), "outside.txt", "symlinkword")
	link := filepath.Join(p.DocsDir, "escape.txt")
	if err := os.Symlink(outside, link); err != nil && !errors.Is(err, os.ErrPermission) {
		t.Logf("cannot make symlink fixture: %v", err)
	}
	hash := func(paths ...string) [32]byte {
		t.Helper()
		h := sha256.New()
		for _, path := range paths {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			h.Write(b)
		}
		var sum [32]byte
		h.Sum(sum[:0])
		return sum
	}
	done := make(chan int64, 4)
	worker := New(db, nil, func(id int64) { done <- id })
	exit := make(chan error, 1)
	go func() { exit <- worker.Run(ctx) }()
	scan := func(force bool, processed, failed int) {
		t.Helper()
		worker.Request(p.ID, force)
		select {
		case id := <-done:
			if id != p.ID {
				t.Fatalf("callback project: %d", id)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("scan timeout")
		}
		s := worker.Status(p.ID)
		if s.Running || s.Processed != processed || s.Failed != failed || s.Done != s.Total || s.LastScan == "" {
			t.Fatalf("scan status: %#v, want %d processed and %d failed", s, processed, failed)
		}
	}
	query := func(q string, want int) []core.Hit {
		t.Helper()
		h, err := db.Search(ctx, p.ID, q, 20)
		if err != nil || len(h) != want {
			t.Fatalf("%s: %v (%v), want %d", q, h, err, want)
		}
		return h
	}
	before := hash(good, bad, ignored, lockfile, note, outside)
	scan(false, 3, 1)
	for _, hit := range []core.Hit{query("مشروع", 1)[0], query("احمد", 1)[0]} {
		if doc, err := db.SetDocumentMain(ctx, p.ID, hit.DocumentID, true); err != nil || !doc.Main {
			t.Fatal(doc, err)
		}
	}
	query("hiddenword lockword symlinkword", 0)
	scan(false, 0, 1)
	if !query("احمد", 1)[0].Main || !query("مشروع", 1)[0].Main {
		t.Fatal("rescan cleared the document weight")
	}
	changedMtime := time.Now().Add(-time.Hour)
	if err := os.Chtimes(good, changedMtime, changedMtime); err != nil {
		t.Fatal(err)
	}
	scan(false, 0, 1)
	if after := hash(good, bad, ignored, lockfile, note, outside); before != after {
		t.Fatal("input files changed")
	}
	scan(true, 3, 1)
	if !query("احمد", 1)[0].Main {
		t.Fatal("forced reread cleared note weight")
	}
	write(p.DocsDir, "original.txt", "changed engineering schedule")
	scan(false, 1, 1)
	query("مشروع", 0)
	changed := query("changed", 1)[0]
	if !changed.Main {
		t.Fatal("file changes cleared the document weight")
	}
	renamed := filepath.Join(p.DocsDir, "renamed.txt")
	if err := os.Rename(good, renamed); err != nil {
		t.Fatal(err)
	}
	scan(false, 1, 1)
	r := query("changed", 1)[0]
	if r.DocumentID == changed.DocumentID || r.DocTitle != "renamed" {
		t.Fatalf("renamed hit: %#v", r)
	}
	doc, err := db.Document(ctx, p.ID, changed.DocumentID)
	if err != nil || doc.Status != "missing" {
		t.Fatal(doc, err)
	}
	if err := db.ExcludeDocument(ctx, p.ID, r.DocumentID, true); err != nil {
		t.Fatal(err)
	}
	scan(true, 2, 1)
	query("changed", 0)
	if err := db.ExcludeDocument(ctx, p.ID, r.DocumentID, false); err != nil {
		t.Fatal(err)
	}
	scan(false, 1, 1)
	query("changed", 1)
	if err := os.Remove(renamed); err != nil {
		t.Fatal(err)
	}
	scan(false, 0, 1)
	query("changed", 0)
	cancel()
	select {
	case err := <-exit:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not cancel within 2 seconds")
	}
}

func TestQueueMergeAndCancelActive(t *testing.T) {
	worker := New(nil, nil, nil)
	worker.Request(2, false)
	worker.Request(2, true)
	worker.Request(2, false)
	worker.Request(3, false)
	id, force, ok := worker.pop()
	if !ok || id != 2 || !force {
		t.Fatalf("first: %d %t %t", id, force, ok)
	}
	id, force, ok = worker.pop()
	if !ok || id != 3 || force {
		t.Fatalf("second: %d %t %t", id, force, ok)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "cancel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := db.CreateProject(ctx, core.Project{Slug: "cancel", Name: "Cancel", RootDir: filepath.Join(t.TempDir(), "root")})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.DocsDir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(p.DocsDir, "large.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(extract.MaxFileSize); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	worker = New(db, nil, nil)
	exit := make(chan error, 1)
	worker.Request(p.ID, true)
	go func() { exit <- worker.Run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for worker.Status(p.ID).Current == "" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if worker.Status(p.ID).Current == "" {
		t.Fatal("worker never began processing")
	}
	cancel()
	select {
	case err := <-exit:
		if !errors.Is(err, context.Canceled) || worker.Status(p.ID).Running {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("active worker did not cancel within 2 seconds")
	}
}

func TestChunkBoundariesAndHeaders(t *testing.T) {
	rows := [][]string{{"Name", "أحمد"}}
	for n := range 100 {
		rows = append(rows, []string{fmt.Sprint(n), strings.Repeat("ناصر ", 22)})
	}
	pages := []extract.Part{
		{Locator: "p. 1", Heading: "Introduction", Text: strings.Repeat("المشروع الهندسي. ", 160)},
		{Locator: "p. 2", Text: "distinct second page"},
		{Locator: "sheet Budget", Heading: "Budget", Rows: rows},
	}
	chunks, err := chunk(t.Context(), pages)
	if err != nil {
		t.Fatal(err)
	}
	var textPages, tables int
	for _, c := range chunks {
		if len([]rune(c.Body)) > target {
			t.Fatalf("oversize %s", c.Locator)
		}
		if c.Locator == "p. 1" {
			textPages++
		}
		if strings.Contains(c.Body, "distinct") && c.Locator != "p. 2" {
			t.Fatal("pages mixed")
		}
		if strings.HasPrefix(c.Locator, "sheet Budget, rows ") {
			tables++
			if !strings.HasPrefix(c.Body, "Name | أحمد\n") {
				t.Fatalf("no repeated header at %s", c.Locator)
			}
		}
	}
	if textPages < 2 || tables < 2 {
		t.Fatalf("chunks: %d PDF and %d sheet", textPages, tables)
	}
}

func TestTextFormatsBecomeSearchableWithLocators(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "formats.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := db.CreateProject(ctx, core.Project{Slug: "formats", Name: "Formats", RootDir: filepath.Join(t.TempDir(), "root")})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.DocsDir, 0700); err != nil {
		t.Fatal(err)
	}
	locations := map[string]string{
		".txt": "part 1", ".md": "heading Overview", ".html": "heading Overview", ".csv": "sheet CSV, rows",
		".eml": "body", ".docx": "part 1", ".xlsx": "sheet Budget, rows", ".pptx": "slide 1", ".pdf": "p. 1",
	}
	for ext := range locations {
		path := filepath.Join("..", "..", "testdata", "formats", "report"+ext)
		if ext == ".pdf" {
			path = filepath.Join("..", "..", "testdata", "mixed.pdf")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p.DocsDir, "report"+ext), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	worker := New(db, nil, nil)
	status := core.IngestStatus{}
	if err := worker.scan(ctx, p.ID, false, &status); err != nil || status.Processed != len(locations) || status.Failed != 0 {
		t.Fatalf("scan: %+v (%v)", status, err)
	}
	hits, err := db.Search(ctx, p.ID, "Engineering schedule", 20)
	if err != nil || len(hits) != len(locations) {
		t.Fatalf("English search: %d hits (%v)", len(hits), err)
	}
	for _, h := range hits {
		doc, err := db.Document(ctx, p.ID, h.DocumentID)
		if err != nil || locations[doc.Ext] == "" || !strings.HasPrefix(h.Locator, locations[doc.Ext]) {
			t.Fatalf("locator %q for %s (%v)", h.Locator, doc.Ext, err)
		}
	}
	hits, err = db.Search(ctx, p.ID, "احمد مشروع", 20)
	if err != nil || len(hits) != len(locations)-1 {
		t.Fatalf("Arabic search: %d hits (%v)", len(hits), err)
	}
}

func TestVisionResultsBecomeSearchable(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS Vision")
	}
	ctx := t.Context()
	engine, info, err := ocr.Detect(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !engine.Available() || !info.Arabic {
		t.Skipf("Arabic Vision engine unavailable: %s", info.Hint)
	}
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "vision.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject(ctx, core.Project{Slug: "vision", Name: "Vision", RootDir: filepath.Join(t.TempDir(), "project")})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(project.DocsDir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bilingual.png", "bilingual.jpg", "bilingual.tiff", "mixed.pdf"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(project.DocsDir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	status := core.IngestStatus{}
	if err := New(db, engine, nil).scan(ctx, project.ID, false, &status); err != nil {
		t.Fatal(err)
	}
	docs, err := db.Documents(ctx, project.ID)
	if err != nil || len(docs) != 4 {
		t.Fatalf("documents: %#v (%v)", docs, err)
	}
	for _, doc := range docs {
		if doc.Status == "needs_ocr" && ocr.UnavailableMessage(doc.Error) {
			t.Skipf("Vision recognition engine unavailable: %s", doc.Error)
		}
		if doc.Status != "ready" || doc.OCRPages != 1 {
			t.Fatalf("unexpected OCR status: %+v", doc)
		}
	}
	hits, err := db.Search(ctx, project.ID, "مشروع احمد", 20)
	if err != nil || len(hits) != 4 {
		t.Fatalf("Arabic OCR search returned %d hits (%v)", len(hits), err)
	}
	for _, hit := range hits {
		want := "p. 1"
		if hit.DocTitle == "mixed" {
			want = "p. 2"
		}
		if hit.Locator != want {
			t.Fatalf("%s: %s, want %s", hit.DocTitle, hit.Locator, want)
		}
	}
}

func TestCSVLocatorCountsPhysicalLines(t *testing.T) {
	file := filepath.Join(t.TempDir(), "data.csv")
	data := "\nItem,Owner\n\n\"Two\nlines\",Ali\n\nFinal,Nora\n"
	if err := os.WriteFile(file, []byte(data+`"Another
multiline",Sam`), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := extract.File(t.Context(), file, nil)
	if err != nil {
		t.Fatal(err)
	}
	chunks, err := chunk(t.Context(), out.Parts)
	if err != nil || len(chunks) != 1 || chunks[0].Locator != "sheet CSV, rows 2-9" || !strings.Contains(chunks[0].Body, "Final | Nora") {
		t.Fatalf("%#v %v", chunks, err)
	}
}

func TestIngestPersistsAndClearsExtractionWarning(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "warn.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := db.CreateProject(ctx, core.Project{Slug: "warnings", Name: "Warnings", RootDir: filepath.Join(t.TempDir(), "root")})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.DocsDir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(p.DocsDir, "minutes.eml")
	msg := `Subject: Minutes
Content-Type: multipart/mixed; boundary=x

--x
Content-Type: text/plain

Budget approval
--x
Content-Type: application/zip
Content-Disposition: attachment; filename=a.zip

omitted
--x--
`
	worker := New(db, nil, nil)
	for _, tc := range []struct{ data, warn string }{{msg, "1 attachment not read: a.zip"}, {"Subject: Minutes\n\nBudget approval", ""}} {
		if err := os.WriteFile(file, []byte(tc.data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := worker.scan(ctx, p.ID, true, &core.IngestStatus{}); err != nil {
			t.Fatal(err)
		}
		docs, err := db.Documents(ctx, p.ID)
		if err != nil || len(docs) != 1 || docs[0].Warning != tc.warn || docs[0].Status != "ready" || docs[0].Error != "" {
			t.Fatalf("documents %#v %v", docs, err)
		}
		hits, err := db.Search(ctx, p.ID, "budget approval", 1)
		if err != nil || len(hits) != 1 || hits[0].Excerpt != "Budget approval" {
			t.Fatalf("%#v %v", hits, err)
		}
	}
}
