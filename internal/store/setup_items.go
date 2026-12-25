package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"projectmanager/internal/calc"
	"projectmanager/internal/clock"
	"projectmanager/internal/core"
	"projectmanager/internal/docmeta"
	"projectmanager/internal/textnorm"
)

var setupKinds = map[string]string{"parties": "stakeholder", "terms": "term", "dates": "milestone", "deliverables": "deliverable", "payments": "payment", "duties": "obligation", "assumptions": "assumption"}
var setupKey = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,79}$`)

const itemCols = "id,run_id,item_key,item_group,fields,ref,clause,quote,rule,party,percent,evidence,state,warnings,decision,computed_date,calculation,waiting_for,changed_by,alternatives,record_id"

func scanSetupItem(s scanner) (item core.SetupItem, err error) {
	var fields, rule, evidence, warnings, alts string
	err = missing(s.Scan(&item.ID, &item.RunID, &item.Key, &item.Group, &fields, &item.Ref, &item.Clause, &item.Quote, &rule, &item.Party, &item.Percent, &evidence,
		&item.State, &warnings, &item.Decision, &item.ComputedDate, &item.Calculation, &item.WaitingFor, &item.ChangedBy, &alts, &item.RecordID))
	if err != nil {
		return
	}
	for _, v := range []struct {
		text string
		out  any
	}{{fields, &item.Fields}, {rule, &item.Rule}, {evidence, &item.Evidence}, {warnings, &item.Warnings}, {alts, &item.Alternatives}} {
		if err = json.Unmarshal([]byte(v.text), v.out); err != nil {
			return
		}
	}
	return
}

func setupRows(ctx context.Context, q setupReader, id int64) ([]core.SetupItem, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+itemCols+" FROM setup_items WHERE run_id=? ORDER BY id", id)
	return collect(rows, err, scanSetupItem)
}

func (d *DB) SetupItems(ctx context.Context, pid, id int64) ([]core.SetupItem, error) {
	var found int64
	if err := missing(d.db.QueryRowContext(ctx, "SELECT id FROM setup_runs WHERE project_id=? AND id=?", pid, id).Scan(&found)); err != nil {
		return nil, err
	}
	return setupRows(ctx, d.db, id)
}

func setupSources(ctx context.Context, q setupReader, id int64) (map[string]core.SetupClause, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+setupClauseCols+" FROM setup_clauses WHERE run_id=?", id)
	clauses, err := collect(rows, err, scanSetupClause)
	if err != nil {
		return nil, err
	}
	out := make(map[string]core.SetupClause, len(clauses))
	for _, c := range clauses {
		out[c.Ref] = c
	}
	return out, nil
}

// settled reports an item that has its record already.
func settled(it core.SetupItem) bool {
	return it.Decision == "accepted" || it.Decision == recordedDecision
}

func valueOf[T any](p *T) (v T) {
	if p != nil {
		return *p
	}
	return
}
func ptr[T any](v T) *T { return &v }

func (d *DB) SubmitSetup(ctx context.Context, pid, id int64, session string, batch int, inputs []core.SetupInput) (n int, err error) {
	if len(inputs) < 1 || len(inputs) > 40 {
		return 0, invalid("submit 1 to 40 setup items per call")
	}
	err = d.write(ctx, func(tx *sql.Tx) error {
		if err := activeSetup(ctx, tx, pid, id, session); err != nil {
			return err
		}
		sources, err := setupSources(ctx, tx, id)
		if err != nil {
			return err
		}
		for _, item := range inputs {
			item.Ref = strings.Trim(item.Ref, "[]")
			source, ok := sources[item.Ref]
			if !ok || source.Read || source.Batch != batch || batch < 1 || batch > setupBatches {
				return invalid("item ref must belong to the current setup batch")
			}
			kind := setupKinds[item.Group]
			if kind == "" {
				return invalid("unknown setup group")
			}
			if !setupKey.MatchString(item.Key) {
				return invalid("setup item key must use lowercase ASCII letters, digits, underscores or hyphens")
			}
			item.Fields.Kind = ptr(kind)
			if item.Damages && kind == "milestone" {
				item.Fields.Extra = json.RawMessage(`{"damages":true}`)
			}
			// Sources and side are set by the app. An empty side is allowed until review.
			item.Fields.Sources, item.Fields.Side, item.Fields.BaselineSource = nil, nil, nil
			if item.Rule == nil {
				item.Rule = item.Fields.DateRule
			}
			item.Fields.DateRule = nil
			if _, err := patchRecord(core.Record{ProjectID: pid}, item.Fields); err != nil {
				return err
			}
			if err := validateRule(item.Rule); err != nil {
				return err
			}
			if item.Rule != nil {
				ref := item.Rule.After
				tail, key := strings.CutPrefix(ref, "item:")
				if !(key && setupKey.MatchString(tail)) && !(strings.HasPrefix(ref, "event:") && len(ref) > 6) && !validDate(ref) {
					return invalid("setup rules must use item:key, event:name or a date quoted from the source")
				}
				if kind != "milestone" && kind != "obligation" && kind != "payment" {
					return invalid("only milestone, obligation and payment items support a date rule")
				}
			}
			if item.Percent != "" {
				if pct, e := calc.Decimal(item.Percent); e != nil || pct.Sign() < 0 || pct.Cmp(big.NewRat(100, 1)) > 0 {
					return invalid("setup percent must be decimal text between 0 and 100")
				}
			}
			if len(item.Evidence) > 8 || utf8.RuneCountInString(item.Quote) > 200 {
				return invalid("quotes are limited to 200 characters and 8 supporting quotes")
			}
			for i, e := range item.Evidence {
				e.Ref = strings.Trim(e.Ref, "[]")
				c, ok := sources[e.Ref]
				if !ok || c.Batch != batch && !c.Read {
					return invalid("supporting ref must have been sent to setup")
				}
				if utf8.RuneCountInString(e.Quote) > 200 {
					return invalid("quotes are limited to 200 characters")
				}
				item.Evidence[i] = e
			}
			// A payment "on" an event is not dated by it: it still needs a
			// certificate or an invoice. Keep the trigger and leave the date empty.
			trigger := valueOf(item.Fields.Trigger)
			if kind == "payment" && item.Rule != nil && item.Rule.N == 0 && !validDate(item.Rule.After) {
				if strings.HasPrefix(item.Rule.After, "item:") {
					trigger = item.Rule.After
				}
				item.Rule = nil
			}
			item.Fields.Trigger = nil
			if key, ok := strings.CutPrefix(trigger, "item:"); ok && kind == "payment" && setupKey.MatchString(key) {
				item.Fields.Trigger = &trigger
			}
			keepPercent(&item)
			fillCurrency(&item)
			fillPeriod(&item)
			args := []any{id, item.Key, item.Group, encodeJSON(item.Fields), item.Ref, clauseOfQuote(source, item.Quote), item.Quote, encodeJSON(item.Rule), item.Party, item.Percent, encodeJSON(item.Evidence)}
			result, e := tx.ExecContext(ctx, `INSERT INTO setup_items(run_id,item_key,item_group,fields,ref,clause,quote,rule,party,percent,evidence)
   SELECT ?,?,?,?,?,?,?,?,?,?,? WHERE NOT EXISTS (SELECT 1 FROM setup_items WHERE run_id=? AND item_key=? AND ref=? AND fields=? AND rule=? AND percent=?)`,
				append(args, id, item.Key, item.Ref, encodeJSON(item.Fields), encodeJSON(item.Rule), item.Percent)...)
			if e != nil {
				return e
			}
			count, e := result.RowsAffected()
			if e != nil {
				return e
			}
			n += int(count)
		}
		return refreshSetupItems(ctx, tx, pid, id, sources)
	})
	if err != nil {
		n = 0
	}
	return
}

func quoteFound(c core.SetupClause, quote string) bool {
	quote = normalizedQuote(quote)
	return len(strings.TrimSpace(quote)) > 0 && strings.Contains(normalizedQuote(c.Heading+"\n"+c.Text), quote)
}

func addWarning(item *core.SetupItem, code, detail string) {
	w := core.SetupWarning{Code: code, Detail: detail}
	if !slices.Contains(item.Warnings, w) {
		item.Warnings = append(item.Warnings, w)
	}
}

func checkSetupItem(item *core.SetupItem, sources map[string]core.SetupClause) {
	// Everything is found again below, so that nothing stale stays. A removed
	// owner stays reported: the name is no longer in the fields.
	item.Warnings = slices.DeleteFunc(append([]core.SetupWarning{}, item.Warnings...), func(w core.SetupWarning) bool { return w.Code != "suggested_owner" })
	primary := sources[item.Ref]
	quote := item.Quote
	if !quoteFound(primary, quote) {
		addWarning(item, "quote_not_found", item.Ref)
		quote = ""
	}
	quotes := quote
	for _, e := range item.Evidence {
		if !quoteFound(sources[e.Ref], e.Quote) {
			addWarning(item, "quote_not_found", e.Ref)
			continue
		}
		quotes += "\n" + e.Quote
	}
	values := []string{valueOf(item.Fields.Amount), item.Percent}
	for _, n := range calc.Numbers(valueOf(item.Fields.Value)) {
		values = append(values, n)
	}
	for _, n := range []*int{item.Fields.DaysEffect, item.Fields.NoticeDays} {
		if n != nil {
			values = append(values, strconv.Itoa(*n))
		}
	}
	if item.Fields.Repeat != nil && item.Fields.Repeat.Mode == "monthly_day" {
		values = append(values, strconv.Itoa(item.Fields.Repeat.Day))
	}
	if item.Rule != nil {
		values = append(values, strconv.Itoa(item.Rule.N))
		if validDate(item.Rule.After) && !dateInQuotes(quotes, item.Rule.After) {
			addWarning(item, "check_number", item.Rule.After)
		}
	}
	for _, v := range values {
		if v != "" && v != "0" && !supportedNumber(quotes, v) {
			addWarning(item, "check_number", v)
		}
	}
	// Large numbers written into a title must come from the document too.
	text := quotes + "\n" + primary.Text
	for _, e := range item.Evidence {
		text += "\n" + sources[e.Ref].Text
	}
	for _, v := range calc.Numbers(valueOf(item.Fields.Title)) {
		if n, err := calc.Decimal(v); err == nil && n.Cmp(big.NewRat(100, 1)) >= 0 && !supportedNumber(text, v) {
			addWarning(item, "check_number", v)
		}
	}
	checkRule(item, quotes)
	checkTermUnit(item, quotes)
	checkWeekday(item, quotes)
	checkCurrency(item, quotes, sources)
	// A draft changes nothing until both sides have signed it.
	if (primary.Type == "amendment" || primary.Type == "change") && !primary.Signed {
		addWarning(item, "looks_unsigned", primary.Title)
	}
	for _, date := range []*string{item.Fields.Baseline, item.Fields.Due, item.Fields.DoneOn, item.Fields.InvoicedOn, item.Fields.SignedOn, item.Fields.ReviewedOn} {
		if date != nil && *date != "" && !dateInQuotes(quotes, *date) {
			addWarning(item, "check_number", *date)
		}
	}
	if reportedDone(item) {
		addWarning(item, "maybe_done", "")
	}
	owner := valueOf(item.Fields.Owner)
	if owner != "" && !strings.Contains(normalizedQuote(quotes), normalizedQuote(owner)) {
		item.Fields.Owner = ptr("")
		addWarning(item, "suggested_owner", owner)
	}
}

var (
	doneWords = regexp.MustCompile(`(?i)\b(?:handed over|delivered|submitted|completed|approved|signed|paid)\b[^.\n]{0,30}\bon\s+\d|تم\s+(?:تسليم|سداد|دفع|اعتماد|توقيع|إنجاز)`)
	paidWords = regexp.MustCompile(`(?i)\bpaid\b[^.\n]{0,30}\bon\s+\d|تم\s+(?:سداد|دفع)`)
)

// reportedDone tells whether a quote says that the thing happened while the
// item is still open. Accepting it unseen would raise a false alarm.
func reportedDone(item *core.SetupItem) bool {
	if valueOf(item.Fields.DoneOn) != "" || core.IsClosed(valueOf(item.Fields.Kind), valueOf(item.Fields.Status)) {
		return false
	}
	words := doneWords
	switch item.Group {
	case "payments":
		words = paidWords
	case "dates", "deliverables", "duties":
	default:
		return false
	}
	return slices.ContainsFunc(append([]core.SetupEvidence{{Quote: item.Quote}}, item.Evidence...), func(e core.SetupEvidence) bool { return words.MatchString(e.Quote) })
}

var calendarWords = regexp.MustCompile(`(?i)\bcalendar\s+days?\b|تقويمي`)

// clauseOfQuote is the number of the clause inside c that holds the quote. One
// indexed part of an older document can hold several clauses.
func clauseOfQuote(c core.SetupClause, quote string) string {
	want := normalizedQuote(quote)
	number, segment := c.Number, ""
	for line := range strings.SplitSeq(c.Text, "\n") {
		if n := docmeta.Clause(line); n != "" {
			if strings.Contains(normalizedQuote(segment), want) {
				return number
			}
			number, segment = n, ""
		}
		segment += line + "\n"
	}
	if strings.Contains(normalizedQuote(segment), want) {
		return number
	}
	return c.Number
}

func dateInQuotes(quotes, date string) bool {
	for line := range strings.SplitSeq(quotes, "\n") {
		if strings.Contains(calc.FoldDigits(line), date) || docmeta.ContainsDate(line, date) {
			return true
		}
	}
	return false
}

func alternative(it core.SetupItem, c core.SetupClause) core.SetupAlternative {
	return core.SetupAlternative{Ref: it.Ref, Clause: it.Clause, Title: c.Title, Quote: it.Quote, Fields: it.Fields, Rule: it.Rule, Percent: it.Percent}
}

// sameValues reports whether two items say the same. An actual or forecast date
// that only one of them has is not a difference.
func sameValues(a, b core.SetupItem) bool {
	values := func(it core.SetupItem) string {
		f := it.Fields
		list := []any{valueOf(f.Baseline), valueOf(f.Amount), valueOf(f.Value), valueOf(f.Unit), it.Percent, it.Rule}
		switch it.Group {
		case "assumptions":
			list = append(list, valueOf(f.Body))
		case "parties":
			list = append(list, textnorm.Normalize(valueOf(f.Title)), textnorm.Normalize(it.Party))
		}
		return encodeJSON(list)
	}
	differ := func(x, y *string) bool { return valueOf(x) != "" && valueOf(y) != "" && *x != *y }
	return values(a) == values(b) && !differ(a.Fields.Due, b.Fields.Due) && !differ(a.Fields.DoneOn, b.Fields.DoneOn)
}

func describeValue(it core.SetupItem) string {
	if it.Percent != "" {
		return it.Percent + "%"
	}
	for _, v := range []string{valueOf(it.Fields.Value), valueOf(it.Fields.Amount), valueOf(it.Fields.Baseline), valueOf(it.Fields.Due)} {
		if v == "" {
			continue
		}
		if unit := valueOf(it.Fields.Unit); unit != "" && v == valueOf(it.Fields.Value) {
			if unit == "%" {
				return v + unit
			}
			return v + " " + unit
		}
		return v
	}
	return it.Quote
}

func contractual(c core.SetupClause) bool { return c.Type == "contract" || c.Type == "amendment" }

// reports are documents that say what happened. They never change a term.
func reports(c core.SetupClause) bool {
	return slices.Contains([]string{"minutes", "correspondence", "report", "schedule", "payment"}, c.Type)
}

func doubtful(it core.SetupItem) bool {
	return slices.ContainsFunc(it.Warnings, func(w core.SetupWarning) bool { return w.Code == "quote_not_found" || w.Code == "check_number" })
}

var doneStatus = map[string]string{"milestone": "done", "obligation": "met", "payment": "paid", "deliverable": "approved"}

// addActuals copies what a report says happened onto the contract item, and
// flags the item when the report gives a different value.
func addActuals(win, report *core.SetupItem, c core.SetupClause) {
	w, r := &win.Fields, report.Fields
	take := func(dst **string, src *string) bool {
		if valueOf(*dst) != "" || valueOf(src) == "" {
			return false
		}
		*dst = ptr(*src)
		return true
	}
	used := false
	if !doubtful(*report) {
		if status := doneStatus[valueOf(w.Kind)]; status != "" && take(&w.DoneOn, r.DoneOn) {
			w.Status, used = &status, true
		}
		if take(&w.Due, r.Due) {
			used = true
		}
		if take(&w.InvoicedOn, r.InvoicedOn) {
			used = true
		}
		if win.Rule == nil && valueOf(w.Baseline) == "" && report.Rule != nil && validDate(report.Rule.After) {
			rule := *report.Rule
			win.Rule, used = &rule, true
		}
	}
	if used {
		// The quotes go with the values, so that the checks still find them.
		for _, evidence := range append([]core.SetupEvidence{{Ref: report.Ref, Quote: report.Quote}}, report.Evidence...) {
			if len(win.Evidence) < 8 && !slices.Contains(win.Evidence, evidence) {
				win.Evidence = append(win.Evidence, evidence)
			}
		}
	}
	differ := func(x, y *string) bool { return valueOf(x) != "" && valueOf(y) != "" && *x != *y }
	if differ(w.Amount, r.Amount) || differ(w.Value, r.Value) || differ(w.DoneOn, r.DoneOn) || differ(w.Baseline, r.Baseline) ||
		win.Percent != "" && report.Percent != "" && win.Percent != report.Percent ||
		win.Group == "assumptions" && valueOf(w.Body) != valueOf(r.Body) || doubtful(*report) {
		addWarning(win, "other_source_differs", c.Title+": "+report.Quote)
		win.Alternatives = append(win.Alternatives, alternative(*report, c))
	}
}

// resolveSetupGroups settles the items that share a key. It returns the item
// that stands for each key, and the reported dates that must match it.
func resolveSetupGroups(items []core.SetupItem, sources map[string]core.SetupClause) (map[string]int, map[int][]int) {
	groups := map[string][]int{}
	winner := map[string]int{}
	supplements := map[int][]int{}
	for i := range items {
		it := &items[i]
		if it.Decision == "rejected" {
			continue
		}
		if it.Decision == "pending" {
			checkSetupItem(it, sources)
			it.State, it.ChangedBy = "ready", ""
			it.Alternatives = []core.SetupAlternative{}
		}
		groups[groupKey(*it)] = append(groups[groupKey(*it)], i)
	}
	for _, all := range groups {
		var rows, told []int
		for _, i := range all {
			if reports(sources[items[i].Ref]) && !settled(items[i]) {
				told = append(told, i)
			} else {
				rows = append(rows, i)
			}
		}
		if len(rows) == 0 {
			rows, told = told, nil
			for _, i := range rows {
				// Money or a value that only a report gives is not a contract term.
				if it := &items[i]; it.Decision == "pending" && reports(sources[it.Ref]) && (it.Group == "terms" || it.Group == "payments") {
					addWarning(it, "not_in_contract", sources[it.Ref].Title)
				}
			}
		}
		// A signed later amendment changes the contract. The signature date of
		// the contract itself is never changed by one.
		newer := func(i, j int) bool {
			a, b := sources[items[i].Ref], sources[items[j].Ref]
			return items[i].Key != "signature" && b.Type == "amendment" && b.Signed && b.DocDate != "" && contractual(a) && !doubtful(items[j]) &&
				(a.DocDate == "" && a.Type == "contract" || a.DocDate != "" && b.DocDate > a.DocDate)
		}
		// An accepted item whose term was replaced later no longer speaks.
		old := func(i int) bool { return settled(items[i]) && items[i].State == "superseded" }
		best := rows[0]
		for _, i := range rows[1:] {
			if old(best) && !old(i) || !old(i) && (settled(items[i]) || !settled(items[best]) && newer(best, i)) {
				best = i
			}
		}
		latest := items[best]
		conflict := false
		for _, i := range rows {
			if i == best {
				continue
			}
			other := &items[i]
			if other.Decision != "pending" {
				continue
			}
			c := sources[other.Ref]
			same := sameValues(*other, latest)
			replaced := newer(i, best)
			switch {
			case same || replaced:
				other.State = "superseded"
				if replaced && !same {
					items[best].ChangedBy = "changed by " + sources[latest.Ref].Title + ", was " + describeValue(*other)
				}
			case settled(latest):
				// A value that differs from the accepted one stays on screen;
				// refreshSetupItems marks it as a change of that record.
				if newer(best, i) {
					other.ChangedBy = "changed by " + c.Title + ", was " + describeValue(latest)
				}
			default:
				conflict = true
			}
			if !same {
				items[best].Alternatives = append(items[best].Alternatives, alternative(*other, c))
			}
		}
		if conflict {
			for _, i := range rows {
				it := &items[i]
				if it.Decision != "pending" || it.State == "superseded" {
					continue
				}
				it.State = "conflict"
				addWarning(it, "conflict", it.Key)
				it.Alternatives = []core.SetupAlternative{}
				for _, j := range rows {
					if j != i && items[j].State != "superseded" {
						it.Alternatives = append(it.Alternatives, alternative(items[j], sources[items[j].Ref]))
					}
				}
			}
		} else {
			for _, i := range all {
				winner[items[i].Key] = best
			}
		}
		for _, i := range told {
			if items[i].Decision != "pending" {
				continue
			}
			items[i].State = "superseded"
			if !conflict && items[best].Decision == "pending" {
				addActuals(&items[best], &items[i], sources[items[i].Ref])
				supplements[best] = append(supplements[best], i)
			}
		}
	}
	return winner, supplements
}

func refreshSetupItems(ctx context.Context, tx *sql.Tx, pid, id int64, sources map[string]core.SetupClause) error {
	items, err := setupRows(ctx, tx, id)
	if err != nil {
		return err
	}
	p, err := scanProject(tx.QueryRowContext(ctx, "SELECT "+projectCols+" FROM projects WHERE id=?", pid))
	if err != nil {
		return err
	}
	run, err := setupStatus(ctx, tx, pid, id)
	if err != nil {
		return err
	}
	for i := range items {
		if items[i].Decision == "pending" {
			items[i].RecordID = 0
		}
	}
	changed, maybe, err := markRecorded(ctx, tx, pid, id, items, sources)
	if err != nil {
		return err
	}
	byKey, told := resolveSetupGroups(items, sources)
	marks := make([]int, len(items))
	var visit func(int) error
	visit = func(i int) error {
		it := &items[i]
		if marks[i] == 2 || it.State == "superseded" || it.Decision == "rejected" {
			return nil
		}
		if marks[i] == 1 {
			return invalid("setup date rules form a circle")
		}
		marks[i] = 1
		if settled(*it) {
			if r, e := getRecord(ctx, tx, pid, it.RecordID); e == nil {
				it.Fields.DoneOn = ptr(r.DoneOn)
				it.ComputedDate = firstDate(r.DoneOn, r.Baseline, r.Due)
			} else if e != core.ErrNotFound {
				return e
			}
			marks[i] = 2
			return nil
		}
		it.ComputedDate, it.Calculation, it.WaitingFor = "", "", ""
		fixed := firstDate(valueOf(it.Fields.Baseline), valueOf(it.Fields.Due), valueOf(it.Fields.DoneOn))
		forcedConflict := it.State == "conflict"
		state := "ready"
		if it.Key == "signature" && run.LooksUnsigned && !sources[it.Ref].Signed {
			it.Fields.DoneOn, it.Fields.Baseline, it.Fields.Due, it.Fields.Status = nil, nil, nil, nil
			fixed = ""
			state, it.WaitingFor = "waiting", "Signed contract"
			addWarning(it, "looks_unsigned", "")
		}
		if it.Rule == nil && fixed != "" {
			state, it.ComputedDate = "computed", fixed
		}
		if it.Rule == nil && fixed == "" && dateKind(valueOf(it.Fields.Kind)) && state == "ready" {
			state = "no_date"
		}
		if it.Rule != nil {
			rule := it.Rule
			base, actual := rule.After, validDate(rule.After)
			waiting := strings.TrimPrefix(rule.After, "event:")
			if key, ok := strings.CutPrefix(rule.After, "item:"); ok {
				base, waiting = "", key
				if j, ok := byKey[key]; ok {
					if err := visit(j); err != nil {
						return err
					}
					parent := items[j]
					base = firstDate(valueOf(parent.Fields.DoneOn), parent.ComputedDate)
					actual = valueOf(parent.Fields.DoneOn) != ""
					waiting = firstDate(parent.WaitingFor, valueOf(parent.Fields.Title))
				} else {
					waiting = strings.ReplaceAll(key, "_", " ")
				}
			} else if !actual {
				base = ""
			}
			if base == "" {
				state, it.WaitingFor = "waiting", waiting
			} else {
				calcDate, e := ruleDate(rule, base, calendar(p))
				if e != nil {
					return e
				}
				state, it.ComputedDate = "computed", calcDate
				if !actual {
					state, it.WaitingFor = "provisional", waiting
				}
				it.Calculation = fmt.Sprintf("%s %s %d %s = %s", base, map[string]string{"before": "−", "after": "+"}[rule.Dir], rule.N, rule.Unit, calcDate)
				if rule.Unit == "business" && len(p.Holidays) == 0 {
					it.Calculation += " (holidays not counted)"
				}
				// "Days" that the text does not qualify are calendar days; say so.
				if rule.Unit == "calendar" && !calendarWords.MatchString(it.Quote) {
					it.Calculation += " (assumed calendar days)"
				}
				// Only a stated contract date can contradict the rule; a
				// forecast that differs from it is normal.
				if stated := valueOf(it.Fields.Baseline); stated != "" && stated != calcDate && valueOf(it.Fields.DoneOn) == "" {
					addWarning(it, "conflict", stated+" / "+calcDate)
					state = "conflict"
				}
			}
		}
		if it.Rule == nil && it.Fields.Repeat != nil && fixed == "" {
			first, e := firstRepeat(clock.Today(), it.Fields.Repeat)
			if e != nil {
				return e
			}
			if first == "" {
				// A weekly duty has no day to count from until somebody gives one.
				state = "no_date"
				addWarning(it, "needs_first_date", "")
			} else {
				state, it.ComputedDate, it.Calculation = "computed", first, clock.Today()+" → "+first
			}
		}
		if trigger, ok := strings.CutPrefix(valueOf(it.Fields.Trigger), "item:"); ok && it.Rule == nil && fixed == "" {
			state, it.WaitingFor = "waiting", strings.ReplaceAll(trigger, "_", " ")
			if j, found := byKey[trigger]; found {
				it.WaitingFor = firstDate(valueOf(items[j].Fields.Title), it.WaitingFor)
			}
		}
		// A date reported elsewhere that the contract rule does not give.
		for _, j := range told[i] {
			if reported := valueOf(items[j].Fields.Baseline); reported != "" && it.ComputedDate != "" && reported != it.ComputedDate {
				addWarning(it, "other_source_differs", sources[items[j].Ref].Title+": "+items[j].Quote)
			}
		}
		if forcedConflict {
			state = "conflict"
		}
		it.State = state
		marks[i] = 2
		return nil
	}
	for i := range items {
		if err := visit(i); err != nil {
			return err
		}
	}
	checkSetupPayments(items, byKey)
	if err := markChanges(ctx, tx, pid, items, changed, maybe); err != nil {
		return err
	}
	for _, it := range items {
		if it.Decision != "pending" {
			continue
		}
		_, err = tx.ExecContext(ctx, `UPDATE setup_items SET fields=?,rule=?,evidence=?,state=?,warnings=?,computed_date=?,calculation=?,waiting_for=?,changed_by=?,alternatives=?,record_id=? WHERE id=?`,
			encodeJSON(it.Fields), encodeJSON(it.Rule), encodeJSON(it.Evidence), it.State, encodeJSON(it.Warnings), it.ComputedDate, it.Calculation, it.WaitingFor, it.ChangedBy, encodeJSON(it.Alternatives), it.RecordID, it.ID)
		if err != nil {
			return err
		}
	}
	return nil
}

func checkSetupPayments(items []core.SetupItem, byKey map[string]int) {
	var paymentIndexes []int
	var price *big.Rat
	var currency string
	amounts := map[string]*big.Rat{}
	pct := new(big.Rat)
	percentages := 0
	for _, i := range byKey {
		it := items[i]
		if it.Group == "terms" && valueOf(it.Fields.TermKey) == "price" {
			price, _ = calc.Decimal(firstDate(valueOf(it.Fields.Amount), valueOf(it.Fields.Value)))
			currency = valueOf(it.Fields.Currency)
		}
		if it.Group != "payments" {
			continue
		}
		paymentIndexes = append(paymentIndexes, i)
		if n, e := calc.Decimal(it.Percent); e == nil {
			pct.Add(pct, n)
			percentages++
		}
		if n, e := calc.Decimal(valueOf(it.Fields.Amount)); e == nil {
			curr := valueOf(it.Fields.Currency)
			if amounts[curr] == nil {
				amounts[curr] = new(big.Rat)
			}
			amounts[curr].Add(amounts[curr], n)
		}
	}
	for _, i := range paymentIndexes {
		it := &items[i]
		if percentages > 0 && (pct.Cmp(big.NewRat(100, 1)) != 0 || percentages != len(paymentIndexes)) {
			addWarning(it, "payment_percent_difference", calc.DecimalText(new(big.Rat).Sub(pct, big.NewRat(100, 1))))
		}
		if price != nil && len(amounts) > 0 {
			total := new(big.Rat)
			if amounts[currency] != nil {
				total.Set(amounts[currency])
			}
			if currency != "" && amounts[""] != nil {
				total.Add(total, amounts[""])
			}
			if total.Cmp(price) != 0 {
				addWarning(it, "payment_amount_difference", calc.DecimalText(total.Sub(total, price))+" "+currency)
			}
		}
	}
}

func firstRepeat(today string, repeat *core.Repeat) (string, error) {
	day, err := time.Parse(time.DateOnly, today)
	if err != nil {
		return "", err
	}
	for offset := 0; offset < 2; offset++ {
		first := day.AddDate(0, 0, 1-day.Day()).AddDate(0, offset, 0)
		last := first.AddDate(0, 1, -1)
		var next time.Time
		switch repeat.Mode {
		case "monthly_day":
			next = first.AddDate(0, 0, min(repeat.Day, last.Day())-1)
		case "monthly_last_weekday":
			next = last.AddDate(0, 0, -(int(last.Weekday())-repeat.Weekday+7)%7)
		default:
			return "", nil
		}
		if !next.Before(day) {
			return next.Format(time.DateOnly), nil
		}
	}
	return "", nil
}

// markChanges points each pending item that differs from a record at it, so
// that accepting it changes that record instead of adding a second one.
func markChanges(ctx context.Context, tx *sql.Tx, pid int64, items []core.SetupItem, changed, maybe map[int64]core.Record) error {
	rows, err := tx.QueryContext(ctx, "SELECT "+recordCols+" FROM records WHERE project_id=? ORDER BY id", pid)
	records, err := collect(rows, err, scanRecord)
	if err != nil {
		return err
	}
	byID, terms := map[int64]core.Record{}, map[string]core.Record{}
	for _, r := range records {
		byID[r.ID] = r
		if key := knownTerm(r.TermKey); r.Kind == "term" && r.Status == "active" && key != "" && terms["term:"+key].ID == 0 {
			terms["term:"+key] = r
		}
	}
	partners := map[string]core.Record{}
	for _, it := range items {
		if settled(it) && it.State != "superseded" {
			if r, ok := byID[it.RecordID]; ok {
				partners[groupKey(it)] = r
			}
		}
	}
	for i := range items {
		it := &items[i]
		if it.Decision != "pending" || it.State == "superseded" {
			continue
		}
		key := groupKey(*it)
		target, partner := partners[key]
		if !partner {
			if target = terms[key]; target.ID == 0 {
				target = changed[it.ID]
			}
		}
		switch {
		case target.ID == 0:
			if r := maybe[it.ID]; r.ID != 0 {
				addWarning(it, "maybe_recorded", r.Title)
			}
		case differs(target, *it):
			it.RecordID = target.ID
			addWarning(it, "differs_from_record", wasValue(target))
		case !partner:
			it.Decision, it.RecordID = recordedDecision, target.ID
			if _, err := tx.ExecContext(ctx, "UPDATE setup_items SET decision=?,record_id=? WHERE id=?", recordedDecision, target.ID, it.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// applyChange writes an accepted differing item into the record it changes. A
// term is replaced by a new record, so the old value stays readable.
func applyChange(ctx context.Context, tx *sql.Tx, run int64, it core.SetupItem, old core.Record, patch core.RecordPatch) (core.Record, error) {
	source := fmt.Sprintf("setup:%d", run)
	note := firstDate(it.ChangedBy, "changed by "+valueOf(patch.BaselineSource)+", was "+wasValue(old))
	if old.Kind == "term" {
		superseded := old
		superseded.Status, superseded.UpdatedAt = "superseded", now()
		superseded.ClosedAt = superseded.UpdatedAt
		if _, err := saveWithHistory(ctx, tx, old, superseded, source); err != nil {
			return core.Record{}, err
		}
		patch.BaselineSource = nil
		patch.Body = ptr(strings.TrimSpace(valueOf(patch.Body) + "\nReplaces r:" + strconv.FormatInt(old.ID, 10) + ": " + note))
		r, err := patchRecord(core.Record{ProjectID: old.ProjectID}, patch)
		if err != nil {
			return core.Record{}, err
		}
		return saveWithHistory(ctx, tx, core.Record{}, r, source)
	}
	sources := slices.Clone(old.Sources)
	for _, s := range valueOf(patch.Sources) {
		if !slices.ContainsFunc(sources, func(o core.Source) bool { return o.Ref == s.Ref }) {
			sources = append(sources, s)
		}
	}
	update := core.RecordPatch{Sources: &sources, Body: ptr(strings.TrimSpace(old.Body + "\n" + note)),
		Amount: nonEmpty(patch.Amount), Currency: nonEmpty(patch.Currency), Value: nonEmpty(patch.Value), Unit: nonEmpty(patch.Unit),
		Baseline: ptr(firstDate(valueOf(patch.Baseline), old.Baseline)), Extra: patch.Extra}
	if it.Rule != nil {
		if _, linked := recordRef(it.Rule.After); linked || validDate(it.Rule.After) {
			update.DateRule = it.Rule
		}
	}
	r, err := patchRecord(old, update)
	if err != nil {
		return core.Record{}, err
	}
	if r.Baseline != old.Baseline {
		r.BaselineSource = it.Ref
	}
	plan, err := planDates(ctx, tx, old, r, update)
	if err != nil {
		return core.Record{}, err
	}
	return applyPlan(ctx, tx, plan, old.ID, source)
}

func nonEmpty(s *string) *string {
	if valueOf(s) == "" {
		return nil
	}
	return s
}

// eventMilestone returns the milestone for a named event, creating it undated.
func eventMilestone(ctx context.Context, tx *sql.Tx, pid, run int64, name, clause string, sources []core.Source) (int64, error) {
	name = strings.TrimSpace(name)
	rows, err := tx.QueryContext(ctx, "SELECT "+recordCols+" FROM records WHERE project_id=? AND kind='milestone' ORDER BY id", pid)
	records, err := collect(rows, err, scanRecord)
	if err != nil {
		return 0, err
	}
	for _, r := range records {
		if textnorm.Normalize(r.Title) == textnorm.Normalize(name) {
			return r.ID, nil
		}
	}
	r, err := patchRecord(core.Record{ProjectID: pid}, core.RecordPatch{Kind: ptr("milestone"), Title: &name, Clause: &clause, Sources: &sources,
		Body: ptr("Event named by the contract. Enter the day it happens.")})
	if err != nil {
		return 0, err
	}
	r, err = saveWithHistory(ctx, tx, core.Record{}, r, fmt.Sprintf("setup:%d", run))
	return r.ID, err
}

func mergeSetupPatch(dst *core.RecordPatch, patch core.RecordPatch) error {
	// JSON overlay has the same omitted-field semantics as the public PATCH type.
	return json.Unmarshal([]byte(encodeJSON(patch)), dst)
}

func (d *DB) DecideSetup(ctx context.Context, pid, id int64, decision core.SetupDecision) (out []core.SetupItem, err error) {
	err = d.write(ctx, func(tx *sql.Tx) error {
		run, err := setupStatus(ctx, tx, pid, id)
		if err != nil {
			return err
		}
		if run.State == "running" {
			return fmt.Errorf("%w: wait for setup to finish before reviewing", core.ErrConflict)
		}
		p, err := scanProject(tx.QueryRowContext(ctx, "SELECT "+projectCols+" FROM projects WHERE id=?", pid))
		if err != nil {
			return err
		}
		if party := strings.TrimSpace(decision.OurParty); party != "" {
			p.OurParty = party
			if _, err = tx.ExecContext(ctx, "UPDATE projects SET our_party=?,updated_at=? WHERE id=?", party, now(), pid); err != nil {
				return err
			}
		}
		if p.OurParty == "" {
			return invalid("choose which party we are before reviewing setup")
		}
		if decision.Action == "party" {
			out, err = setupRows(ctx, tx, id)
			return err
		}
		if !slices.Contains([]string{"accept", "edit", "reject", "accept_all"}, decision.Action) {
			return invalid("unknown setup decision")
		}
		items, err := setupRows(ctx, tx, id)
		if err != nil {
			return err
		}
		clauses, err := setupSources(ctx, tx, id)
		if err != nil {
			return err
		}
		ids, done := map[string]int64{}, map[string]int64{}
		selected := []int{}
		for i, it := range items {
			if settled(it) && it.State != "superseded" {
				ids[it.Key], done[groupKey(it)] = it.RecordID, it.RecordID
			}
			if decision.Action == "accept_all" && it.Decision == "pending" && it.State != "superseded" && len(it.Warnings) == 0 || decision.Action != "accept_all" && it.ID == decision.ItemID {
				selected = append(selected, i)
			}
		}
		if len(selected) == 0 && decision.Action != "accept_all" {
			return core.ErrNotFound
		}
		type link struct {
			item  int
			patch core.RecordPatch
		}
		var links []link
		for _, i := range selected {
			it := &items[i]
			if it.Decision != "pending" || it.State == "superseded" && decision.Action != "reject" {
				return fmt.Errorf("%w: this item was already decided or superseded", core.ErrConflict)
			}
			if decision.Action == "reject" {
				if _, err = tx.ExecContext(ctx, "UPDATE setup_items SET decision='rejected' WHERE id=?", it.ID); err != nil {
					return err
				}
				continue
			}
			// A row that changes a record is the one way past an accepted value.
			if done[groupKey(*it)] != 0 && done[groupKey(*it)] != it.RecordID {
				return fmt.Errorf("%w: a value for this item is already accepted", core.ErrConflict)
			}
			patch := it.Fields
			if decision.Action == "edit" {
				if err = mergeSetupPatch(&patch, decision.Fields); err != nil {
					return err
				}
				if valueOf(patch.Kind) != setupKinds[it.Group] {
					return invalid("a setup edit cannot change the record kind")
				}
				if decision.Party != nil {
					it.Party = *decision.Party
				}
				if decision.Fields.DateRule != nil {
					it.Rule = decision.Fields.DateRule
				} else if decision.Fields.Baseline != nil {
					// A contract date the user typed is not overwritten by the rule
					// later. A forecast leaves the rule and the contract date alone.
					it.Rule = nil
				}
			}
			if valueOf(patch.Owner) != "" && decision.Fields.Owner == nil {
				evidence := it.Quote
				for _, e := range it.Evidence {
					if quoteFound(clauses[e.Ref], e.Quote) {
						evidence += "\n" + e.Quote
					}
				}
				if !quoteFound(clauses[it.Ref], it.Quote) || !strings.Contains(normalizedQuote(evidence), normalizedQuote(*patch.Owner)) {
					patch.Owner = ptr("")
				}
			}
			if it.Group == "parties" || it.Group == "duties" {
				// An unrecognised name stays unknown rather than becoming "them".
				name := it.Party
				if name == "" && patch.Owner != nil {
					name = partyOf(items, *patch.Owner)
				}
				side, party := "", textnorm.Normalize(name)
				switch {
				case party == "":
				case party == textnorm.Normalize(p.OurParty):
					side = "us"
				case docmeta.Score(name, []string{"either", "both", "كل", "الطرفين", "الطرفان"}) > 0:
					side = "other"
				case slices.ContainsFunc(items, func(o core.SetupItem) bool { return o.Group == "parties" && textnorm.Normalize(o.Party) == party }):
					side = "them"
				}
				if decision.Action != "edit" || decision.Fields.Side == nil {
					patch.Side = &side
				}
			}
			if patch.Baseline == nil && it.ComputedDate != "" && (it.Rule != nil || it.Fields.Repeat != nil) {
				patch.Baseline = ptr(it.ComputedDate)
			}
			if it.State == "waiting" && it.Rule != nil && decision.Fields.Baseline == nil {
				patch.Baseline = nil
			}
			patch.Clause = ptr(it.Clause)
			primary := clauses[it.Ref]
			sources := []core.Source{{Ref: it.Ref, DocTitle: primary.Title, Locator: it.Clause}}
			body := valueOf(patch.Body)
			appendBody := func(s string) { body = strings.TrimSpace(body + "\n" + s) }
			if it.ChangedBy != "" {
				appendBody(it.ChangedBy)
			}
			if it.Calculation != "" {
				appendBody(it.Calculation)
			}
			if it.WaitingFor != "" {
				appendBody("Waiting for: " + it.WaitingFor)
			}
			for _, alt := range it.Alternatives {
				appendBody(fmt.Sprintf("%s, %s: %s", alt.Title, alt.Clause, alt.Quote))
				sources = append(sources, core.Source{Ref: alt.Ref, DocTitle: alt.Title, Locator: alt.Clause})
			}
			for _, e := range it.Evidence {
				c := clauses[e.Ref]
				sources = append(sources, core.Source{Ref: e.Ref, DocTitle: c.Title, Locator: clauseOfQuote(c, e.Quote)})
			}
			if it.ChangedBy != "" {
				patch.BaselineSource = ptr(it.Ref)
			}
			patch.Body, patch.Sources = &body, &sources
			patch.DateRule = nil
			// An event the contract names but no item dates needs a record, so
			// that the user has somewhere to enter the day it happens.
			if valueOf(patch.Kind) == "milestone" && it.Rule != nil {
				name, event := strings.CutPrefix(it.Rule.After, "event:")
				if key, ok := strings.CutPrefix(it.Rule.After, "item:"); ok && !slices.ContainsFunc(items, func(o core.SetupItem) bool { return o.Key == key }) {
					name, event = strings.ReplaceAll(key, "_", " "), true
				}
				if event {
					eventID, err := eventMilestone(ctx, tx, pid, id, name, it.Clause, sources[:1])
					if err != nil {
						return err
					}
					rule := *it.Rule
					rule.After = fmt.Sprintf("r:%d", eventID)
					it.Rule = &rule
				}
			}
			trigger := valueOf(patch.Trigger)
			if strings.HasPrefix(trigger, "item:") {
				patch.Trigger = nil
			}
			var r core.Record
			if it.RecordID != 0 {
				old, err := getRecord(ctx, tx, pid, it.RecordID)
				if err != nil {
					return err
				}
				patch.BaselineSource = ptr(it.Ref)
				if r, err = applyChange(ctx, tx, id, *it, old, patch); err != nil {
					return err
				}
				// The items that stood for the old value no longer speak for it.
				if _, err = tx.ExecContext(ctx, "UPDATE setup_items SET state='superseded' WHERE run_id=? AND record_id=? AND decision IN ('accepted',?)", id, old.ID, recordedDecision); err != nil {
					return err
				}
			} else {
				if r, err = patchRecord(core.Record{ProjectID: pid}, patch); err != nil {
					return err
				}
				if err = baselineChange(ctx, tx, core.Record{}, &r, patch); err != nil {
					return err
				}
				// Setup never turns a reported forecast into a contract date.
				if patch.Baseline == nil {
					r.Baseline = ""
				}
				if r, err = saveWithHistory(ctx, tx, core.Record{}, r, fmt.Sprintf("setup:%d", id)); err != nil {
					return err
				}
			}
			it.RecordID, it.Decision = r.ID, "accepted"
			for _, o := range items {
				if groupKey(o) == groupKey(*it) {
					ids[o.Key] = r.ID
				}
			}
			done[groupKey(*it)] = r.ID
			if trigger != "" {
				patch.Trigger = &trigger
			}
			links = append(links, link{i, patch})
			if _, err = tx.ExecContext(ctx, "UPDATE setup_items SET decision='accepted',record_id=?,fields=?,rule=?,party=? WHERE id=?", r.ID, encodeJSON(it.Fields), encodeJSON(it.Rule), it.Party, it.ID); err != nil {
				return err
			}
			for _, o := range items {
				if o.ID != it.ID && o.Decision == "pending" && o.State == "conflict" && groupKey(o) == groupKey(*it) {
					if _, err = tx.ExecContext(ctx, "UPDATE setup_items SET decision='rejected' WHERE id=? AND decision='pending'", o.ID); err != nil {
						return err
					}
				}
			}
		}
		fresh := len(links)
		for i, it := range items {
			if it.Decision != "accepted" || it.RecordID == 0 || slices.ContainsFunc(links, func(l link) bool { return l.item == i }) {
				continue
			}
			links = append(links, link{i, it.Fields})
		}
		for n, entry := range links {
			it := items[entry.item]
			old, err := getRecord(ctx, tx, pid, it.RecordID)
			if err == core.ErrNotFound {
				continue
			}
			if err != nil {
				return err
			}
			updated := old
			update := core.RecordPatch{}
			// A record accepted earlier only has its waiting link completed; what
			// the user changed since is left alone.
			if n < fresh && old.DateRule == nil && it.Rule != nil || old.DateRule != nil && strings.HasPrefix(old.DateRule.After, fmt.Sprintf("event:setup-%d:", id)) {
				if it.Rule != nil {
					rule := *it.Rule
					if key, ok := strings.CutPrefix(rule.After, "item:"); ok {
						rule.After = fmt.Sprintf("event:setup-%d:%s", id, key)
						if ids[key] != 0 {
							rule.After = fmt.Sprintf("r:%d", ids[key])
						}
					}
					if rule.After != "" && rule.Unit != "" && (old.DateRule == nil || *old.DateRule != rule) {
						updated.DateRule = &rule
						update.DateRule = &rule
					}
				}
			}
			if old.Trigger == "" {
				trigger := valueOf(entry.patch.Trigger)
				if key, ok := strings.CutPrefix(trigger, "item:"); ok {
					trigger = ""
					if target, err := getRecord(ctx, tx, pid, ids[key]); err == nil && (target.Kind == "milestone" || target.Kind == "deliverable") {
						trigger = fmt.Sprintf("r:%d", ids[key])
					}
				}
				updated.Trigger = trigger
			}
			if updated.Trigger == old.Trigger && updated.DateRule == old.DateRule {
				continue
			}
			if old.Baseline != "" {
				// Installing a rule never moves a contract date that is already set.
				update.Baseline = ptr(old.Baseline)
			}
			if old.Due != "" {
				update.Due = ptr(old.Due) // a reported forecast stays
			}
			plan, err := planDates(ctx, tx, old, updated, update)
			if err != nil {
				return err
			}
			if _, err = applyPlan(ctx, tx, plan, old.ID, fmt.Sprintf("setup:%d", id)); err != nil {
				return err
			}
		}
		if err = refreshSetupItems(ctx, tx, pid, id, clauses); err != nil {
			return err
		}
		out, err = setupRows(ctx, tx, id)
		return err
	})
	return
}

// partyOf returns the party of a person whom the setup also lists under the
// parties, or "" when the name is unknown or stands for more than one party.
func partyOf(items []core.SetupItem, person string) string {
	person = textnorm.Normalize(person)
	if person == "" {
		return ""
	}
	found := ""
	for _, it := range items {
		if it.Group != "parties" || it.Party == "" || !strings.Contains(" "+textnorm.Normalize(valueOf(it.Fields.Title))+" ", person) {
			continue
		}
		if found != "" && textnorm.Normalize(found) != textnorm.Normalize(it.Party) {
			return ""
		}
		found = it.Party
	}
	return found
}
