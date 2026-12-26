package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"projectmanager/internal/core"
)

func (s *Server) listDocuments(w http.ResponseWriter, r *http.Request, p core.Project) error {
	docs, err := s.Store.Documents(r.Context(), p.ID)
	if err != nil {
		return err
	}
	ignored, err := s.ignoredFolders(r.Context(), p.ID)
	if err != nil {
		return err
	}
	// Every folder that holds a document, and every ignored one.
	seen := map[string]bool{}
	for _, f := range ignored {
		seen[f] = true
	}
	shown := docs[:0:0]
	for _, d := range docs {
		if d.Source == "docs" {
			for dir := path.Dir(d.RelPath); dir != "."; dir = path.Dir(dir) {
				if d.Status != "missing" {
					seen[dir] = true
				}
			}
			if core.UnderFolder(d.RelPath, ignored) {
				continue
			}
		}
		shown = append(shown, d)
	}
	folders := []folder{}
	for _, name := range slices.Sorted(maps.Keys(seen)) {
		// A folder inside an ignored one is covered by it.
		if parent := path.Dir(name); core.UnderFolder(parent, ignored) {
			continue
		}
		folders = append(folders, folder{name, slices.Contains(ignored, name)})
	}
	writeJSON(w, 200, map[string]any{"documents": list(shown), "folders": folders, "ingest": s.Ingestor.Status(p.ID)})
	return nil
}

type folder struct {
	Path    string `json:"path"`
	Ignored bool   `json:"ignored"`
}

func (s *Server) ignoredFolders(ctx context.Context, project int64) ([]string, error) {
	value, err := s.Store.Setting(ctx, core.IgnoredKey(project))
	return core.IgnoredFolders(value), err
}

// ignoreFolder turns reading of one subfolder of the documents off or on.
func (s *Server) ignoreFolder(w http.ResponseWriter, r *http.Request, p core.Project) error {
	var in struct {
		Path    string `json:"path"`
		Ignored *bool  `json:"ignored"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Ignored == nil || in.Path == "." || !fs.ValidPath(in.Path) {
		return invalid("send a subfolder of the documents folder and ignored")
	}
	ctx := detached(r.Context())
	s.folderMu.Lock()
	defer s.folderMu.Unlock()
	list, err := s.ignoredFolders(ctx, p.ID)
	if err != nil {
		return err
	}
	list = slices.DeleteFunc(list, func(f string) bool {
		return f == in.Path || *in.Ignored && core.UnderFolder(f, []string{in.Path})
	})
	if *in.Ignored {
		list = append(list, in.Path)
	}
	slices.Sort(list)
	value, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if err := s.Store.SetSetting(ctx, core.IgnoredKey(p.ID), string(value)); err != nil {
		return err
	}
	s.Ingestor.Request(p.ID, false)
	writeJSON(w, 200, map[string]any{"ignored": list})
	return nil
}

// Size limits of uploads.
const (
	maxUploadFile  = 100 << 20
	maxUploadTotal = 1 << 30
)

var uploadTypes = []string{".pdf", ".docx", ".xlsx", ".pptx", ".html", ".htm", ".md", ".txt", ".csv", ".eml", ".png", ".jpg", ".jpeg", ".tif", ".tiff"}

// reserved reports a name Windows keeps for devices.
func reserved(name string) bool {
	base, _, _ := strings.Cut(strings.ToUpper(name), ".")
	base = strings.TrimRight(base, " ")
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	r := []rune(base)
	return len(r) == 4 && (string(r[:3]) == "COM" || string(r[:3]) == "LPT") && strings.ContainsRune("0123456789¹²³", r[3])
}

// checkFileName returns why a name cannot be used, or "".
func checkFileName(name string) string {
	switch {
	case name == "" || name == "." || name == "..":
		return "the file has no name"
	case strings.ContainsAny(name, `/\`):
		return "the name holds a path"
	case strings.ContainsAny(name, `<>:"|?*`) || strings.IndexFunc(name, unicode.IsControl) >= 0:
		return "the name holds characters that Windows does not allow"
	case strings.HasPrefix(name, ".") || strings.HasPrefix(name, "~$"):
		return "hidden and temporary files are not read"
	case strings.TrimRight(name, " .") != name:
		return "the name ends with a space or a dot"
	case reserved(name):
		return "the name is reserved by Windows"
	case len(name) > 200:
		return "the name is too long"
	case !slices.Contains(uploadTypes, strings.ToLower(filepath.Ext(name))):
		return "this file type is not supported"
	}
	return ""
}

// rawFileName is the name as sent; multipart.Part.FileName would hide a path.
func rawFileName(p *multipart.Part) string {
	_, params, err := mime.ParseMediaType(p.Header.Get("Content-Disposition"))
	if err != nil {
		return ""
	}
	return params["filename"]
}

