package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"projectmanager/internal/agent/fakeclaude"
	"projectmanager/internal/core"
	"projectmanager/internal/ingest"
	"projectmanager/internal/mcpserver"
	"projectmanager/internal/store"
)

// caseItem is what an agent would submit; doc names the file the quote is in.
type caseItem struct {
	Key      string         `json:"key"`
	Group    string         `json:"group"`
	Doc      string         `json:"doc"`
	Fields   map[string]any `json:"fields"`
	Quote    string         `json:"quote"`
	Rule     *core.DateRule `json:"rule,omitempty"`
	Party    string         `json:"party,omitempty"`
	Percent  string         `json:"percent,omitempty"`
	Damages  bool           `json:"damages,omitempty"`
	Evidence []caseQuote    `json:"evidence,omitempty"`
}

type caseQuote struct{ Doc, Quote string }

// fakeSetup makes the test binary read the setup input like claude would and
// submit the items in FAKE_SETUP through the real tool server.
func fakeSetup() {
	file := os.Getenv("FAKE_SETUP")
	if os.Getenv("PM_FAKE_CLAUDE") == "" || file == "" || !slices.Contains(os.Args, "--mcp-config") {
		return
	}
	if err := runFakeSetup(file); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(0)
}

func runFakeSetup(file string) error {
	ctx := context.Background()
	input, _ := io.ReadAll(os.Stdin)
	call := fakeclaude.Call{Args: os.Args[1:]}
	var conf struct {
		MCPServers map[string]struct {
			Args []string
			Env  map[string]string
		} `json:"mcpServers"`
	}
	b, err := os.ReadFile(call.Flag("--mcp-config"))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &conf); err != nil {
		return err
	}
	pm := conf.MCPServers["pm"]
	number := func(flag string) int64 {
		n, _ := strconv.ParseInt(fakeclaude.Call{Args: pm.Args}.Flag(flag), 10, 64)
		return n
	}
	if log := os.Getenv("FAKE_SETUP_LOG"); log != "" {
		f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		line, _ := json.Marshal(fakeclaude.Call{Args: os.Args[1:], Stdin: string(input)})
		f.Write(append(line, '\n'))
		f.Close()
	}
	header := regexp.MustCompile(`(?m)^\[(c:\d+)\] ([^|]*)\|`)
	marks := header.FindAllStringSubmatchIndex(string(input), -1)
	find := func(doc, quote string) string {
		for i, m := range marks {
			end := len(input)
			if i+1 < len(marks) {
				end = marks[i+1][0]
			}
			if strings.HasPrefix(string(input[m[4]:m[5]]), doc) && strings.Contains(string(input[m[0]:end]), quote) {
				return string(input[m[2]:m[3]])
			}
		}
		return ""
	}
	var items []caseItem
	if b, err = os.ReadFile(file); err != nil {
		return err
	}
	if err := json.Unmarshal(b, &items); err != nil {
		return err
	}
	var submit []core.SetupInput
	for _, it := range items {
		ref := find(it.Doc, it.Quote)
		if ref == "" {
			continue
		}
		fields, _ := json.Marshal(it.Fields)
		in := core.SetupInput{Key: it.Key, Group: it.Group, Ref: ref, Quote: it.Quote, Rule: it.Rule, Party: it.Party, Percent: it.Percent, Damages: it.Damages}
		if err := json.Unmarshal(fields, &in.Fields); err != nil {
			return err
		}
		for _, e := range it.Evidence {
			if r := find(e.Doc, e.Quote); r != "" {
				in.Evidence = append(in.Evidence, core.SetupEvidence{Ref: r, Quote: e.Quote})
			}
		}
		submit = append(submit, in)
	}
	db, err := store.Open(ctx, filepath.Join(pm.Env["PM_HOME"], "pm.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	var requests bytes.Buffer
	for part := range slices.Chunk(submit, 40) {
		line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": "submit_setup", "arguments": map[string]any{"items": part}}})
		requests.Write(append(line, '\n'))
	}
	var replies bytes.Buffer
	if err := mcpserver.Serve(ctx, mcpserver.Config{Store: db, ProjectID: number("--project"), SetupID: number("--setup"),
		SetupBatch: int(number("--batch")), SessionID: pm.Env["PM_SESSION_ID"]}, &requests, &replies); err != nil {
		return err
	}
	if strings.Contains(replies.String(), `"isError":true`) {
		return fmt.Errorf("submit_setup: %s", replies.String())
	}
	cost := 0.05
	if v, err := strconv.ParseFloat(os.Getenv("FAKE_SETUP_COST"), 64); err == nil {
		cost = v
	}
	out, _ := json.Marshal(map[string]any{"type": "system", "subtype": "init", "mcp_servers": []any{map[string]any{"name": "pm", "status": "connected"}}})
	fmt.Println(string(out))
	subtype := os.Getenv("FAKE_SETUP_SUBTYPE")
	if subtype == "" {
		subtype = "success"
	}
	out, _ = json.Marshal(map[string]any{"type": "result", "subtype": subtype, "is_error": subtype != "success", "result": "done", "total_cost_usd": cost})
	fmt.Println(string(out))
	return nil
}

func fields(kind, title string, more ...string) map[string]any {
	f := map[string]any{"kind": kind, "title": title}
	for i := 0; i+1 < len(more); i += 2 {
		f[more[i]] = more[i+1]
	}
	return f
}

func rule(after string, n int, unit, dir string) *core.DateRule {
	return &core.DateRule{After: after, N: n, Unit: unit, Dir: dir}
}

const us, client = "Delta Integrated Projects", "Al Noor Health Company"

func caseItems() []caseItem {
	const contract, amendment, minutes, arabic = "01", "02", "06", "07"
	party := func(key, name, quote string) caseItem {
		return caseItem{Key: key, Group: "parties", Doc: contract, Fields: fields("stakeholder", name), Quote: quote, Party: name}
	}
	term := func(key, doc, title, quote string, more ...string) caseItem {
		return caseItem{Key: key, Group: "terms", Doc: doc, Fields: fields("term", title, append([]string{"term_key", key}, more...)...), Quote: quote}
	}
	date := func(key, title, quote string, r *core.DateRule) caseItem {
		return caseItem{Key: key, Group: "dates", Doc: contract, Fields: fields("milestone", title), Quote: quote, Rule: r}
	}
	pay := func(key, title, amount, percent, quote, trigger string) caseItem {
		return caseItem{Key: key, Group: "payments", Doc: contract, Percent: percent, Quote: quote,
			Fields: fields("payment", title, "amount", amount, "currency", "EGP", "direction", "in", "trigger", trigger)}
	}
	duty := func(key, title, who, quote string, r *core.DateRule) caseItem {
		return caseItem{Key: key, Group: "duties", Doc: contract, Fields: fields("obligation", title), Quote: quote, Rule: r, Party: who}
	}
	told := func(key, group string, f map[string]any, quote string) caseItem {
		return caseItem{Key: key, Group: group, Doc: minutes, Fields: f, Quote: quote}
	}
	handover := "Performance bond and insurance policy were handed over on 20 September 2026."
	received := "The Advance Payment was received on 10 September 2026."
	items := []caseItem{
		party("client", client, `Al Noor Health Company ("the Client")`),
		party("contractor", us, `Delta Integrated Projects ("the Contractor")`),
		term("price", contract, "Contract Price", "The Contract Price is EGP 18,400,000, fixed, excluding value added tax.", "amount", "18400000", "currency", "EGP"),
		term("ld_amount", contract, "Damages per week", "(EGP 92,000) for each full week of delay.", "amount", "92000"),
		term("ld_cap", contract, "Damages limit", "Liquidated damages are limited to 10% of the Contract Price.", "value", "10", "unit", "%"),
		term("ld_cap", amendment, "Damages limit", `"10%" is replaced by "8%"`, "value", "8", "unit", "%"),
		term("payment_days", contract, "Payment term", "within 45 days after receiving it.", "value", "45", "unit", "days"),
		term("payment_days", amendment, "Payment term", `"45 days" is replaced by "30 days"`, "value", "30", "unit", "days"),
		term("warranty_months", contract, "Warranty", "The Warranty Period is 12 months from Practical Completion.", "value", "12", "unit", "months"),
		term("notice_method", contract, "Notices", "delivered by courier to the Client's Representative with a copy by e-mail."),
		term("extension", contract, "Extension of time", "The Contractor is entitled to an extension of the dates in clause 4 only for"),
		term("excluded", contract, "Excluded", "Excluded: medical equipment, loose furniture"),

		{Key: "signature", Group: "dates", Doc: contract, Quote: "This Contract is signed on 6 September 2026",
			Fields: fields("milestone", "Contract signature", "done_on", "2026-09-06", "status", "done")},
		date("advance_received", "Advance Payment received", "after the Contractor receives the Advance Payment.", nil),
		told("advance_received", "dates", fields("milestone", "Advance Payment received", "done_on", "2026-09-10", "status", "done"), received),
		date("commencement", "Commencement Date", "the date falling 14 days after the Contractor receives the Advance Payment.", rule("item:advance_received", 14, "calendar", "after")),
		told("commencement", "dates", fields("milestone", "Commencement Date", "baseline", "2026-09-24"), "Both parties confirm the Commencement Date of 24 September 2026."),
		date("design", "Design package submitted (D1)", "within 30 days after the Commencement Date.", rule("item:commencement", 30, "calendar", "after")),
		date("go_live", "Go-Live", "within 150 days after the Commencement Date.", rule("item:commencement", 150, "calendar", "after")),
		date("completion", "Practical Completion", "within 180 days after the Commencement Date", rule("item:commencement", 180, "calendar", "after")),
		date("warranty_end", "End of Warranty Period", "12 months from Practical Completion.", rule("item:completion", 12, "month", "after")),
		date("mep_rough_in", "MEP rough-in certified", "on completion of MEP rough-in, certified by the Client.", nil),

		{Key: "advance", Group: "payments", Doc: contract, Percent: "20", Quote: "20% (EGP 3,680,000) within 10 days after signature", Rule: rule("item:signature", 10, "calendar", "after"),
			Fields: fields("payment", "Advance EGP 3,680,000", "amount", "3680000", "currency", "EGP", "direction", "in")},
		told("advance", "payments", fields("payment", "Advance", "done_on", "2026-09-10", "status", "paid"), received),
		pay("p1", "P1 EGP 2,760,000", "2760000", "15", "P1: 15% (EGP 2,760,000) on written approval of the design package.", "item:design"),
		{Key: "p1", Group: "payments", Doc: arabic, Fields: fields("payment", "P1", "invoiced_on", "2026-11-18", "status", "invoiced"),
			Quote: "فاتورة الدفعة P1 استلمها العميل يوم 18 نوفمبر 2026", Rule: rule("2026-11-18", 30, "calendar", "after"),
			Evidence: []caseQuote{{amendment, `"45 days" is replaced by "30 days"`}}},
		pay("p2", "P2 EGP 4,600,000", "4600000", "25", "P2: 25% (EGP 4,600,000) on completion of MEP rough-in", "item:mep_rough_in"),
		pay("p3", "P3 EGP 3,680,000", "3680000", "20", "P3: 20% (EGP 3,680,000) on Go-Live.", "item:go_live"),
		pay("p4", "P4 EGP 2,760,000", "2760000", "15", "P4: 15% (EGP 2,760,000) on Practical Completion.", "item:completion"),
		pay("retention", "Retention EGP 920,000", "920000", "5", "Retention: 5% (EGP 920,000) on expiry of the Warranty Period.", "item:warranty_end"),

		duty("bond", "Performance bond", us, "within 15 days after signature.", rule("item:signature", 15, "calendar", "after")),
		told("bond", "duties", fields("obligation", "Performance bond", "done_on", "2026-09-20", "status", "met"), handover),
		duty("bond_valid", "Performance bond stays valid", us, "It shall stay valid until 30 days after Practical Completion.", rule("item:completion", 30, "calendar", "after")),
		duty("insurance", "All-risk insurance", us, "within 21 days after signature", rule("item:signature", 21, "calendar", "after")),
		told("insurance", "duties", fields("obligation", "Insurance", "done_on", "2026-09-20", "status", "met"), handover),
		{Key: "report", Group: "duties", Doc: contract, Party: us, Quote: "submit a progress report by the 5th day of each month.",
			Fields: map[string]any{"kind": "obligation", "title": "Progress report", "repeat": map[string]any{"mode": "monthly_day", "day": 5}}},
		duty("inspection", "Request inspection", us, "at least 10 Business Days before it expects Practical Completion.", rule("item:completion", 10, "business", "before")),
		duty("variation_effect", "Price and time effect of a variation", us, "state its price and time effect within 7 days.", rule("event:each variation request", 7, "calendar", "after")),
		duty("delay_notice", "Notice of each delay event", us, "within 14 days after it became aware", rule("event:Delay event", 14, "calendar", "after")),
		duty("personnel", "Key personnel change", us, "Replacement needs 30 days' written notice", rule("event:Replacement", 30, "calendar", "before")),
		duty("site_access", "Site access", client, "give access to the site within 10 days after signature.", rule("item:signature", 10, "calendar", "after")),
		duty("comment", "Comment on submissions", client, "within 10 Business Days after receiving it.", rule("event:each submission", 10, "business", "after")),
		duty("patient_data", "Complete patient data", client, "at least 60 days before the Go-Live date", rule("item:go_live", 60, "calendar", "before")),
		duty("certificate", "Certificate or defect list", client, "within 7 Business Days after the inspection.", rule("event:inspection", 7, "business", "after")),

		{Key: "patient_data", Group: "duties", Doc: arabic, Fields: fields("obligation", "Patient data", "due", "2027-01-10"), Quote: "أفاد طارق سمير أن العميل سيسلمها يوم 10 يناير 2027"},
		{Key: "power", Group: "assumptions", Doc: contract, Fields: fields("assumption", "Main power available", "body", "400 kVA before testing"), Quote: "the main power supply of the building (400 kVA) is available"},
		{Key: "records", Group: "assumptions", Doc: contract, Fields: fields("assumption", "Patient records", "body", "At most 60,000"), Quote: "patient data does not exceed 60,000 records."},
		{Key: "records", Group: "assumptions", Doc: arabic, Fields: fields("assumption", "Patient records", "body", "About 85,000"), Quote: "عدد السجلات حوالي 85,000 سجل"},
	}
	for i := range items {
		items[i].Damages = items[i].Key == "completion"
	}
	for i := 1; i <= 6; i++ {
		title := []string{"approved design package", "MEP shop drawings", "configured HIS and migrated patient data", "test and commissioning reports", "as-built drawings and operation manuals", "training of 25 users"}[i-1]
		items = append(items, caseItem{Key: fmt.Sprintf("d%d", i), Group: "deliverables", Doc: contract,
			Fields: fields("deliverable", fmt.Sprintf("D%d %s", i, title)), Quote: fmt.Sprintf("D%d %s", i, title)})
	}
	return items
}

type setupEnv struct {
	db   *store.DB
	m    *Manager
	pid  int64
	docs map[string]int64
	log  string
}

// newSetupEnv indexes the files of testdata/pmcase with the real ingester.
func newSetupEnv(t *testing.T, items []caseItem) setupEnv {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	home := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(home, "pm.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	p, err := db.CreateProject(ctx, core.Project{Slug: "case", Name: "Case", RootDir: filepath.Join(t.TempDir(), "case")})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(p.DocsDir, os.DirFS("../../testdata/pmcase/docs")); err != nil {
		t.Fatal(err)
	}
	done := make(chan int64, 1)
	worker := ingest.New(db, nil, func(id int64) { done <- id })
	go func() { _ = worker.Run(ctx) }()
	worker.Request(p.ID, false)
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("scan timeout")
	}
	env := setupEnv{db: db, pid: p.ID, docs: map[string]int64{}, log: filepath.Join(home, "setup.jsonl")}
	list, err := db.Documents(ctx, p.ID)
	if err != nil || len(list) != 10 {
		t.Fatal(len(list), err)
	}
	for _, d := range list {
		env.docs[d.RelPath[:2]] = d.ID
	}
	path, _ := fakeclaude.Setup(t)
	b, _ := json.Marshal(items)
	file := filepath.Join(home, "items.json")
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_SETUP", file)
	t.Setenv("FAKE_SETUP_LOG", env.log)
	if err := db.SetSetting(ctx, "claude_path", path); err != nil {
		t.Fatal(err)
	}
	env.m = NewManager(Config{Store: db, Home: home, PMPath: "/usr/local/bin/pm", Timeout: 30 * time.Second})
	t.Cleanup(env.m.Close)
	return env
}

