package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"projectmanager/internal/calc"
	"projectmanager/internal/core"
	"projectmanager/internal/docmeta"
	"projectmanager/internal/textnorm"
)

type calcInput struct {
	Value    string `json:"value"`
	Ref      string `json:"ref"`
	Question bool   `json:"question"`
	Step     int    `json:"step"` // the result of an earlier step of this call
}

type calcStep struct {
	Op     string      `json:"op"`
	Unit   string      `json:"unit"`
	Inputs []calcInput `json:"inputs"`
	Refs   []string    `json:"refs"`
	Label  string      `json:"label"`
}

const maxCalcSteps = 12

type calcOutcome struct {
	Step     int    `json:"step,omitempty"`
	Ref      string `json:"ref,omitempty"`
	Result   string `json:"result,omitempty"`
	Evidence string `json:"evidence,omitempty"`
	Error    string `json:"error,omitempty"`
}

func (s *server) listDocs(ctx context.Context, pid int64, a args) (string, error) {
	types := a.Types
	if a.Type != "" {
		types = append(types, a.Type)
	}
	limit := a.Limit
	if limit <= 0 {
		limit = 100
	}
	limit = min(100, limit)
	if a.After < 0 {
		return "", fmt.Errorf("%w: after must be nonnegative", core.ErrInvalid)
	}
	docs, err := s.Store.ListDocumentLines(ctx, pid, types, a.Filter, a.Pattern, a.After, limit+1)
	if err != nil {
		return "", err
	}
	lines := []string{}
	logs := []core.Retrieval{}
	var cursor int64
	for _, d := range docs[:min(limit, len(docs))] {
		title := clip(d.Title, 100)
		line := strings.Join([]string{d.Ref, title, d.Date, d.Text}, " | ")
		lines = append(lines, line)
		if utf8.RuneCountInString(marshal(map[string]any{"documents": lines, "next_after": d.DocumentID})) > 12000 {
			lines = lines[:len(lines)-1]
			break
		}
		cursor = d.DocumentID
		logs = append(logs, core.Retrieval{ProjectID: pid, Ref: d.Ref, Text: "Listed document: " + title + " | " + d.Date + "\n" + d.Text})
	}
	if len(lines) == len(docs) {
		cursor = 0
	}
	return marshal(map[string]any{"documents": lines, "next_after": cursor}), s.log(ctx, logs)
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func canonicalRef(ref string) string { return strings.Trim(strings.TrimSpace(ref), "[]") }

func containsValue(text, value string) bool {
	if _, err := time.Parse(time.DateOnly, value); err == nil {
		if strings.Contains(" "+textnorm.Normalize(text)+" ", " "+textnorm.Normalize(value)+" ") {
			return true
		}
		for line := range strings.SplitSeq(text, "\n") {
			if docmeta.ContainsDate(line, value) {
				return true
			}
		}
		return false
	}
	// "3.68 million" is not 3.68, and "(200,000)" is not 200,000.
	return calc.Plain(text, value)
}

// unitStated reports whether the cited text counts the offset in this unit.
// With no unit given, calendar days are used unless the text says otherwise.
func unitStated(text, offset, unit string) bool {
	want := unit
	if want == "" || want == "calendar" {
		want = "day"
	}
	units := calc.Units(text, offset)
	if len(units) > 0 {
		return slices.Contains(units, want)
	}
	if want == "day" && strings.Contains(text, "days_between") || want == "week" && strings.Contains(text, "full_weeks_between") {
		return true
	}
	return unit == "" || calc.NamesUnit(text, want)
}

var currencies = regexp.MustCompile(`(?i)\b(EGP|USD|SAR|AED|EUR|GBP|KWD|QAR|BHD|OMR|JOD|LE)\b|جنيه|ريال|دولار|درهم|دينار|يورو|[$€£]`)

// labeledValue returns the one number written after label, and its currency
// when the same line names one.
func labeledValue(text, label string) (result, currency string, ok bool) {
	label = textnorm.Normalize(label)
	if label == "" {
		return "", "", false
	}
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		var tail string
		if before, after, found := strings.Cut(line, ":"); found && textnorm.Normalize(before) == label {
			tail = after
		} else {
			// Accept "Amount EGP 100" as well as "Amount: EGP 100".
			tokens := textnorm.Tokens(line)
			words := strings.Fields(label)
			if len(tokens) <= len(words) {
				continue
			}
			match := true
			for i, word := range words {
				match = match && tokens[i].Text == word
			}
			if !match {
				continue
			}
			tail = string([]rune(line)[tokens[len(words)-1].End:])
		}
		ns := calc.Values(tail)
		amount := strings.TrimSpace(tail)
		if len(ns) != 1 || result != "" || ns[0].Scale != nil || ns[0].Bracketed || ns[0].Malformed ||
			strings.HasPrefix(amount, "(") && strings.HasSuffix(amount, ")") {
			return "", "", false
		}
		parsed, err := calc.Decimal(ns[0].Text)
		if err != nil {
			return "", "", false
		}
		result = calc.DecimalText(parsed)
		currency = strings.ToUpper(currencies.FindString(line))
	}
	return result, currency, result != ""
}

