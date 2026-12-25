package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"projectmanager/internal/core"
	"projectmanager/internal/textnorm"
)

// MaxResult is the most characters one tool call returns.
const MaxResult = 6000

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type props = map[string]any

func str(desc string) props { return props{"type": "string", "description": desc} }
func num(desc string) props { return props{"type": "integer", "description": desc} }

func array(items props) props { return props{"type": "array", "items": items} }
func boolean() props          { return props{"type": "boolean"} }
func recordFields() props {
	p := props{"kind": props{"type": "string", "enum": kinds()}, "loses_right": boolean()}
	for _, f := range strings.Fields("title body status owner due priority baseline baseline_source done_on clause side amount currency direction trigger invoiced_on signed_on response reviewed_on value unit term_key") {
		p[f] = str("")
	}
	for _, f := range strings.Fields("probability impact days_effect notice_days") {
		p[f] = num("")
	}
	p["date_rule"] = object(props{"after": str("r:N, ISO date or event:name"), "n": num("Offset"), "unit": str("calendar, business, week or month"), "dir": str("after or before")})
	p["repeat"] = object(props{"mode": str("none, weekly, monthly_day or monthly_last_weekday"), "day": num("1 to 31"), "weekday": num("0 Sunday to 6 Saturday")})
	return p
}