func (e setupEnv) ids(prefixes ...string) []int64 {
	var out []int64
	for _, p := range prefixes {
		out = append(out, e.docs[p])
	}
	return out
}

func (e setupEnv) finished(t *testing.T, id int64) core.SetupRun {
	t.Helper()
	for range 2000 {
		run, err := e.db.SetupStatus(context.Background(), e.pid, id)
		if err != nil {
			t.Fatal(err)
		}
		if run.State != "running" && !e.m.AnyBusy() {
			return run
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("setup did not finish")
	return core.SetupRun{}
}

func (e setupEnv) run(t *testing.T, prefixes ...string) (core.SetupRun, []core.SetupItem) {
	t.Helper()
	run, err := e.m.StartSetup(context.Background(), e.pid, e.ids(prefixes...))
	if err != nil {
		t.Fatal(err)
	}
	run = e.finished(t, run.ID)
	if run.State != "review" {
		t.Fatal(run.State, run.Error)
	}
	items, err := e.db.SetupItems(context.Background(), e.pid, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	return run, items
}

func live(items []core.SetupItem, key string) core.SetupItem {
	for _, it := range items {
		if it.Key == key && it.State != "superseded" {
			return it
		}
	}
	return core.SetupItem{}
}

func nextFifth() string {
	day := time.Now()
	next := time.Date(day.Year(), day.Month(), 5, 0, 0, 0, 0, time.Local)
	if day.Day() > 5 {
		next = next.AddDate(0, 1, 0)
	}
	return next.Format(time.DateOnly)
}

// Every dated row of expected_setup.csv, and every row that must stay empty.
func expectedDates() map[string]string {
	return map[string]string{
		"signature": "2026-09-06", "advance_received": "2026-09-10", "commencement": "2026-09-24", "design": "2026-10-24",
		"go_live": "2027-02-21", "completion": "2027-03-23", "warranty_end": "2028-03-23",
		"advance": "2026-09-16", "p1": "2026-12-18", "p2": "", "p3": "", "p4": "", "retention": "",
		"bond": "2026-09-21", "bond_valid": "2027-04-22", "insurance": "2026-09-27", "report": nextFifth(),
		"inspection": "2027-03-09", "variation_effect": "", "delay_notice": "", "personnel": "",
		"site_access": "2026-09-16", "comment": "", "patient_data": "2026-12-23", "certificate": "",
		"power": "", "records": "", "d1": "", "d2": "", "d3": "", "d4": "", "d5": "", "d6": "",
	}
}

func TestContractSetupGivesTheExpectedDates(t *testing.T) {
	ctx := context.Background()
	e := newSetupEnv(t, caseItems())
	estimate, err := e.db.EstimateSetup(ctx, e.pid, e.ids("01", "02", "06", "07"))
	if err != nil || estimate.BudgetUSD != 1 || estimate.LooksUnsigned || len(estimate.Unread) != 0 || estimate.SendCharacters != estimate.Characters {
		t.Fatalf("estimate: %+v %v", estimate, err)
	}
	run, items := e.run(t, "01", "02", "06", "07")
	if run.CostUSD != 0.05 || len(run.Unread) != 0 {
		t.Fatalf("run: %+v", run)
	}
	want := expectedDates()
	for key, date := range want {
		it := live(items, key)
		if it.ID == 0 {
			t.Error("missing", key)
			continue
		}
		got := it.ComputedDate
		if key == "advance_received" {
			got = *it.Fields.DoneOn
		}
		if got != date {
			t.Errorf("%s: %q, want %q (%+v)", key, got, date, it.Warnings)
		}
	}
	// Only the source that disagrees needs a decision of its own.
	for _, it := range items {
		if it.State != "superseded" && len(it.Warnings) > 0 && it.Key != "records" {
			t.Errorf("unexpected warning on %s: %+v", it.Key, it.Warnings)
		}
	}
	for key, clause := range map[string]string{"price": "5.1", "ld_amount": "12.1", "payment_days": "2"} {
		if got := live(items, key).Clause; got != clause && key != "payment_days" {
			t.Error(key, got)
		}
	}
	if cap := live(items, "ld_cap"); *cap.Fields.Value != "8" || !strings.Contains(cap.ChangedBy, "was 10%") || len(cap.Alternatives) != 1 {
		t.Fatalf("damages limit: %+v", cap)
	}
	if days := live(items, "payment_days"); *days.Fields.Value != "30" {
		t.Fatalf("payment term: %+v", days)
	}
	if _, err := e.db.DecideSetup(ctx, e.pid, run.ID, core.SetupDecision{Action: "accept_all"}); err == nil {
		t.Fatal("accepted before knowing which party we are")
	}
	items, err = e.db.DecideSetup(ctx, e.pid, run.ID, core.SetupDecision{Action: "accept_all", OurParty: us})
	if err != nil {
		t.Fatal(err)
	}
	if live(items, "records").Decision != "pending" {
		t.Fatal("a row with a warning was accepted without a warning")
	}
	items, err = e.db.DecideSetup(ctx, e.pid, run.ID, core.SetupDecision{Action: "accept", ItemID: live(items, "records").ID})
	if err != nil {
		t.Fatal(err)
	}
	for key, date := range want {
		it := live(items, key)
		if it.Decision != "accepted" {
			t.Error("not accepted:", key)
			continue
		}
		r, err := e.db.Record(ctx, e.pid, it.RecordID)
		if err != nil {
			t.Fatal(err)
		}
		got := r.Baseline
		switch key {
		case "signature", "advance_received":
			got = r.DoneOn
		}
		forecast := ""
		if key == "patient_data" {
			forecast = "2027-01-10"
		}
		if got != date || r.Due != forecast {
			t.Errorf("record %s: %q (due %q), want %q", key, got, r.Due, date)
		}
		switch key {
		case "bond", "insurance":
			if r.DoneOn != "2026-09-20" || r.Status != "met" || r.Side != "us" {
				t.Errorf("%s: %+v", key, r)
			}
		case "patient_data":
			if r.Side != "them" || r.Owner != "" || r.DateRule == nil || !strings.HasPrefix(r.DateRule.After, "r:") {
				t.Errorf("%s: %+v", key, r)
			}
		case "advance":
			if r.DoneOn != "2026-09-10" || r.Status != "paid" {
				t.Errorf("%s: %+v", key, r)
			}
		case "p1":
			if r.InvoicedOn != "2026-11-18" || r.Trigger != fmt.Sprintf("r:%d", live(items, "design").RecordID) {
				t.Errorf("%s: %+v", key, r)
			}
		case "p3":
			if r.Trigger != fmt.Sprintf("r:%d", live(items, "go_live").RecordID) {
				t.Errorf("%s: %+v", key, r)
			}
		}
	}
	records, err := e.db.Records(ctx, core.RecordFilter{ProjectID: e.pid})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		if r.Kind == "task" || len(r.Sources) == 0 {
			t.Error("bad record:", r.Kind, r.Title)
		}
	}
}

func TestContractAloneWaitsThenMovesAfterOneConfirmation(t *testing.T) {
	ctx := context.Background()
	e := newSetupEnv(t, caseItems())
	run, items := e.run(t, "01")
	for _, key := range []string{"commencement", "go_live", "completion"} {
		it := live(items, key)
		if it.State != "waiting" || it.WaitingFor != "Advance Payment received" || it.ComputedDate != "" {
			t.Errorf("%s: %s %q %q", key, it.State, it.WaitingFor, it.ComputedDate)
		}
	}
	items, err := e.db.DecideSetup(ctx, e.pid, run.ID, core.SetupDecision{Action: "accept_all", OurParty: us})
	if err != nil {
		t.Fatal(err)
	}
	id := live(items, "advance_received").RecordID
	status, date := "done", "2026-09-10"
	patch := core.RecordPatch{Status: &status, DoneOn: &date}
	preview, err := e.db.PreviewRecordDates(ctx, e.pid, id, patch)
	if err != nil || len(preview.Moves) == 0 {
		t.Fatal(preview, err)
	}
	if _, err := e.db.ApplyRecordDates(ctx, e.pid, id, patch, preview.Token); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"commencement": "2026-09-24", "design": "2026-10-24", "go_live": "2027-02-21",
		"completion": "2027-03-23", "inspection": "2027-03-09", "patient_data": "2026-12-23", "warranty_end": "2028-03-23"} {
		r, err := e.db.Record(ctx, e.pid, live(items, key).RecordID)
		if err != nil || r.Baseline != want {
			t.Errorf("%s: %q, want %q %v", key, r.Baseline, want, err)
		}
	}
}

func TestSetupStopsAtItsCostLimit(t *testing.T) {
	ctx := context.Background()
	e := newSetupEnv(t, caseItems())
	t.Setenv("FAKE_SETUP_COST", "1.00")
	t.Setenv("FAKE_SETUP_SUBTYPE", "error_max_budget_usd")
	run, err := e.m.StartSetup(ctx, e.pid, e.ids("01"))
	if err != nil {
		t.Fatal(err)
	}
	run = e.finished(t, run.ID)
	items, err := e.db.SetupItems(ctx, e.pid, run.ID)
	if err != nil || run.State != "budget" || len(run.Unread) == 0 || len(items) == 0 {
		t.Fatalf("%s: unread %d, items %d, %v", run.State, len(run.Unread), len(items), err)
	}
	calls := fakeclaude.Calls(e.log)
	if len(calls) != 1 || calls[0].Flag("--max-budget-usd") != "1.0000" || calls[0].Flag("--allowedTools") != "mcp__pm__submit_setup" {
		t.Fatalf("%+v", calls)
	}
	// Reading the rest is a new pass with its own limit, only of what was left.
	t.Setenv("FAKE_SETUP_COST", "0.02")
	t.Setenv("FAKE_SETUP_SUBTYPE", "")
	if _, err := e.m.ReadMoreSetup(ctx, e.pid, run.ID, nil); err != nil {
		t.Fatal(err)
	}
	run = e.finished(t, run.ID)
	again, err := e.db.SetupItems(ctx, e.pid, run.ID)
	if err != nil || run.State != "review" || len(run.Unread) != 0 || run.CostUSD != 1.02 || len(again) != len(items) {
		t.Fatalf("%s: unread %d, items %d then %d, %v", run.State, len(run.Unread), len(items), len(again), err)
	}
}

func TestCaseDocumentTypesAndCurrentRevision(t *testing.T) {
	ctx := context.Background()
	e := newSetupEnv(t, nil)
	types := map[string]string{"01": "contract", "02": "amendment", "03": "schedule", "04": "schedule", "05": "budget",
		"06": "minutes", "07": "minutes", "08": "change", "09": "risk_register", "10": "correspondence"}
	docs, err := e.db.Documents(ctx, e.pid)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range docs {
		n := d.RelPath[:2]
		if d.Type != types[n] || d.Current != (n != "03") {
			t.Errorf("%s: type %s current %v revision %q date %q", d.RelPath, d.Type, d.Current, d.Revision, d.DocDate)
		}
	}
	hits, err := e.db.SearchFiltered(ctx, e.pid, "completion", 20, core.SearchFilter{Types: []string{"schedule"}, CurrentOnly: true})
	if err != nil || len(hits) == 0 {
		t.Fatal(hits, err)
	}
	for _, h := range hits {
		if h.Type != "schedule" || !h.Current || h.Revision != "2" {
			t.Errorf("%+v", h)
		}
	}
	// The user's choice survives a rescan.
	if _, err := e.db.SetDocumentType(ctx, e.pid, e.docs["09"], "report"); err != nil {
		t.Fatal(err)
	}
	states, err := e.db.FileStates(ctx, e.pid)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range states {
		if s.ID == e.docs["09"] {
			if err := e.db.ReplaceFile(ctx, s, s, []core.Chunk{{Body: "Risk, probability, impact"}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if d, err := e.db.Document(ctx, e.pid, e.docs["09"]); err != nil || d.Type != "report" {
		t.Fatal(d.Type, err)
	}
}
