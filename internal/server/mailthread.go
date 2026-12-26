package server

// Reading an e-mail thread for a project. What the agent finds stays here, as
// suggestions, until the user adds an item to the project.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	netmail "net/mail"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"net/http"

	"projectmanager/internal/agent"
	"projectmanager/internal/core"
	"projectmanager/internal/extract"
	"projectmanager/internal/insight"
	"projectmanager/internal/mail"
)

const (
	maxRuns     = 4
	maxThread   = 8 << 20
	maxBrief    = 8000
	mailFolder  = "Mail"
	indexedWait = 60 * time.Second
)

type mailState struct {
	ID         string            `json:"id"`
	ProviderID string            `json:"provider_id"`
	Subject    string            `json:"subject"`
	Messages   []mail.Stored     `json:"messages"`
	Overview   []mail.Note       `json:"overview"`
	Items      []mail.Item       `json:"items"`
	Files      []mail.Attachment `json:"files"` // attachments the agent found useful
	Saved      []string          `json:"saved"` // attachments saved into the project
	Suspicious []mail.Line       `json:"suspicious"`
	NextItem   int               `json:"next_item"`
	Removed    int               `json:"removed"`
	CostUSD    float64           `json:"cost_usd"`
	Updated    string            `json:"updated"`
}

type mailRequest struct {
	ProjectID int64       `json:"project_id"`
	Thread    mail.Thread `json:"thread"`
	ThreadID  string      `json:"thread_id"`
	Lang      string      `json:"lang"`
	Question  string      `json:"question"`
	ItemID    string      `json:"item_id"`
	Action    string      `json:"action"`
	Title     string      `json:"title"`
	Due       string      `json:"due"`
}

func mailKey(project int64, id string) string { return fmt.Sprintf("project:%d:mail:%s", project, id) }

// mailRead decodes a request and loads its project.
func (s *Server) mailRead(r *http.Request) (mailRequest, core.Project, error) {
	var in mailRequest
	if err := decode(r, &in); err != nil {
		return in, core.Project{}, err
	}
	p, err := s.Store.Project(r.Context(), in.ProjectID)
	return in, p, err
}

func (s *Server) loadThread(ctx context.Context, project int64, id string) (mailState, error) {
	var t mailState
	value, err := s.Store.Setting(ctx, mailKey(project, id))
	if err != nil {
		return t, err
	}
	if id == "" || value == "" || json.Unmarshal([]byte(value), &t) != nil {
		return t, core.ErrNotFound
	}
	return t, nil
}

// findThread returns the stored thread that shares the service's id or a
// message with the one on the page.
func (s *Server) findThread(ctx context.Context, project int64, page mail.Thread) (mailState, bool, error) {
	all, err := s.Store.SettingsWithPrefix(ctx, mailKey(project, ""))
	if err != nil {
		return mailState{}, false, err
	}
	keys := map[string]bool{}
	for _, m := range page.Messages {
		keys[mail.Key(m)] = true
	}
	names := make([]string, 0, len(all))
	for k := range all {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		var t mailState
		if json.Unmarshal([]byte(all[k]), &t) != nil {
			continue
		}
		if page.ID != "" && t.ProviderID == page.ID || slices.ContainsFunc(t.Messages, func(m mail.Stored) bool { return keys[m.Key] }) {
			return t, true, nil
		}
	}
	return mailState{}, false, nil
}

func (s *Server) saveThread(ctx context.Context, project int64, t *mailState) error {
	if _, err := s.Store.Project(ctx, project); err != nil {
		return err
	}
	t.Updated = time.Now().UTC().Format(time.RFC3339)
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return s.Store.SetSetting(ctx, mailKey(project, t.ID), string(b))
}

// changeThread applies one change to the newest stored version.
func (s *Server) changeThread(ctx context.Context, project int64, id string, change func(*mailState) error) (mailState, error) {
	s.mailMu.Lock()
	defer s.mailMu.Unlock()
	t, err := s.loadThread(ctx, project, id)
	if err != nil {
		return t, err
	}
	if err := change(&t); err != nil {
		return t, err
	}
	return t, s.saveThread(ctx, project, &t)
}