func object(p props, required ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": p, "additionalProperties": false}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func kinds() []string {
	out := make([]string, 0, len(core.Statuses))
	for k := range core.Statuses {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// tools returns the same list, in the same order, on every start: a changing
// list would break prompt caching.
func (s *server) tools() []tool {
	if s.SetupID != 0 {
		item := object(props{"key": str("Stable lowercase key; use the same key for an amendment or a competing value"),
			"group":  str("parties, terms, dates, deliverables, payments, duties, assumptions"),
			"fields": object(recordFields()), "ref": str("Clause ref from the current batch"), "quote": str("A verbatim quote, at most 200 characters"),
			"rule": recordFields()["date_rule"], "party": str("Exact party name"), "percent": str("Percent as decimal text"),
			"damages":  boolean(),
			"evidence": array(object(props{"ref": str("Sent clause ref"), "quote": str("Verbatim quote")}, "ref", "quote"))},
			"key", "group", "fields", "ref", "quote")
		return []tool{{"submit_setup", "Save 1 to 40 extracted items for review. No records are created.", object(props{"items": array(item)}, "items")}}
	}

	all := []tool{
		{"portfolio_overview", "Health and counts of every active project, with its slug and a citable p: ref.", object(props{})},
		{"kb_search", "Search the project documents. Returns short excerpts with refs to cite. Arabic and English.",
			object(props{"query": str("Words to search for"), "limit": num("Default 6, maximum 10"), "types": array(str("Document type")), "current_only": boolean()}, "query")},
		{"kb_read", "Read the full text of an excerpt, with neighbouring parts.",
			object(props{"ref": str("A ref such as c:12"), "around": num("Parts before and after, 0 to 2, default 1")}, "ref")},
		{"list_documents", "List document titles, types, states and extraction warnings. Has no refs, so it cannot be cited.",
			object(props{"filter": str("Part of a title")})},
		{"list_records", "List tasks, risks, issues, decisions, milestones and other records.",
			object(props{
				"kind":   props{"type": "string", "enum": kinds()},
				"status": str("A status, or open for everything not closed"),
				"owner":  str("Exact owner name"), "due_before": str("YYYY-MM-DD, inclusive"),
				"text": str("Words in title or body"),
			})},
		{"get_record", "Read one record in full.", object(props{"ref": str("A ref such as r:34")}, "ref")},
		{"propose_change", "Propose a new record or a change. Nothing changes until the user approves.",
			object(props{
				"action":      props{"type": "string", "enum": []string{"create", "update"}},
				"ref":         str("Record to update, such as r:34"),
				"fields":      object(recordFields()),
				"source_refs": props{"type": "array", "items": str(""), "description": "Refs that support the change"},
				"reason":      str("Why, in one sentence"),
			}, "action", "fields")},
		{"kb_list", "List one citable matching line per document. Filter by type or filename; use next_after to continue until zero.", object(props{
			"type": str("Document type"), "types": array(str("Document type")), "filter": str("Part of filename"), "pattern": str("Literal normalized phrase on one line"), "after": num("Previous next_after"), "limit": num("Default and maximum 100")})},
		{"calc", "Calculate from cited values. Put EVERY calculation the answer needs in one call as steps (up to 12). Each step returns its own k ref to cite; a step uses an earlier result as {\"step\":1}. An input is {value,ref}, or {value,\"question\":true} for a number the user gave. Today is k:today. add or subtract on a date takes [date, number] and a unit. percent takes [amount, percentage]. sum/count take refs (up to 200); sum needs a label.", object(calcProps())},

		{"apply_proposal", "Apply a pending proposal. Only after the user clearly says to.",
			object(props{"proposal_id": num("From propose_change")}, "proposal_id")},
	}
	names := ToolNames(s.Portfolio)
	if s.RC && !s.Portfolio {
		names = append(names, "apply_proposal")
	}
	var out []tool
	for _, t := range all {
		if !slices.Contains(names, t.Name) {
			continue
		}
		if s.Portfolio && t.Name != "portfolio_overview" {
			p := props{"project": str("Project slug from portfolio_overview")}
			for k, v := range t.InputSchema["properties"].(props) {
				p[k] = v
			}
			req, _ := t.InputSchema["required"].([]string)
			t.InputSchema = object(p, append([]string{"project"}, req...)...)
		}
		out = append(out, t)
	}
	return out
}

// calcProps is one operation, or a list of them under steps.
func calcProps() props {
	operation := func() props {
		return props{
			"op": str("add, days_between, full_weeks_between, sum, count, subtract, multiply, percent, compare_dates"), "unit": str("For date add: calendar, business, week, month"),
			"inputs": array(object(props{"value": str("Decimal text or YYYY-MM-DD"), "ref": str("A retrieved ref or k:today"), "question": boolean(), "step": num("Earlier step whose result is used")})),
			"refs":   array(str("Unique retrieved ref")), "label": str("Exact field label for sum over refs")}
	}
	all := operation()
	all["steps"] = array(object(operation(), "op"))
	return all
}

func decode(raw json.RawMessage, v any) error {
	if len(raw) == 0 || string(raw) == "null" {
		raw = []byte("{}")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("%w: %v", core.ErrInvalid, err)
	}
	return nil
}

type args struct {
	Type        string      `json:"type"`
	Types       []string    `json:"types"`
	CurrentOnly bool        `json:"current_only"`
	Pattern     string      `json:"pattern"`
	After       int64       `json:"after"`
	Op          string      `json:"op"`
	Unit        string      `json:"unit"`
	Inputs      []calcInput `json:"inputs"`
	Refs        []string    `json:"refs"`
	Label       string      `json:"label"`
	Steps       []calcStep  `json:"steps"`

	Project    string          `json:"project"`
	Query      string          `json:"query"`
	Limit      int             `json:"limit"`
	Ref        string          `json:"ref"`
	Around     *int            `json:"around"`
	Filter     string          `json:"filter"`
	Kind       string          `json:"kind"`
	Status     string          `json:"status"`
	Owner      string          `json:"owner"`
	DueBefore  string          `json:"due_before"`
	Text       string          `json:"text"`
	Action     string          `json:"action"`
	Fields     json.RawMessage `json:"fields"`
	SourceRefs []string        `json:"source_refs"`
	Reason     string          `json:"reason"`
	ProposalID int64           `json:"proposal_id"`
}

// scope returns the project a call works on. Only the portfolio takes a slug;
// a single-project server never accepts one.
func (s *server) scope(ctx context.Context, a args) (int64, error) {
	if !s.Portfolio {
		if a.Project != "" {
			return 0, fmt.Errorf("%w: this server is limited to one project", core.ErrInvalid)
		}
		return s.ProjectID, nil
	}
	if a.Project == "" {
		return 0, fmt.Errorf("%w: project slug is required", core.ErrInvalid)
	}
	list, err := s.Store.Projects(ctx, false)
	if err != nil {
		return 0, err
	}
	for _, p := range list {
		if p.Slug == a.Project {
			return p.ID, nil
		}
	}
	return 0, fmt.Errorf("%w: unknown project slug %q", core.ErrInvalid, a.Project)
}

func (s *server) call(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	if name == "submit_setup" && s.SetupID != 0 {
		var a struct {
			Items []core.SetupInput `json:"items"`
		}
		if err := decode(raw, &a); err != nil {
			return "", err
		}
		n, err := s.Store.SubmitSetup(ctx, s.ProjectID, s.SetupID, s.SessionID, s.SetupBatch, a.Items)
		if err != nil {
			return "", err
		}
		return marshal(map[string]int{"submitted": n}), nil
	}
	var a args
	if err := decode(raw, &a); err != nil {
		return "", err
	}
	if name == "portfolio_overview" {
		return s.overview(ctx)
	}
	pid, err := s.scope(ctx, a)
	if err != nil {
		return "", err
	}
	switch name {
	case "kb_search":
		return s.search(ctx, pid, a)
	case "kb_list":
		return s.listDocs(ctx, pid, a)
	case "calc":
		return s.calculate(ctx, pid, a)
	case "kb_read":
		return s.read(ctx, pid, a)
	case "list_documents":
		return s.documents(ctx, pid, a)
	case "list_records":
		return s.records(ctx, pid, a)
	case "get_record":
		return s.record(ctx, pid, a)
	case "propose_change":
		return s.propose(ctx, pid, a)
	default: // apply_proposal
		p, r, err := s.Store.DecideProposal(ctx, pid, a.ProposalID, true)
		if err != nil {
			return "", err
		}
		return marshal(map[string]any{"proposal_id": p.ID, "status": p.Status, "record": fmt.Sprintf("r:%d", r.ID)}), nil
	}
}

func marshal(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v) // only maps, strings and numbers are passed here
	return strings.TrimSuffix(b.String(), "\n")
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:max(n-1, 0)]) + "…"
}

