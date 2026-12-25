package vault

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"projectmanager/internal/core"
	"projectmanager/internal/textnorm"
)

type note struct {
	id, path, title, body string
	links                 map[string]bool
	status, due           string
	main                  bool
}

func (n *note) render(paths map[string]string, notes map[string]*note) []byte {
	var targets []string
	for id := range n.links {
		if paths[id] != "" {
			targets = append(targets, id)
		}
	}
	sort.Slice(targets, func(i, j int) bool {
		a, b := targets[i], targets[j]
		if n.id == "home" && strings.HasPrefix(paths[a], "Documents/") && strings.HasPrefix(paths[b], "Documents/") && notes[a].main != notes[b].main {
			return notes[a].main
		}
		return paths[a] < paths[b]
	})
	var b strings.Builder
	fmt.Fprintf(&b, "---\npm_managed: true\npm_id: %s\n---\n# %s\n", n.id, line(n.title))
	if n.body != "" {
		b.WriteByte('\n')
		b.WriteString(n.body)
		b.WriteByte('\n')
	}
	section := ""
	for _, id := range targets {
		path := filepath.ToSlash(paths[id])
		target := strings.TrimSuffix(path, ".md")
		next := "Links"
		if n.id == "home" {
			next, _, _ = strings.Cut(path, "/")
		}
		if next != section {
			fmt.Fprintf(&b, "\n## %s\n", next)
			section = next
		}
		note := notes[id]
		title := strings.NewReplacer("[", "", "]", "", "|", "–", "<", "&lt;", ">", "&gt;").Replace(note.title)
		title = strings.Join(strings.Fields(title), " ")
		if title == "" {
			title = filepath.Base(target)
		}
		fmt.Fprintf(&b, "- [[%s|%s]]", target, title)
		if n.id == "home" && note.main {
			b.WriteString(" · Main document")
		}
		if n.id == "home" && note.status != "" {
			fmt.Fprintf(&b, " · %s", line(note.status))
			if note.due != "" {
				fmt.Fprintf(&b, " · Due %s", note.due)
			}
		}
		b.WriteByte('\n')
	}
	content := b.String()
	sum := sha256.Sum256([]byte(content))
	index := strings.Index(content, "\n---\n")
	return []byte(fmt.Sprintf("%s\npm_hash: %x%s", content[:index], sum, content[index:]))
}

func line(text string) string {
	text = strings.NewReplacer("[", "\\[", "]", "\\]", "<", "&lt;", ">", "&gt;").Replace(text)
	return strings.Join(strings.Fields(text), " ")
}

var reserved = func() map[string]bool {
	m := map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true}
	for _, prefix := range []string{"COM", "LPT"} {
		for _, number := range "123456789¹²³" {
			m[prefix+string(number)] = true
		}
	}
	return m
}()

func filename(title string) string {
	title = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*[]#^`, r) {
			return -1
		}
		return r
	}, title)
	title = strings.Trim(strings.TrimSpace(title), ". ")
	const maxStemBytes = 230 // Leaves room for the longest record ID and ".md".
	bytes, runes, end := 0, 0, 0
	for end < len(title) && runes < 80 {
		n := norm.NFD.NextBoundaryInString(title[end:], true)
		if n < 1 {
			break
		}
		segment := title[end : end+n]
		bytes += max(n, len(norm.NFD.String(segment)))
		runes += utf8.RuneCountInString(segment)
		if bytes > maxStemBytes || runes > 80 {
			break
		}
		end += n
	}
	title = strings.TrimRight(title[:end], ". ")
	if title == "" {
		return "Untitled"
	}
	stem, _, _ := strings.Cut(title, ".")
	if reserved[strings.ToUpper(strings.TrimRight(stem, " "))] {
		return "_" + string([]rune(title)[:min(79, len([]rune(title)))])
	}
	return title
}

func notePath(dir, title, suffix string) string {
	return filepath.Join(dir, filename(title)+suffix+".md")
}