func (s *Server) threadView(t mailState, fresh bool) map[string]any {
	unread := 0
	for _, m := range t.Messages {
		if !m.Read {
			unread++
		}
	}
	type file struct {
		Name  string `json:"name"`
		Why   string `json:"why"`
		Saved bool   `json:"saved"`
	}
	files := []file{}
	for _, m := range t.Messages {
		for _, name := range m.Attachments {
			if slices.ContainsFunc(files, func(f file) bool { return f.Name == name }) {
				continue
			}
			f := file{Name: name, Saved: slices.Contains(t.Saved, name)}
			if i := slices.IndexFunc(t.Files, func(a mail.Attachment) bool { return a.Name == name }); i >= 0 {
				f.Why = t.Files[i].Why
			}
			files = append(files, f)
		}
	}
	id := t.ID
	if fresh {
		id = ""
	}
	return map[string]any{"thread_id": id, "subject": t.Subject, "messages": len(t.Messages), "unread": unread,
		"overview": list(t.Overview), "items": list(t.Items), "attachments": files, "suspicious": list(t.Suspicious),
		"removed": t.Removed, "cost_usd": t.CostUSD}
}

// extThread says what pm already knows about the thread on the page. It does
// not use the agent and saves nothing.
func (s *Server) extThread(w http.ResponseWriter, r *http.Request) error {
	in, p, err := s.mailRead(r)
	if err != nil {
		return err
	}
	t, found, err := s.findThread(r.Context(), p.ID, in.Thread)
	if err != nil {
		return err
	}
	t.Messages, _ = mail.Clean(in.Thread, t.Messages)
	writeJSON(w, 200, s.threadView(t, !found))
	return nil
}

func newThreadID() (string, error) {
	b := make([]byte, 8)
	_, err := rand.Read(b)
	return hex.EncodeToString(b), err
}

// brief is what pm already knows about the project, with a ref on each line
// that the agent may point at.
func (s *Server) brief(ctx context.Context, p core.Project, words string) (string, map[string]string, error) {
	records, err := s.Store.AllRecords(ctx, p.ID)
	if err != nil {
		return "", nil, err
	}
	docs, err := s.Store.Documents(ctx, p.ID)
	if err != nil {
		return "", nil, err
	}
	basis := map[string]string{}
	var b strings.Builder
	add := func(ref, text string) {
		text = strings.Join(strings.Fields(text), " ")
		if b.Len()+len(text) > maxBrief {
			return
		}
		if ref != "" {
			basis[ref] = text
		}
		b.WriteString(text + "\n")
	}
	add("", "Project: "+p.Name+". Today: "+s.Today())
	_, lines := insight.ProjectMap(p, records, docs, s.Today())
	for _, l := range lines {
		if l.Ref != "" && !strings.HasPrefix(l.Text, "[") {
			add("", "["+l.Ref+"] "+l.Text)
			basis[l.Ref] = l.Text
			continue
		}
		add(l.Ref, l.Text)
	}
	kinds := []string{"term", "obligation", "milestone", "payment", "change", "decision", "issue", "deliverable", "stakeholder", "task"}
	for _, kind := range kinds {
		n := 0
		for _, rec := range records {
			ref := fmt.Sprintf("r:%d", rec.ID)
			if rec.Kind != kind || basis[ref] != "" || core.IsClosed(rec.Kind, rec.Status) && kind != "change" && kind != "decision" {
				continue
			}
			if n++; n > 15 {
				break
			}
			add(ref, strings.TrimSpace(fmt.Sprintf("[%s] %s: %s %s %s %s %s %s", ref, rec.Kind, rec.Title, rec.Value, rec.Amount, rec.Currency, rec.Due, rec.Status)))
		}
	}
	// A few passages of the contract that share words with the messages.
	found := 0
	seen := map[string]bool{}
	for _, word := range strings.FieldsFunc(words, func(r rune) bool { return !unicode.IsLetter(r) }) {
		if len([]rune(word)) < 5 || seen[strings.ToLower(word)] || found >= 6 || len(seen) > 60 {
			continue
		}
		seen[strings.ToLower(word)] = true
		hits, err := s.Store.Search(ctx, p.ID, word, 3)
		if err != nil {
			return "", nil, err
		}
		for _, h := range hits {
			ref := fmt.Sprintf("c:%d", h.ID)
			if h.Type != "contract" && h.Type != "amendment" || basis[ref] != "" || found >= 6 {
				continue
			}
			found++
			add(ref, fmt.Sprintf("[%s] %s %s: %s", ref, h.DocTitle, h.Locator, h.Excerpt))
		}
	}
	return b.String(), basis, nil
}