// fit returns how many leading items fit in one result under key, and the result.
func fit[T any](key string, items []T, extra map[string]any) (int, string) {
	build := func(n int) string {
		m := map[string]any{key: items[:n]}
		for k, v := range extra {
			m[k] = v
		}
		if n < len(items) {
			m["truncated"] = true
		}
		return marshal(m)
	}
	if items == nil {
		items = []T{}
	}
	n := len(items)
	out := build(n)
	for n > 0 && utf8.RuneCountInString(out) > MaxResult {
		n--
		out = build(n)
	}
	return n, out
}

// log records what is about to be shown. It must succeed before the reply.
func (s *server) log(ctx context.Context, rs []core.Retrieval) error {
	if len(rs) == 0 {
		return nil
	}
	for i := range rs {
		rs[i].SessionID, rs[i].TurnID = s.SessionID, s.TurnID
	}
	if err := s.Store.LogRetrievals(ctx, rs); err != nil {
		return fmt.Errorf("could not record the sources, nothing returned: %w", err)
	}
	return nil
}

type excerpt struct {
	core.DocumentMeta
	Clause string `json:"clause,omitempty"`
	Main   bool   `json:"main,omitempty"`
	Ref    string `json:"ref"`
	Doc    string `json:"doc"`
	Where  string `json:"where"`
	Text   string `json:"text"`
}

func newExcerpt(c core.Chunk, text string) excerpt {
	where := c.Locator
	if c.Heading != "" {
		where += " · " + c.Heading
	}
	// Escaped characters can double a text; this keeps one item within the limit.
	return excerpt{DocumentMeta: c.DocumentMeta, Clause: c.Clause, Main: c.Main, Ref: fmt.Sprintf("c:%d", c.ID), Doc: clip(c.DocTitle, 200), Where: clip(where, 200), Text: clip(text, 2500)}
}

func (e excerpt) retrieval(pid int64) core.Retrieval {
	where := e.Doc + " | " + e.Where
	if e.DocDate != "" {
		where += " | " + e.DocDate
	}
	return core.Retrieval{ProjectID: pid, Ref: e.Ref, Text: where + "\n" + e.Text}
}