type rejected struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// save writes one upload into dir without replacing any file.
func save(dir, name string, src io.Reader) (string, error) {
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, io.LimitReader(src, maxUploadFile+1))
	if err = errors.Join(err, tmp.Close()); err != nil {
		return "", err
	}
	if n > maxUploadFile {
		return "", invalid("larger than 100 MB")
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	final := name
	for i := 2; ; i++ {
		// Creating first claims the name; the rename then fills it.
		f, err := os.OpenFile(filepath.Join(dir, final), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			if err = f.Close(); err != nil {
				return "", err
			}
			break
		}
		if !errors.Is(err, fs.ErrExist) || i > 1000 {
			return "", err
		}
		final = fmt.Sprintf("%s (%d)%s", stem, i, ext)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, final)); err != nil {
		os.Remove(filepath.Join(dir, final))
		return "", err
	}
	return final, nil
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request, p core.Project) error {
	// An external documents folder is the user's own and is only read.
	root, err := canonical(p.RootDir)
	if err != nil {
		return err
	}
	dir, err := canonical(p.DocsDir)
	if err != nil {
		return err
	}
	if fold(dir) != fold(filepath.Join(root, "docs")) {
		return conflict("this project reads your own documents folder; add files there, then scan")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadTotal)
	mr, err := r.MultipartReader()
	if err != nil {
		return invalid("send the files as multipart/form-data")
	}
	saved, bad := []string{}, []rejected{}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			if len(saved) > 0 {
				s.Ingestor.Request(p.ID, false)
			}
			return invalid("the upload stopped before the end; %d file(s) were saved", len(saved))
		}
		if part.FormName() != "file" {
			continue
		}
		name := rawFileName(part)
		if reason := checkFileName(name); reason != "" {
			bad = append(bad, rejected{name, reason})
			continue
		}
		final, err := save(dir, name, part)
		var e *apiError
		switch {
		case errors.As(err, &e):
			bad = append(bad, rejected{name, e.message})
		case err != nil:
			log.Printf("save upload %q: %v", name, err)
			bad = append(bad, rejected{name, "the file could not be saved"})
		default:
			saved = append(saved, final)
		}
	}
	if len(saved) > 0 {
		s.Ingestor.Request(p.ID, false)
	}
	writeJSON(w, 201, map[string]any{"saved": saved, "rejected": bad})
	return nil
}

func (s *Server) exclude(w http.ResponseWriter, r *http.Request, p core.Project) error {
	doc, err := pathID(r, "doc")
	if err != nil {
		return err
	}
	var in struct {
		Excluded *bool `json:"excluded"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Excluded == nil {
		return invalid("excluded is required")
	}
	ctx := detached(r.Context())
	if err := s.Store.ExcludeDocument(ctx, p.ID, doc, *in.Excluded); err != nil {
		return err
	}
	if !*in.Excluded {
		s.Ingestor.Request(p.ID, false)
	}
	s.Vault.Request(p.ID)
	d, err := s.Store.Document(ctx, p.ID, doc)
	if err != nil {
		return err
	}
	writeJSON(w, 200, d)
	return nil
}

func (s *Server) setDocumentMain(w http.ResponseWriter, r *http.Request, p core.Project) error {
	id, err := pathID(r, "doc")
	if err != nil {
		return err
	}
	var in struct {
		Main *bool `json:"main"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Main == nil {
		return invalid("main is required")
	}
	doc, err := s.Store.SetDocumentMain(detached(r.Context()), p.ID, id, *in.Main)
	if err != nil {
		return err
	}
	s.Vault.Request(p.ID)
	writeJSON(w, 200, doc)
	return nil
}

func (s *Server) scan(w http.ResponseWriter, r *http.Request, p core.Project) error {
	var in struct {
		Force bool `json:"force"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	s.Ingestor.Request(p.ID, in.Force)
	writeJSON(w, 202, s.Ingestor.Status(p.ID))
	return nil
}

// intParam reads a bounded number from the query.
func intParam(r *http.Request, name string, def, lo, hi int) (int, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		return 0, invalid("%s must be a number from %d to %d", name, lo, hi)
	}
	return n, nil
}

func (s *Server) search(w http.ResponseWriter, r *http.Request, p core.Project) error {
	q := r.URL.Query().Get("q")
	if len([]rune(q)) > 500 {
		return invalid("the search text is too long")
	}
	limit, err := intParam(r, "limit", 8, 1, 20)
	if err != nil {
		return err
	}
	hits := []core.Hit{}
	if strings.TrimSpace(q) != "" {
		if hits, err = s.Store.Search(r.Context(), p.ID, q, limit); err != nil {
			return err
		}
	}
	writeJSON(w, 200, map[string]any{"hits": list(hits)})
	return nil
}

func (s *Server) chunks(w http.ResponseWriter, r *http.Request, p core.Project) error {
	id, err := pathID(r, "chunk")
	if err != nil {
		return err
	}
	around, err := intParam(r, "around", 1, 0, 2)
	if err != nil {
		return err
	}
	cs, err := s.Store.Chunks(r.Context(), p.ID, id, around)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"chunks": list(cs)})
	return nil
}