// calculate runs one operation, or several in order so that one call does the
// work of many.
func (s *server) calculate(ctx context.Context, pid int64, a args) (string, error) {
	single := calcStep{a.Op, a.Unit, a.Inputs, a.Refs, a.Label}
	if len(a.Steps) > 0 && (a.Op != "" || a.Unit != "" || len(a.Inputs) > 0 || len(a.Refs) > 0 || a.Label != "") {
		return "", fmt.Errorf("%w: give either one operation or steps", core.ErrInvalid)
	}
	if len(a.Steps) > maxCalcSteps {
		return "", fmt.Errorf("%w: at most %d steps in one call", core.ErrInvalid, maxCalcSteps)
	}
	seen, err := s.Store.Retrieved(ctx, s.SessionID)
	if err != nil {
		return "", err
	}
	if seen["k:today"] == "" {
		seen["k:today"] = "Today = " + s.Today()
	}
	if len(a.Steps) == 0 {
		out, err := s.operation(ctx, pid, single, seen, nil)
		if err != nil {
			return "", err
		}
		return marshal(out), nil
	}
	done := make([]calcOutcome, 0, len(a.Steps))
	for i, step := range a.Steps {
		out, err := s.operation(ctx, pid, step, seen, done)
		if err != nil {
			// The other steps still run; only what depends on this one fails.
			message := err.Error()
			if !errors.Is(err, core.ErrInvalid) && !errors.Is(err, core.ErrNotFound) && !errors.Is(err, core.ErrConflict) {
				return "", err
			}
			out = calcOutcome{Error: message}
		} else {
			seen[out.Ref] = out.Evidence
			out.Evidence = clip(out.Evidence, 800)
		}
		out.Step = i + 1
		done = append(done, out)
	}
	return marshal(map[string]any{"steps": done}), nil
}