func idFor(prefix string, id int64) string { return prefix + strconv.FormatInt(id, 10) }

func nameID(prefix, name string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.Join(strings.Fields(name), " "))))
	return fmt.Sprintf("%s%x", prefix, sum[:12])
}

var categories = map[string]string{
	"task": "Tasks", "risk": "Risks", "issue": "Risks", "assumption": "Risks", "dependency": "Risks",
	"decision": "Decisions", "milestone": "Milestones", "meeting": "Meetings", "change": "Changes", "stakeholder": "People",
	"payment": "Payments", "obligation": "Obligations", "term": "Terms", "deliverable": "Deliverables",
}

type headingsStore interface {
	DocumentHeadings(context.Context, int64) (map[int64][]string, error)
}

type vaultRecordsStore interface {
	VaultRecords(context.Context, int64) ([]core.Record, error)
}

func (v *Vault) build(ctx context.Context, p core.Project) ([]*note, error) {
	docs, err := v.store.Documents(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	var records []core.Record
	if store, ok := v.store.(vaultRecordsStore); ok {
		records, err = store.VaultRecords(ctx, p.ID)
	} else {
		records, err = v.store.Records(ctx, core.RecordFilter{ProjectID: p.ID, Limit: 500})
	}
	if err != nil {
		return nil, err
	}
	var headings map[int64][]string
	if store, ok := v.store.(headingsStore); ok {
		headings, err = store.DocumentHeadings(ctx, p.ID)
		if err != nil {
			return nil, err
		}
	}
	notes := map[string]*note{}
	add := func(id, path, title, body string) *note {
		n := &note{id: id, path: path, title: title, body: body, links: make(map[string]bool)}
		notes[id] = n
		return n
	}
	home := add("home", "Home.md", p.Name, line(p.Description))
	connect := func(a, b *note) {
		if a != nil && b != nil && a != b {
			a.links[b.id], b.links[a.id] = true, true
		}
	}
	person := func(name string) *note {
		name = strings.TrimSpace(name)
		if name == "" {
			return nil
		}
		id := nameID("p", name)
		n := notes[id]
		if n == nil {
			n = add(id, notePath("People", name, ""), name, "")
		}
		return n
	}
	// A company or a contract role is not a person.
	roles := map[string]bool{}
	for _, word := range []string{"client", "contractor", "subcontractor", "supplier", "consultant", "employer", "owner", "both", "either", "both parties", "العميل", "المقاول", "المالك", "الاستشاري", "المورد", "الطرفان", "الطرفين", p.OurParty} {
		roles[textnorm.Normalize(word)] = true
	}
	for _, r := range records {
		directory := categories[r.Kind]
		if directory == "" {
			continue
		}
		id := idFor("r", r.ID)
		fields := fmt.Sprintf("- Kind: %s\n- Status: %s", line(r.Kind), line(r.Status))
		due := r.Due
		if due == "" {
			due = r.Baseline
		}
		for _, field := range [][2]string{{"Owner", r.Owner}, {"Due", due}, {"Priority", r.Priority}, {"Done", r.DoneOn}, {"Clause", r.Clause}, {"Amount", strings.TrimSpace(r.Amount + " " + r.Currency)}, {"Value", strings.TrimSpace(r.Value + " " + r.Unit)}} {
			if field[1] != "" {
				fields += fmt.Sprintf("\n- %s: %s", field[0], line(field[1]))
			}
		}
		if r.Probability != 0 || r.Impact != 0 {
			fields += fmt.Sprintf("\n- Probability: %d\n- Impact: %d", r.Probability, r.Impact)
		}
		if r.Body != "" {
			body := strings.NewReplacer("[[", "\\[\\[", "]]", "\\]\\]", "<", "&lt;", ">", "&gt;").Replace(r.Body)
			fields += "\n\n" + body
		}
		n := add(id, notePath(directory, r.Title, " ("+id+")"), r.Title, fields)
		n.status, n.due = r.Status, due
		if !roles[textnorm.Normalize(r.Owner)] {
			connect(n, person(r.Owner))
		}
		if r.Kind == "stakeholder" && !roles[textnorm.Normalize(r.Title)] {
			connect(n, person(r.Title))
		}
	}
	type topic struct {
		name string
		docs map[string]bool
	}
	topics := map[string]*topic{}
	for _, doc := range docs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if doc.Status == "excluded" || doc.Status == "missing" {
			continue
		}
		id := idFor("d", doc.ID)
		var meta map[string]string
		_ = json.Unmarshal(doc.Meta, &meta)
		var b strings.Builder
		fmt.Fprintf(&b, "- File: %s\n- Source: %s\n- Status: %s\n- Size: %d bytes", line(doc.RelPath), line(doc.Source), line(doc.Status), doc.Size)
		weight := "Supporting"
		if doc.Main {
			weight = "Main"
		}
		fmt.Fprintf(&b, "\n- Weight: %s", weight)
		if doc.Pages > 0 {
			fmt.Fprintf(&b, "\n- Pages: %d", doc.Pages)
		}
		if doc.OCRPages > 0 {
			fmt.Fprintf(&b, "\n- OCR pages: %d", doc.OCRPages)
		}
		for _, pair := range [][2]string{{"From", "from"}, {"To", "to"}, {"Date", "date"}, {"Subject", "subject"}} {
			if value := meta[pair[1]]; value != "" {
				fmt.Fprintf(&b, "\n- %s: %s", pair[0], line(value))
			}
		}
		if hs := headings[doc.ID]; len(hs) > 0 {
			b.WriteString("\n\n## Headings")
			for _, heading := range hs {
				if b.Len() < 512<<10 {
					fmt.Fprintf(&b, "\n- %s", line(heading))
				}
				key := textnorm.Normalize(heading)
				if key == "" {
					continue
				}
				t := topics[key]
				if t == nil {
					t = &topic{name: heading, docs: map[string]bool{}}
					topics[key] = t
				}
				t.docs[id] = true
			}
		}
		n := add(id, notePath("Documents", doc.Title, " ("+id+")"), doc.Title, b.String())
		n.main = doc.Main
	}
	names := make([]string, 0, len(topics))
	for key, t := range topics {
		if len(t.docs) >= 2 {
			names = append(names, key)
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		if n := len(topics[b].docs) - len(topics[a].docs); n != 0 {
			return n
		}
		return strings.Compare(a, b)
	})
	for _, key := range names[:min(30, len(names))] {
		t := topics[key]
		n := add(nameID("t", key), notePath("Topics", t.name, ""), t.name, "")
		for doc := range t.docs {
			connect(n, notes[doc])
		}
	}
	chunkDocs := make(map[int64]*note)
	for _, r := range records {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		from := notes[idFor("r", r.ID)]
		for _, source := range r.Sources {
			if strings.HasPrefix(source.Ref, "r:") {
				n, err := strconv.ParseInt(source.Ref[2:], 10, 64)
				if err == nil {
					connect(from, notes[idFor("r", n)])
				}
				continue
			}
			if !strings.HasPrefix(source.Ref, "c:") {
				continue
			}
			n, err := strconv.ParseInt(source.Ref[2:], 10, 64)
			if err != nil {
				continue
			}
			target, cached := chunkDocs[n]
			if !cached {
				chunks, err := v.store.Chunks(ctx, p.ID, n, 0)
				if err != nil && !errors.Is(err, core.ErrNotFound) {
					return nil, err
				}
				if len(chunks) > 0 {
					target = notes[idFor("d", chunks[0].DocumentID)]
				}
				chunkDocs[n] = target
			}
			connect(from, target)
		}
	}
	out := make([]*note, 0, len(notes))
	for _, n := range notes {
		if n != home {
			home.links[n.id] = true
		}
		out = append(out, n)
	}
	return out, nil
}