func earlier(items []mail.Item) string {
	var b strings.Builder
	for i := max(0, len(items)-60); i < len(items); i++ {
		it := items[i]
		when := ""
		if len(it.Lines) > 0 {
			when = " (" + it.Lines[0].Day
			for _, n := range it.Later {
				day := ""
				if len(n.Lines) > 0 {
					day = n.Lines[0].Day
				}
				when += "; later " + n.State + " " + day
			}
			when += ")"
		}
		fmt.Fprintf(&b, "%s %s%s: %s\n", it.ID, it.Kind, when, it.Text)
	}
	return b.String()
}

func language(lang string) string {
	if lang == "ar" {
		return "Arabic"
	}
	return "English"
}

// agentError turns a failed run into a message the panel can show.
func agentError(err error) error {
	if errors.Is(err, agent.ErrBusy) {
		return conflict("the agent is busy with this project; try again when it finishes")
	}
	_, msg, ok := strings.Cut(err.Error(), "|")
	if !ok {
		msg = err.Error()
	}
	return &apiError{502, "agent", msg}
}

// attachmentMessages gives the text of saved attachments to the next reading.
func (s *Server) attachmentMessages(ctx context.Context, project int64, saved []string) ([]mail.Message, error) {
	docs, err := s.Store.Documents(ctx, project)
	if err != nil {
		return nil, err
	}
	var out []mail.Message
	for _, name := range saved {
		for _, d := range docs {
			if d.RelPath != path.Join(mailFolder, name) || d.Status != "ready" && d.Status != "needs_ocr" {
				continue
			}
			chunks, err := s.Store.DocumentChunks(ctx, project, d.ID)
			if err != nil {
				return nil, err
			}
			var b strings.Builder
			for _, c := range chunks {
				if b.Len()+len(c.Body) > mail.MaxRun {
					break
				}
				b.WriteString(c.Body + "\n")
			}
			out = append(out, mail.Message{ID: "attachment:" + name, From: "attachment " + name, Text: b.String()})
		}
	}
	return out, nil
}