func (s *server) search(ctx context.Context, pid int64, a args) (string, error) {
	if strings.TrimSpace(a.Query) == "" {
		return "", fmt.Errorf("%w: query is required", core.ErrInvalid)
	}
	limit := a.Limit
	if limit <= 0 {
		limit = 6
	}
	var hits []core.Hit
	var err error
	if len(a.Types) > 0 || a.CurrentOnly {
		hits, err = s.Store.SearchFiltered(ctx, pid, a.Query, min(limit, 10), core.SearchFilter{Types: a.Types, CurrentOnly: a.CurrentOnly})
	} else {
		hits, err = s.Store.Search(ctx, pid, a.Query, min(limit, 10))
	}
	if err != nil {
		return "", err
	}
	items := make([]excerpt, len(hits))
	for i, h := range hits {
		items[i] = newExcerpt(h.Chunk, h.Excerpt)
	}
	n, out := fit("hits", items, nil)
	var rs []core.Retrieval
	for _, e := range items[:n] {
		rs = append(rs, e.retrieval(pid))
	}
	return out, s.log(ctx, rs)
}

func parseRef(ref, typ string) (int64, error) {
	ref = strings.Trim(strings.TrimSpace(ref), "[]")
	rest, ok := strings.CutPrefix(ref, typ+":")
	id, err := strconv.ParseInt(rest, 10, 64)
	if !ok || err != nil {
		return 0, fmt.Errorf("%w: ref must look like %s:12", core.ErrInvalid, typ)
	}
	return id, nil
}

func (s *server) read(ctx context.Context, pid int64, a args) (string, error) {
	id, err := parseRef(a.Ref, "c")
	if err != nil {
		return "", err
	}
	around := 1
	if a.Around != nil {
		around = min(max(*a.Around, 0), 2)
	}
	chunks, err := s.Store.Chunks(ctx, pid, id, around)
	if err != nil {
		return "", err
	}
	// Drop the farthest neighbours first, so the requested part always stays.
	for {
		items := make([]excerpt, len(chunks))
		at := 0
		for i, c := range chunks {
			items[i] = newExcerpt(c, c.Body)
			if c.ID == id {
				at = i
			}
		}
		n, out := fit("chunks", items, nil)
		if n == len(items) || len(chunks) == 1 {
			var rs []core.Retrieval
			for _, e := range items[:n] {
				rs = append(rs, e.retrieval(pid))
			}
			return out, s.log(ctx, rs)
		}
		if len(chunks)-1-at >= at {
			chunks = chunks[:len(chunks)-1]
		} else {
			chunks = chunks[1:]
		}
	}
}

func (s *server) documents(ctx context.Context, pid int64, a args) (string, error) {
	docs, err := s.Store.Documents(ctx, pid)
	if err != nil {
		return "", err
	}
	type item struct {
		Title string `json:"title"`
		core.DocumentMeta
		Ext     string `json:"ext"`
		Pages   int    `json:"pages"`
		Status  string `json:"status"`
		Warning string `json:"warning"`
		Main    bool   `json:"main,omitempty"`
	}
	items := []item{}
	f := strings.ToLower(a.Filter)
	for _, d := range docs {
		if f == "" || strings.Contains(strings.ToLower(d.Title+" "+d.RelPath), f) {
			items = append(items, item{clip(d.Title, 200), d.DocumentMeta, strings.TrimPrefix(d.Ext, "."), d.Pages, d.Status, clip(d.Warning, 750), d.Main})
		}
	}
	_, out := fit("documents", items, map[string]any{"count": len(items)})
	return out, nil
}

func recordView(r core.Record, ref string) map[string]any {
	out := map[string]any{"ref": ref, "kind": r.Kind, "title": r.Title, "status": r.Status, "owner": r.Owner, "body": r.Body}
	payload := marshal(r)
	var fields map[string]json.RawMessage
	_ = json.Unmarshal([]byte(payload), &fields)
	for name, value := range fields {
		if _, ok := recordFields()[name]; !ok {
			continue
		}
		if _, ok := out[name]; ok {
			continue
		}
		v := string(value)
		if v != "null" && v != `""` && v != "false" && v != "0" {
			out[name] = value
		}
	}
	return out
}