func (s *server) operation(ctx context.Context, pid int64, a calcStep, seen map[string]string, done []calcOutcome) (none calcOutcome, err error) {
	if len(a.Inputs)+len(a.Refs) > 200 || len(a.Inputs) > 0 && len(a.Refs) > 0 {
		return none, fmt.Errorf("%w: use inputs or refs, with at most 200 entries", core.ErrInvalid)
	}
	values, refs := []string{}, []string{}
	var currency string
	usedDocs := map[int64]bool{}
	var question string
	if len(a.Refs) > 0 {
		if a.Op != "sum" && a.Op != "count" {
			return none, fmt.Errorf("%w: refs are supported by sum and count", core.ErrInvalid)
		}
		if a.Op == "sum" && strings.TrimSpace(a.Label) == "" {
			return none, fmt.Errorf("%w: label is required for sum over refs", core.ErrInvalid)
		}
		for _, raw := range a.Refs {
			ref := canonicalRef(raw)
			shown, ok := seen[ref]
			if !ok || slices.Contains(refs, ref) {
				return none, fmt.Errorf("%w: %s must be a unique ref retrieved in this session", core.ErrInvalid, ref)
			}
			if id, e := parseRef(ref, "c"); e == nil {
				chunks, e := s.Store.Chunks(ctx, pid, id, 0)
				if e != nil {
					return none, e
				}
				doc := chunks[0].DocumentID
				if doc != 0 && usedDocs[doc] {
					return none, fmt.Errorf("%w: multiple refs cite the same document", core.ErrInvalid)
				}
				usedDocs[doc] = true
				if a.Op == "sum" && strings.Contains(shown, "Listed document: ") {
					shown, e = s.Store.DocumentRefText(ctx, pid, id)
					if e != nil {
						return none, e
					}
				}
			} else if id, e := parseRef(ref, "r"); e == nil {
				r, e := s.Store.Record(ctx, pid, id)
				if e != nil {
					return none, e
				}
				if a.Op == "sum" && r.Currency != "" {
					shown += "\n"
					if textnorm.Normalize(a.Label) == "amount" {
						shown = "amount: " + r.Amount + " " + r.Currency
					}
				}
			} else if !strings.HasPrefix(ref, "k:") {
				return none, fmt.Errorf("%w: unsupported ref %s", core.ErrInvalid, ref)
			}
			value := "1"
			if a.Op == "sum" {
				var unit string
				value, unit, ok = labeledValue(shown, a.Label)
				if !ok {
					return none, fmt.Errorf("%w: %s needs exactly one value labeled %q", core.ErrInvalid, ref, a.Label)
				}
				if unit != "" && currency != "" && unit != currency {
					return none, fmt.Errorf("%w: %s is in %s and other refs in %s; sum each currency separately", core.ErrInvalid, ref, unit, currency)
				}
				currency = firstOf(unit, currency)
			}
			values, refs = append(values, value), append(refs, ref)
		}
	} else {
		for _, in := range a.Inputs {
			ref := canonicalRef(in.Ref)
			shown, ok := seen[ref]
			if in.Step != 0 {
				if in.Step < 0 || in.Step > len(done) || in.Value != "" || in.Ref != "" || in.Question {
					return none, fmt.Errorf("%w: an input {\"step\":n} names an earlier step and nothing else", core.ErrInvalid)
				}
				from := done[in.Step-1]
				if from.Error != "" {
					return none, fmt.Errorf("%w: step %d failed", core.ErrInvalid, in.Step)
				}
				in.Value, ref = from.Result, from.Ref
				shown, ok = seen[ref], true
			} else if in.Question && ref == "" {
				if question == "" && s.TurnID != "" {
					t, e := s.Store.Turn(ctx, s.TurnID)
					if e == nil && t.SessionID == s.SessionID {
						question = t.Question
					}
				}
				ref, shown, ok = "question", question, question != ""
			} else if in.Question {
				ok = false
			}
			if id, e := parseRef(ref, "c"); e == nil {
				if _, e = s.Store.Chunks(ctx, pid, id, 0); e != nil {
					return none, e
				}
			} else if id, e := parseRef(ref, "r"); e == nil {
				if _, e = s.Store.Record(ctx, pid, id); e != nil {
					return none, e
				}
			} else if ref != "question" && !strings.HasPrefix(ref, "k:") {
				ok = false
			}
			// A step's own result needs no search in its text.
			if !ok || in.Step == 0 && !containsValue(shown, in.Value) {
				return none, fmt.Errorf("%w: value %q was not found in %s", core.ErrInvalid, in.Value, ref)
			}
			values, refs = append(values, in.Value), append(refs, ref)
			dates := (a.Op == "add" || a.Op == "subtract") && (a.Unit != "" || len(values[0]) == 10 && strings.Count(values[0], "-") == 2)
			if dates && len(values) == 2 && !unitStated(shown, in.Value, a.Unit) {
				return none, fmt.Errorf("%w: %s does not count %s in %s", core.ErrInvalid, ref, in.Value, firstOf(a.Unit, "calendar")+" units")
			}
		}
	}
	project, err := s.Store.Project(ctx, pid)
	if err != nil {
		return none, err
	}
	result, detail, err := calc.Calculate(a.Op, values, a.Unit, calc.Calendar{Weekend: project.Weekend, Holidays: project.Holidays})
	if err != nil {
		return none, err
	}
	var inputs []string
	for i, ref := range refs {
		if a.Op == "count" {
			inputs = append(inputs, ref)
			continue
		}
		inputs = append(inputs, ref+"="+values[i])
	}
	if len(a.Refs) > 0 && a.Op == "sum" {
		detail = strings.TrimSpace(fmt.Sprintf("sum by %s over %d references = %s %s", a.Label, len(refs), result, currency))
	}
	evidence := detail + "\nInputs: " + strings.Join(inputs, ", ")
	ref, err := s.Store.SaveCalculation(ctx, core.Retrieval{SessionID: s.SessionID, TurnID: s.TurnID, ProjectID: pid, Text: evidence})
	if err != nil {
		return none, err
	}
	return calcOutcome{Ref: ref, Result: result, Evidence: clip(evidence, 4800)}, nil
}