// extSummarise reads the messages of the thread that the agent has not read.
func (s *Server) extSummarise(w http.ResponseWriter, r *http.Request) error {
	in, p, err := s.mailRead(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	// What is saved must be saved even if the panel closes.
	keep := detached(ctx)
	s.mailMu.Lock()
	t, found, err := s.findThread(ctx, p.ID, in.Thread)
	if err == nil && !found {
		t = mailState{ProviderID: in.Thread.ID, NextItem: 1}
		t.ID, err = newThreadID()
	}
	if err == nil {
		var extra []mail.Message
		extra, err = s.attachmentMessages(ctx, p.ID, t.Saved)
		page := in.Thread
		page.Messages = append(slices.Clone(page.Messages), extra...)
		var removed int
		t.Messages, removed = mail.Clean(page, t.Messages)
		t.Removed += removed
		if t.Subject == "" {
			t.Subject = strings.TrimSpace(in.Thread.Subject)
		}
	}
	if err == nil && len(t.Messages) == 0 {
		err = invalid("there is no message text to read")
	}
	if err == nil {
		err = s.saveThread(keep, p.ID, &t)
	}
	s.mailMu.Unlock()
	if err != nil {
		return err
	}

	system := strings.ReplaceAll(mail.Prompt, "{language}", language(in.Lang))
	for run := 0; run < maxRuns; run++ {
		text, batch := mail.Batch(t.Messages)
		if len(batch) == 0 {
			break
		}
		brief, basis, err := s.brief(ctx, p, t.Subject+" "+text)
		if err != nil {
			return err
		}
		input := "PROJECT\n" + brief + "\nEARLIER\n" + earlier(t.Items) + "\nSUBJECT: " + t.Subject + "\nMESSAGES" + text
		var result mail.Result
		var raw string
		var cost float64
		for try := 0; ; try++ {
			out, err := s.Agent.Plain(ctx, p.ID, system, input)
			cost += out.CostUSD
			if err != nil {
				return agentError(err)
			}
			raw = out.Text
			if result, err = mail.Check(raw, t.Messages, basis, t.NextItem); err == nil {
				break
			} else if try > 0 {
				return &apiError{502, "agent", err.Error()}
			}
		}
		t, err = s.changeThread(keep, p.ID, t.ID, func(now *mailState) error {
			mail.Updates(raw, now.Messages, now.Items)
			now.Overview = append(now.Overview, result.Overview...)
			now.Overview = now.Overview[max(0, len(now.Overview)-8):]
			now.Items = append(now.Items, result.Items...)
			now.NextItem += len(result.Items)
			now.Files = append(now.Files, result.Attachments...)
			now.Suspicious = append(now.Suspicious, result.Suspicious...)
			now.CostUSD += cost
			for _, i := range batch {
				now.Messages[i].Read = true
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	writeJSON(w, 200, s.threadView(t, false))
	return nil
}

func (s *Server) extAsk(w http.ResponseWriter, r *http.Request) error {
	in, p, err := s.mailRead(r)
	if err != nil {
		return err
	}
	question := strings.TrimSpace(in.Question)
	if question == "" || len([]rune(question)) > 2000 {
		return invalid("write a question of at most 2000 characters")
	}
	t, err := s.loadThread(r.Context(), p.ID, in.ThreadID)
	if err != nil {
		return err
	}
	// The newest messages that fit.
	var parts []string
	size := 0
	for i := len(t.Messages) - 1; i >= 0; i-- {
		text := mail.Format(t.Messages, i)
		if size += len([]rune(text)); size > mail.MaxRun && len(parts) > 0 {
			break
		}
		parts = append(parts, text)
	}
	slices.Reverse(parts)
	brief, _, err := s.brief(r.Context(), p, question)
	if err != nil {
		return err
	}
	out, err := s.Agent.Plain(r.Context(), p.ID, mail.AskPrompt,
		"PROJECT\n"+brief+"\nEARLIER\n"+earlier(t.Items)+"\nMESSAGES"+strings.Join(parts, "")+"\nQUESTION: "+question)
	if err != nil {
		return agentError(err)
	}
	answer, lines := mail.Answer(out.Text, t.Messages, brief)
	if _, err := s.changeThread(detached(r.Context()), p.ID, t.ID, func(now *mailState) error {
		now.CostUSD += out.CostUSD
		return nil
	}); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"answer": answer, "lines": list(lines)})
	return nil
}

func (s *Server) extForget(w http.ResponseWriter, r *http.Request) error {
	in, p, err := s.mailRead(r)
	if err != nil {
		return err
	}
	if _, err := s.loadThread(r.Context(), p.ID, in.ThreadID); err != nil {
		return err
	}
	s.mailMu.Lock()
	defer s.mailMu.Unlock()
	if err := s.Store.DeleteSetting(r.Context(), mailKey(p.ID, in.ThreadID)); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// mailDir returns the folder for saved mail and its document source. A folder
// of the user's own is only read, so mail then goes to the project's notes.
func (s *Server) mailDir(p core.Project) (dir, source string, err error) {
	root, err := canonical(p.RootDir)
	if err != nil {
		return "", "", err
	}
	docs, err := canonical(p.DocsDir)
	if err != nil {
		return "", "", err
	}
	base, source := filepath.Join(root, "docs"), "docs"
	if fold(docs) != fold(base) {
		base, source = filepath.Join(root, "vault", "Notes"), "notes"
	}
	dir = filepath.Join(base, mailFolder)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	// A link must not lead the file outside the project.
	real, err := canonical(dir)
	if err != nil || fold(real) != fold(dir) {
		return "", "", conflict("the folder for saved mail is a link")
	}
	return dir, source, nil
}

// emlFile writes one message as an e-mail file, so that it is indexed and
// typed like any other correspondence.
func emlFile(subject string, m mail.Stored) []byte {
	var b strings.Builder
	header := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, mime.QEncoding.Encode("utf-8", v)) }
	header("From", m.From)
	header("Subject", subject)
	if d, err := netmail.ParseDate(m.Date); err == nil {
		fmt.Fprintf(&b, "Date: %s\r\n", d.Format(time.RFC1123Z))
	} else if d, err := time.Parse(time.RFC3339, m.Date); err == nil {
		fmt.Fprintf(&b, "Date: %s\r\n", d.Format(time.RFC1123Z))
	}
	header("X-PM-Source", "browser extension")
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n")
	if _, err := netmail.ParseDate(m.Date); err != nil && m.Date != "" {
		b.WriteString("Date shown: " + m.Date + "\r\n")
	}
	for _, s := range m.Sentences {
		if s.Quoted {
			b.WriteString("> ")
		}
		b.WriteString(s.Text + "\r\n")
	}
	return []byte(b.String())
}

// mailSource saves the message of a line and waits until it can be cited.
func (s *Server) mailSource(ctx context.Context, p core.Project, t mailState, line mail.Line) (core.Source, error) {
	var none core.Source
	var index, sentence int
	if _, err := fmt.Sscanf(line.Ref, "m%d.%d", &index, &sentence); err != nil || index < 1 || index > len(t.Messages) {
		return none, core.ErrNotFound
	}
	m := t.Messages[index-1]
	// An attachment is already a document of the project.
	name, isFile := strings.CutPrefix(m.From, "attachment ")
	rel := path.Join(mailFolder, name)
	source := ""
	if !isFile || !slices.Contains(t.Saved, name) {
		dir, src, err := s.mailDir(p)
		if err != nil {
			return none, err
		}
		file := "mail-" + m.Key + ".eml"
		rel, source = path.Join(mailFolder, file), src
		target := filepath.Join(dir, file)
		if _, err := os.Lstat(target); errors.Is(err, os.ErrNotExist) {
			if err := os.WriteFile(target, emlFile(t.Subject, m), 0o600); err != nil {
				return none, err
			}
		} else if err != nil {
			return none, err
		}
		s.Ingestor.Request(p.ID, false)
	}
	deadline := time.Now().Add(indexedWait)
	for {
		docs, err := s.Store.Documents(ctx, p.ID)
		if err != nil {
			return none, err
		}
		for _, d := range docs {
			if d.RelPath != rel || source != "" && d.Source != source || d.Status != "ready" {
				continue
			}
			chunks, err := s.Store.DocumentChunks(ctx, p.ID, d.ID)
			if err != nil {
				return none, err
			}
			if len(chunks) == 0 {
				continue
			}
			best := chunks[0]
			for _, c := range chunks {
				if strings.Contains(c.Body, line.Text) {
					best = c
					break
				}
			}
			return core.Source{Ref: fmt.Sprintf("c:%d", best.ID), DocTitle: best.DocTitle, Locator: best.Locator}, nil
		}
		if time.Now().After(deadline) {
			return none, conflict("pm is still reading the saved message; try again in a moment")
		}
		select {
		case <-ctx.Done():
			return none, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

var recordOfItem = map[string]string{"decision": "decision", "action": "task", "date": "task", "money": "issue", "question": "issue", "risk": "risk"}

// extItem adds one item to the project, or puts it aside.
func (s *Server) extItem(w http.ResponseWriter, r *http.Request) error {
	in, p, err := s.mailRead(r)
	if err != nil {
		return err
	}
	if in.Action != "add" && in.Action != "reject" && in.Action != "update" {
		return invalid("action must be add, reject or update")
	}
	ctx := detached(r.Context())
	s.itemMu.Lock() // two clicks must not add twice
	defer s.itemMu.Unlock()
	t, err := s.loadThread(ctx, p.ID, in.ThreadID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(t.Items, func(x mail.Item) bool { return x.ID == in.ItemID })
	if i < 0 {
		return core.ErrNotFound
	}
	item := t.Items[i]
	if in.Action == "update" {
		if err := s.proposeLater(ctx, r.Context(), p, t, &item); err != nil {
			return err
		}
		if _, err := s.changeThread(ctx, p.ID, t.ID, func(now *mailState) error {
			j := slices.IndexFunc(now.Items, func(x mail.Item) bool { return x.ID == item.ID })
			if j < 0 {
				return core.ErrNotFound
			}
			now.Items[j].Told = item.Told
			return nil
		}); err != nil {
			return err
		}
		writeJSON(w, 200, item)
		return nil
	}
	if item.Decision == "added" || item.Decision == "proposed" {
		return conflict("this item is already in the project")
	}
	item.Decision = "rejected"
	if in.Action == "add" {
		source, err := s.mailSource(r.Context(), p, t, item.Lines[0])
		if err != nil {
			return err
		}
		kind, title, due, owner := recordOfItem[item.Kind], item.Text, "", ""
		if d := item.Record; d != nil {
			kind, title, due, owner = d.Kind, d.Title, d.Due, d.Owner
		}
		// What the user typed is the user's own word.
		if v := strings.TrimSpace(in.Title); v != "" {
			title = v
		}
		if v := strings.TrimSpace(in.Due); v != "" {
			due = v
		}
		if r := []rune(title); len(r) > 200 {
			title = string(r[:200])
		}
		var body strings.Builder
		body.WriteString(item.Text + "\n\nFrom e-mail:\n")
		for _, l := range item.Lines {
			fmt.Fprintf(&body, "%s, %s: %s\n", l.From, l.Date, l.Text)
		}
		text := body.String()
		fields := core.RecordPatch{Kind: &kind, Title: &title, Body: &text}
		if due != "" {
			fields.Due = &due
		}
		if owner != "" {
			fields.Owner = &owner
		}
		prop, err := s.Store.CreateProposal(ctx, core.Proposal{ProjectID: p.ID, Action: "create", Fields: fields,
			Sources: []core.Source{source}, Reason: "From the e-mail thread: " + t.Subject})
		if err != nil {
			return err
		}
		item.ProposalID, item.Decision = prop.ID, "proposed"
		// An item with a warning waits for a second look in pm.
		if len(item.Warnings) == 0 {
			_, record, err := s.Store.DecideProposal(ctx, p.ID, prop.ID, true)
			if err != nil {
				return err
			}
			item.RecordID, item.Decision = record.ID, "added"
		}
		s.Vault.Request(p.ID)
	}
	if _, err := s.changeThread(ctx, p.ID, t.ID, func(now *mailState) error {
		j := slices.IndexFunc(now.Items, func(x mail.Item) bool { return x.ID == item.ID })
		if j < 0 {
			return core.ErrNotFound
		}
		now.Items[j].Decision, now.Items[j].RecordID, now.Items[j].ProposalID = item.Decision, item.RecordID, item.ProposalID
		return nil
	}); err != nil {
		return err
	}
	writeJSON(w, 200, item)
	return nil
}

// proposeLater proposes to add to a record what newer messages say about it.
// It always waits for the user's approval in pm.
func (s *Server) proposeLater(ctx, request context.Context, p core.Project, t mailState, item *mail.Item) error {
	if item.RecordID == 0 || len(item.Later) <= item.Told {
		return conflict("there is nothing new to tell the project about this item")
	}
	record, err := s.Store.Record(ctx, p.ID, item.RecordID)
	if err != nil {
		return err
	}
	body := record.Body
	var sources []core.Source
	for _, note := range item.Later[item.Told:] {
		if len(note.Lines) == 0 {
			continue
		}
		l := note.Lines[0]
		source, err := s.mailSource(request, p, t, l)
		if err != nil {
			return err
		}
		sources = append(sources, source)
		when := l.Day
		if when == "" {
			when = l.Date
		}
		body += fmt.Sprintf("\n\n%s, %s later (%s): %s\n\"%s\"", when, note.State, l.From, note.Text, l.Text)
	}
	if len(sources) == 0 {
		return conflict("there is nothing new to tell the project about this item")
	}
	if _, err := s.Store.CreateProposal(ctx, core.Proposal{ProjectID: p.ID, Action: "update", RecordID: record.ID,
		Fields: core.RecordPatch{Body: &body}, Sources: sources, Reason: "Changed later in the e-mail thread: " + t.Subject}); err != nil {
		return err
	}
	item.Told = len(item.Later)
	s.Vault.Request(p.ID)
	return nil
}

// extAttachment saves one attachment that the user picked into the project.
func (s *Server) extAttachment(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadFile+1<<20)
	part, fields, err := filePart(r)
	if err != nil {
		return err
	}
	var project int64
	fmt.Sscan(fields["project_id"], &project)
	p, err := s.Store.Project(r.Context(), project)
	if err != nil {
		return err
	}
	if _, err := s.loadThread(r.Context(), p.ID, fields["thread_id"]); err != nil {
		return err
	}
	name := rawFileName(part)
	if reason := checkFileName(name); reason != "" {
		return invalid("%s", reason)
	}
	dir, _, err := s.mailDir(p)
	if err != nil {
		return err
	}
	final, err := save(dir, name, part)
	if err != nil {
		return err
	}
	s.Ingestor.Request(p.ID, false)
	// The name in the thread stays, so that the panel can mark it.
	listed := fields["name"]
	if _, err := s.changeThread(detached(r.Context()), p.ID, fields["thread_id"], func(t *mailState) error {
		t.Saved = append(t.Saved, final)
		if listed != "" && listed != final {
			t.Saved = append(t.Saved, listed)
		}
		return nil
	}); err != nil {
		return err
	}
	writeJSON(w, 201, map[string]any{"saved": final})
	return nil
}

// filePart reads the text fields that come before the file of a form.
func filePart(r *http.Request) (*multipart.Part, map[string]string, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, nil, invalid("send the file as multipart/form-data")
	}
	fields := map[string]string{}
	for {
		part, err := mr.NextPart()
		if err != nil {
			return nil, nil, invalid("no file was sent")
		}
		if part.FormName() == "file" {
			return part, fields, nil
		}
		b, err := io.ReadAll(io.LimitReader(part, 500))
		if err != nil {
			return nil, nil, err
		}
		fields[part.FormName()] = string(b)
	}
}

// extEML reads a dropped e-mail file into a thread of one message.
func (s *Server) extEML(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxThread)
	part, _, err := filePart(r)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(s.Home, "eml-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "message.eml")
	raw, err := io.ReadAll(part)
	if err != nil {
		return err
	}
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		return err
	}
	message, err := netmail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		return invalid("this is not an e-mail file (.eml)")
	}
	result, err := extract.File(r.Context(), file, nil)
	if err != nil {
		return invalid("the e-mail file could not be read")
	}
	words := new(mime.WordDecoder)
	decoded := func(k string) string {
		v := message.Header.Get(k)
		if d, err := words.DecodeHeader(v); err == nil {
			return d
		}
		return v
	}
	var text strings.Builder
	attachments := []string{}
	for _, p := range result.Parts {
		if name, ok := strings.CutPrefix(p.Locator, "attachment "); ok {
			name, _, _ = strings.Cut(name, ",")
			if !slices.Contains(attachments, name) {
				attachments = append(attachments, name)
			}
		}
		text.WriteString(p.Text + "\n")
	}
	writeJSON(w, 200, mail.Thread{Subject: decoded("Subject"), Messages: []mail.Message{{
		ID: message.Header.Get("Message-ID"), From: decoded("From"), Date: decoded("Date"), Text: text.String(), Attachments: attachments}}})
	return nil
}