func recordEvidence(view map[string]any) string {
	var keys []string
	for key := range view {
		if key != "ref" {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	var b strings.Builder
	for _, key := range keys {
		switch value := view[key].(type) {
		case string:
			fmt.Fprintf(&b, "%s: %s\n", key, value)
		default:
			raw := marshal(value)
			if field, err := strconv.Unquote(raw); err == nil {
				raw = field
			}
			fmt.Fprintf(&b, "%s: %s\n", key, raw)
		}
	}
	return strings.TrimSpace(b.String())
}

func (s *server) records(ctx context.Context, pid int64, a args) (string, error) {
	list, err := s.Store.Records(ctx, core.RecordFilter{ProjectID: pid, Kind: a.Kind, Status: a.Status, Owner: a.Owner, DueBefore: a.DueBefore, Text: a.Text, Limit: 500})
	if err != nil {
		return "", err
	}
	items := make([]map[string]any, len(list))
	for i, r := range list {
		r.Title, r.Owner, r.Body = clip(r.Title, 200), clip(r.Owner, 100), clip(r.Body, 300)
		items[i] = recordView(r, fmt.Sprintf("r:%d", r.ID))
	}
	n, out := fit("records", items, map[string]any{"count": len(list), "today": s.Today()})
	logs := []core.Retrieval{}
	for _, it := range items[:n] {
		logs = append(logs, core.Retrieval{ProjectID: pid, Ref: it["ref"].(string), Text: recordEvidence(it)})
	}
	return out, s.log(ctx, logs)
}
func (s *server) record(ctx context.Context, pid int64, a args) (string, error) {
	id, err := parseRef(a.Ref, "r")
	if err != nil {
		return "", err
	}
	r, err := s.Store.Record(ctx, pid, id)
	if err != nil {
		return "", err
	}
	ref := fmt.Sprintf("r:%d", r.ID)
	r.Title = clip(r.Title, 300)
	r.Owner = clip(r.Owner, 100)
	sources := make([]core.Source, min(10, len(r.Sources)))
	for i := range sources {
		src := r.Sources[i]
		sources[i] = core.Source{Ref: clip(src.Ref, 40), DocTitle: clip(src.DocTitle, 120), Locator: clip(src.Locator, 100)}
	}
	longBody := utf8.RuneCountInString(r.Body) > 1800
	r.Body = clip(r.Body, 1800)
	view := recordView(r, ref)
	view["sources"], view["today"] = sources, s.Today()
	if longBody || len(sources) < len(r.Sources) {
		view["truncated"] = true
	}
	if r.DateRule != nil {
		view["date_rule"] = r.DateRule
	}
	for _, key := range []string{"sources", "body", "response", "value", "baseline_source", "clause", "date_rule"} {
		if utf8.RuneCountInString(marshal(view)) <= MaxResult {
			break
		}
		delete(view, key)
		view["truncated"] = true
	}
	out := marshal(view)
	return out, s.log(ctx, []core.Retrieval{{ProjectID: pid, Ref: ref, Text: recordEvidence(view)}})
}

func (s *server) overview(ctx context.Context) (string, error) {
	today := s.Today()
	sums, err := s.Store.Summaries(ctx, today)
	if err != nil {
		return "", err
	}
	items := []map[string]any{}
	var rs []core.Retrieval
	for _, m := range sums {
		ref := fmt.Sprintf("p:%d", m.Project.ID)
		item := map[string]any{
			"ref": ref, "project": m.Project.Slug, "name": clip(m.Project.Name, 200), "health": m.Health, "open_tasks": m.OpenTasks,
			"overdue": m.Overdue, "overdue_tasks": m.OverdueTasks, "due_soon": m.DueSoon, "blocked": m.Blocked, "high_risks": m.HighRisks,
			"open_issues": m.OpenIssues, "pending_proposals": m.Pending,
			"next_milestone": clip(m.NextTitle, 200), "next_milestone_due": m.NextDue,
		}
		items = append(items, item)
		snapshot := make(map[string]any, len(item))
		snapshot["today"] = today
		for key, value := range item {
			if key != "ref" {
				snapshot[key] = value
			}
		}
		rs = append(rs, core.Retrieval{ProjectID: m.Project.ID, Ref: ref, Text: marshal(snapshot)})
	}
	n, out := fit("projects", items, map[string]any{"today": today})
	return out, s.log(ctx, rs[:n])
}

func (s *server) propose(ctx context.Context, pid int64, a args) (string, error) {
	var f core.RecordPatch
	if err := decode(a.Fields, &f); err != nil {
		return "", err
	}
	f.Sources = nil
	p := core.Proposal{ProjectID: pid, Action: a.Action, Fields: f, Reason: clip(a.Reason, 500), Sources: []core.Source{}}
	var old core.Record
	switch a.Action {
	case "create":
		if f.Kind == nil || f.Title == nil || strings.TrimSpace(*f.Title) == "" {
			return "", fmt.Errorf("%w: fields.kind and fields.title are required", core.ErrInvalid)
		}
	case "update":
		id, err := parseRef(a.Ref, "r")
		if err != nil {
			return "", err
		}
		if old, err = s.Store.Record(ctx, pid, id); err != nil {
			return "", err
		}
		p.RecordID = id
	default:
		return "", fmt.Errorf("%w: action must be create or update", core.ErrInvalid)
	}
	sources, err := s.sources(ctx, pid, a.SourceRefs)
	if err != nil {
		return "", err
	}
	if len(sources) > 0 {
		p.Sources = sources
		merged := slices.Clone(old.Sources)
		for _, src := range sources {
			if !slices.ContainsFunc(merged, func(o core.Source) bool { return o.Ref == src.Ref }) {
				merged = append(merged, src)
			}
		}
		p.Fields.Sources = &merged
	}
	if f.Owner != nil && strings.TrimSpace(*f.Owner) != "" && *f.Owner != old.Owner {
		seen, err := s.Store.Retrieved(ctx, s.SessionID)
		if err != nil {
			return "", err
		}
		owner := " " + textnorm.Normalize(*f.Owner) + " "
		supported := false
		for _, src := range sources {
			supported = supported || strings.Contains(" "+textnorm.Normalize(seen[src.Ref])+" ", owner)
		}
		if !supported && s.TurnID != "" {
			t, err := s.Store.Turn(ctx, s.TurnID)
			supported = err == nil && t.SessionID == s.SessionID && strings.Contains(" "+textnorm.Normalize(t.Question)+" ", owner)
		}
		if !supported {
			p.Reason = strings.TrimSpace(p.Reason + " Suggested owner: " + clip(*f.Owner, 200))
			// Leave the owner as it is: empty on a new record, unchanged on an old one.
			p.Fields.Owner = nil
		}
	}
	p.Status = "pending"
	if p, err = s.Store.CreateProposal(ctx, p); err != nil {
		return "", err
	}
	return marshal(map[string]any{"proposal_id": p.ID, "status": "pending"}), nil
}

// sources accepts only refs the agent was shown in this session.
func (s *server) sources(ctx context.Context, pid int64, refs []string) ([]core.Source, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	seen, err := s.Store.Retrieved(ctx, s.SessionID)
	if err != nil {
		return nil, err
	}
	var out []core.Source
	for _, ref := range refs {
		ref = strings.Trim(strings.TrimSpace(ref), "[]")
		if _, ok := seen[ref]; !ok {
			return nil, fmt.Errorf("%w: source %q was not returned by a tool in this session", core.ErrInvalid, ref)
		}
		src := core.Source{Ref: ref}
		if strings.HasPrefix(ref, "k:") {
			src.DocTitle = "Calculation"
			out = append(out, src)
			continue
		}
		if id, err := parseRef(ref, "c"); err == nil {
			chunks, err := s.Store.Chunks(ctx, pid, id, 0)
			if err != nil {
				return nil, fmt.Errorf("source %s: %w", ref, err)
			}
			i := slices.IndexFunc(chunks, func(c core.Chunk) bool { return c.ID == id })
			if i < 0 {
				return nil, fmt.Errorf("source %s: %w", ref, core.ErrNotFound)
			}
			src.DocTitle, src.Locator = chunks[i].DocTitle, chunks[i].Locator
		} else {
			id, err := parseRef(ref, "r")
			if err != nil {
				return nil, errors.Join(core.ErrInvalid, err)
			}
			r, err := s.Store.Record(ctx, pid, id)
			if err != nil {
				return nil, fmt.Errorf("source %s: %w", ref, err)
			}
			src.DocTitle, src.Locator = r.Title, r.Kind
		}
		out = append(out, src)
	}
	return out, nil
}
