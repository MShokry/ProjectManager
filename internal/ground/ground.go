// Package ground checks that every statement of an agent answer cites a source
// that the agent was really shown.
package ground

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"projectmanager/internal/core"
)

// Result statuses.
const (
	Grounded = "grounded"
	Partial  = "partial"
	NotFound = "not_found"
	Refused  = "refused"
)

// WarnNumber marks a citation whose statement has a number the source lacks.
const WarnNumber = "number_not_in_source"

// Result is the checked answer.
type Result struct {
	Status    string // grounded|partial|not_found|refused
	Answer    string // [c:12] replaced by [1], unsupported blocks removed
	Citations []core.Citation
	Removed   int
}

var (
	// A bracket group holding one or more refs, such as [c:1] or [c:1, r:2].
	refGroup = regexp.MustCompile(`\[\s*[crp]:\d+(?:\s*[,;،]\s*[crp]:\d+)*\s*\]`)
	oneRef   = regexp.MustCompile(`[crp]:\d+`)
	// Bare numbers in brackets would look like our citation numbers.
	fakeCite = regexp.MustCompile(`\[\s*[0-9٠-٩]+\s*\]`)
	listItem = regexp.MustCompile(`^\s*(?:[-*+•]|[0-9٠-٩]{1,3}[.)])\s+`)
	tableSep = regexp.MustCompile(`^\s*\|?[\s:|-]*-[\s:|-]*\|?\s*$`)
	heading  = regexp.MustCompile(`^\s{0,3}(#{1,6})\s`)
	spaces   = regexp.MustCompile(`[ \t]{2,}`)
	before   = regexp.MustCompile(`[ \t]+([.,;:!?،؛؟])`)
)

type kind int

const (
	text    kind = iota // paragraph, list item, table row: needs a source
	head                // heading
	intro               // line ending in ":"
	tHead               // table header and separator
	missing             // "Missing:" line
	notice              // standalone approval notice or offer
)

type block struct {
	kind    kind
	level   int // heading level
	raw     string
	blank   bool // preceded by a blank line
	refs    []string
	keep    bool
	group   int
	newline bool
	table   bool
}

// Check verifies raw against what was retrieved in the session. proposed tells
// whether the turn created a pending proposal.
func Check(ctx context.Context, s core.Store, sessionID string, projectIDs []int64, portfolio, proposed bool, question, raw string) (Result, error) {
	trimmed := strings.Trim(strings.TrimSpace(raw), "`*_. \n\t\"'")
	if trimmed == "NOT_FOUND" {
		return Result{Status: NotFound, Citations: []core.Citation{}}, nil
	}
	retrieved, err := s.Retrieved(ctx, sessionID)
	if err != nil {
		return Result{}, fmt.Errorf("read retrievals: %w", err)
	}
	sources := map[string]*core.Citation{} // nil entry: invalid
	lookup := func(ref string) (*core.Citation, error) {
		if c, ok := sources[ref]; ok {
			return c, nil
		}
		var c *core.Citation
		if strings.HasPrefix(ref, "p:") && !portfolio {
			return nil, nil
		}
		if shown, ok := retrieved[ref]; ok {
			var err error
			if c, err = find(ctx, s, projectIDs, ref, shown); err != nil {
				return nil, err
			}
		}
		sources[ref] = c
		return c, nil
	}

	var blocks []*block
	for i, b := range split(raw) {
		b.group = i
		if b.kind == text {
			blocks = append(blocks, sentences(b)...)
		} else {
			blocks = append(blocks, b)
		}
	}
	missingEvidence := digitNumbers(question)
	for _, shown := range retrieved {
		for n := range digitNumbers(shown) {
			missingEvidence[n] = true
		}
	}
	res := Result{Citations: []core.Citation{}}
	for _, b := range blocks {
		if b.kind == missing {
			b.keep = true
			for n := range digitNumbers(b.raw) {
				b.keep = b.keep && missingEvidence[n]
			}
		} else {
			for _, g := range refGroup.FindAllString(b.raw, -1) {
				for _, ref := range oneRef.FindAllString(g, -1) {
					c, err := lookup(ref)
					if err != nil {
						return Result{}, err
					}
					if c != nil && !slices.Contains(b.refs, ref) {
						b.refs = append(b.refs, ref)
					}
				}
			}
			b.keep = len(b.refs) > 0
			switch b.kind {
			case text:
				if isNotice(b.raw, proposed) {
					b.kind, b.keep = notice, true
				}
			case head, intro, tHead:
				b.keep = b.keep || !hasDigits(b.raw) && len(words.FindAllString(b.raw, 9)) <= 8
			}
		}
		if !b.keep {
			res.Removed++
		}
	}
	prune(blocks)

	// Number citations in order of appearance and rewrite the refs.
	nums := map[string]int{}
	flagged := false
	var out []string
	content := 0
	prevIdx := -1
	var prefix string
	for i, b := range blocks {
		if i == 0 || blocks[i-1].group != b.group {
			prefix = ""
		}
		if !b.keep {
			switch {
			case b.table && b.kind == text:
				pipes := strings.Repeat("|", strings.Count(b.raw, "|"))
				if prevIdx >= 0 && blocks[prevIdx].group == b.group {
					out[len(out)-1] += pipes
				} else {
					prefix += pipes
				}
			case i == 0 || blocks[i-1].group != b.group:
				prefix = listItem.FindString(b.raw)
			}
			continue
		}
		if b.kind == text || b.kind == notice || len(b.refs) > 0 {
			content++
		}
		line := b.raw
		if b.kind != missing {
			warning := ""
			if len(b.refs) > 0 {
				shown := make([]string, len(b.refs))
				for j, ref := range b.refs {
					shown[j] = retrieved[ref]
				}
				if !numbersSupported(b.raw, strings.Join(shown, "\n")) {
					flagged, warning = true, WarnNumber
				}
			}
			line = fakeCite.ReplaceAllString(line, "")
			line = refGroup.ReplaceAllStringFunc(line, func(g string) string {
				var sb strings.Builder
				for _, ref := range oneRef.FindAllString(g, -1) {
					c := sources[ref]
					if c == nil || !slices.Contains(b.refs, ref) {
						continue
					}
					// A warning on one occurrence must not tag another sentence.
					key := ref + "|" + warning
					n := nums[key]
					if n == 0 {
						n = len(res.Citations) + 1
						nums[key] = n
						cp := *c
						cp.N, cp.Warning = n, warning
						res.Citations = append(res.Citations, cp)
					}
					fmt.Fprintf(&sb, "[%d]", n)
				}
				return sb.String()
			})
		}
		if b.kind != missing {
			line = before.ReplaceAllString(line, "$1")
			line = strings.TrimRight(line, "\r\n")
			indent := len(line) - len(strings.TrimLeft(line, " \t"))
			line = line[:indent] + strings.TrimRight(spaces.ReplaceAllString(line[indent:], " "), " \t")
		}
		if prevIdx >= 0 && blocks[prevIdx].group == b.group && !b.newline {
			out[len(out)-1] += " " + strings.TrimSpace(line)
		} else {
			if prevIdx >= 0 && (b.blank || prevIdx < i-1 && blocks[prevIdx].group != b.group && blocks[i-1].blank) {
				out = append(out, "")
			}
			out = append(out, prefix+line)
			prefix = ""
		}
		prevIdx = i
	}

	switch {
	case content == 0:
		res.Status, res.Answer, res.Citations = Refused, "", []core.Citation{}
		return res, nil
	case res.Removed > 0 || flagged:
		res.Status = Partial
	default:
		res.Status = Grounded
	}
	res.Answer = strings.Join(out, "\n")
	return res, nil
}

// prune drops headings, intros and table headers with nothing left under them.
func prune(blocks []*block) {
	isContent := func(b *block) bool { return b.keep && (b.kind == text || b.kind == notice) }
	for i, b := range blocks {
		switch b.kind {
		case tHead:
			if !b.keep {
				continue
			}
			b.keep = false
			for _, n := range blocks[i+1:] {
				if n.kind == tHead && !n.blank {
					continue
				}
				if n.kind != text || !n.table {
					break
				}
				if n.keep {
					b.keep = true
					break
				}
			}
		}
	}
	for i, b := range blocks {
		switch b.kind {
		case intro:
			if !b.keep || len(b.refs) > 0 {
				continue
			}
			b.keep = false
			for _, n := range blocks[i+1:] {
				if n.kind == intro || n.kind == head {
					break
				}
				if isContent(n) {
					b.keep = true
					break
				}
				// A paragraph that is not part of a list ends the intro's scope.
				if n.kind == missing {
					break
				}
			}
		case head:
			if !b.keep || len(b.refs) > 0 {
				continue
			}
			b.keep = false
			for _, n := range blocks[i+1:] {
				if n.kind == head && n.level <= b.level {
					break
				}
				if isContent(n) {
					b.keep = true
					break
				}
			}
		}
	}
}

// split cuts an answer into paragraphs, list items, table rows and headings.
func split(raw string) []*block {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var out []*block
	var open *block // paragraph or list item that may take more lines
	blank := false
	add := func(b *block) *block {
		b.blank = blank && len(out) > 0
		blank = false
		out = append(out, b)
		return b
	}
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		t := strings.TrimSpace(line)
		switch {
		case t == "":
			open, blank = nil, true
		case strings.HasPrefix(t, "```"):
			// A code block is one statement, without its fences.
			var body []string
			for i++; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "```"); i++ {
				body = append(body, lines[i])
			}
			open = nil
			if len(body) > 0 {
				add(&block{kind: text, raw: strings.Join(body, "\n")})
			}
		case heading.MatchString(line):
			open = nil
			add(&block{kind: head, level: len(heading.FindStringSubmatch(line)[1]), raw: line})
		case strings.HasPrefix(t, "|"):
			open = nil
			k := text
			if tableSep.MatchString(t) || i+1 < len(lines) && strings.Contains(lines[i+1], "|") && tableSep.MatchString(strings.TrimSpace(lines[i+1])) {
				k = tHead
			}
			add(&block{kind: k, raw: line, table: true})
		case isMissing(t):
			open = nil
			add(&block{kind: missing, raw: strings.TrimRight(refGroup.ReplaceAllString(line, ""), " ")})
		case isIntro(t):
			open = nil
			add(&block{kind: intro, raw: line})
		case listItem.MatchString(line):
			open = add(&block{kind: text, raw: line})
		case open != nil:
			open.raw += "\n" + line
		default:
			open = add(&block{kind: text, raw: line})
		}
	}
	return out
}

func plain(line string) string {
	return strings.TrimSpace(strings.Trim(listItem.ReplaceAllString(line, ""), "*_ "))
}

func isMissing(t string) bool {
	p := plain(t)
	return strings.HasPrefix(p, "Missing:") || strings.HasPrefix(p, "missing:") || strings.HasPrefix(p, "غير متوفر:") || strings.HasPrefix(p, "ناقص:")
}

func isIntro(t string) bool {
	p := plain(t)
	p = strings.TrimSpace(refGroup.ReplaceAllString(p, ""))
	return (strings.HasSuffix(p, ":") || strings.HasSuffix(p, "：")) && len(sentences(&block{raw: p})) == 1
}

var (
	approval = regexp.MustCompile(`(?i)^(?:(?:(?:the )?(?:(?:change|task) )?proposal|the proposed change|it) (?:is )?(?:now )?|it’s )?(?:waiting for|awaiting) (?:your )?approval$` +
		`|^(?:الاقتراح|المقترح|التغيير المقترح|اقترحت المهمة وهي) (?:الآن )?(?:في انتظار|بانتظار) (?:الموافقة|الاعتماد|موافقتك|اعتمادك)$`)
	offer = regexp.MustCompile(`(?i)^(?:I (?:can|could)|Shall I|Would you like me to|Do you want me to) (?:propose|ask)` +
		`(?: (?:a |an |the )?(?:change|update|task|tasks|proposal|question|team|owner)| for (?:clarification|approval))?` +
		`(?: (?:based on|from) the (?:latest )?(?:minutes|meeting minutes|documents))?(?: if (?:you want|you'd like))?$` +
		`|^(?:هل تريد مني أن |هل ترغب في أن |يمكنني |هل |أستطيع )(?:أقترح|اقتراح|أسأل|السؤال)` +
		`(?: (?:تغييرًا|تغييراً|تغيير|تحديثًا|تحديثاً|تحديث|مهمة|مهام|سؤالًا|سؤالاً|سؤال|الفريق))?(?: إذا أردت)?$`)
	urlToken           = regexp.MustCompile(`(?i)(?:(?:[a-z][a-z0-9+.-]*://|www\.)[^\s<>"|\[\]]+|(?:[a-z0-9-]+\.)+(?:com|org|net|edu|gov|io|co|eg)(?:/[^\s<>"|\[\]]*)?)`)
	abbreviation       = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:mr|mrs|ms|dr|prof|sr|jr|st|vs|etc|e\.g|i\.e|no|fig|inc|ltd|approx|dept|p|pp|cf|al|corp|ave|a\.m|p\.m|jan|feb|mar|apr|jun|jul|aug|sep|sept|oct|nov|dec|أ|ص|م|د|هـ)\.$`)
	dottedAbbreviation = regexp.MustCompile(`(?i)^(?:e\.g|i\.e|[ap]\.m)\.(?:$|[^\p{L}])`)
	initials           = regexp.MustCompile(`(?:^|[^\p{L}])(?:[A-Z]\.)+$`)
)

func hasDigits(text string) bool { return strings.IndexFunc(text, unicode.IsDigit) >= 0 }

func isNotice(line string, proposed bool) bool {
	line = strings.TrimRight(plain(line), ".!?؟۔ ")
	return !hasDigits(line) && (offer.MatchString(line) || proposed && approval.MatchString(line))
}

// sentences splits prose while preserving punctuation and citation placement.
func sentences(b *block) []*block {
	raw := b.raw
	var out []*block
	start, skip := 0, 0
	newline := false
	linkRanges := urlToken.FindAllStringIndex(raw, -1)
	for _, link := range linkRanges {
		link[1] = link[0] + len(strings.TrimRight(raw[link[0]:link[1]], ".!?؟۔,)"))
	}
	add := func(end int) {
		part := raw[start:end]
		if strings.TrimSpace(part) == "" {
			return
		}
		if len(out) > 0 && strings.Trim(part, " \t|") == "" {
			out[len(out)-1].raw += part
			return
		}
		cp := *b
		cp.blank = b.blank && len(out) == 0
		cp.newline = newline
		cp.raw = strings.TrimRight(part, " \t")
		if len(out) > 0 {
			cp.raw = strings.TrimLeft(cp.raw, " \t")
		}
		out = append(out, &cp)
	}
	for i, r := range raw {
		if i < skip || !strings.ContainsRune(".!?؟۔\n", r) {
			continue
		}
		end := i + utf8.RuneLen(r)
		if r != '\n' && slices.ContainsFunc(linkRanges, func(link []int) bool { return i >= link[0] && i < link[1] }) {
			continue
		}
		if r == '.' {
			prev, _ := utf8.DecodeLastRuneInString(raw[:i])
			next, _ := utf8.DecodeRuneInString(raw[end:])
			marker := listItem.FindStringIndex(raw[start:])
			if marker != nil && end-start < marker[1] || unicode.IsDigit(prev) && unicode.IsDigit(next) ||
				abbreviation.MatchString(raw[start:end]) || initials.MatchString(raw[start:end]) ||
				i > 0 && dottedAbbreviation.MatchString(raw[i-1:]) {
				continue
			}
		}
		// Consume repeated terminators, closing quotes and any immediately
		// following reference groups before moving on to the next sentence.
		end += len(raw[end:]) - len(strings.TrimLeft(raw[end:], ".!?؟۔\"'”’*_`)"))
		for {
			rest := strings.TrimLeftFunc(raw[end:], unicode.IsSpace)
			m := refGroup.FindStringIndex(rest)
			if m == nil || m[0] != 0 {
				break
			}
			end = len(raw) - len(rest) + m[1]
		}
		if r == '\n' && end == i+1 {
			add(i)
		} else {
			add(end)
		}
		newline = r == '\n'
		start, skip = end, end
	}
	add(len(raw))
	return out
}

// find resolves a ref inside the allowed projects. A nil citation means the
// source no longer exists or belongs elsewhere.
func find(ctx context.Context, s core.Store, projectIDs []int64, ref, shown string) (*core.Citation, error) {
	typ, num, _ := strings.Cut(ref, ":")
	id, err := strconv.ParseInt(num, 10, 64)
	if err != nil {
		return nil, nil
	}
	for _, pid := range projectIDs {
		c := core.Citation{Ref: ref, ProjectID: pid}
		if typ == "p" {
			if pid != id {
				continue
			}
			project, err := s.Project(ctx, pid)
			if errors.Is(err, core.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			c.Title, c.Locator, c.Text = project.Name, "project summary", shown
			return &c, nil
		}
		if typ == "c" {
			chunks, err := s.Chunks(ctx, pid, id, 0)
			if errors.Is(err, core.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("read source %s: %w", ref, err)
			}
			for _, ch := range chunks {
				if ch.ID == id {
					c.DocumentID, c.Title, c.Locator = ch.DocumentID, ch.DocTitle, ch.Locator
					c.Text = shown
					return &c, nil
				}
			}
			continue
		}
		r, err := s.Record(ctx, pid, id)
		if errors.Is(err, core.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read source %s: %w", ref, err)
		}
		c.Title, c.Locator, c.Text = r.Title, r.Kind, shown
		return &c, nil
	}
	return nil, nil
}

var months = map[string]int{
	"january": 1, "february": 2, "march": 3, "april": 4, "may": 5, "june": 6, "july": 7,
	"august": 8, "september": 9, "october": 10, "november": 11, "december": 12,
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "sept": 9, "oct": 10, "nov": 11, "dec": 12,
	"يناير": 1, "فبراير": 2, "مارس": 3, "ابريل": 4, "مايو": 5, "يونيو": 6, "يونيه": 6, "يوليو": 7, "يوليه": 7,
	"اغسطس": 8, "سبتمبر": 9, "اكتوبر": 10, "نوفمبر": 11, "ديسمبر": 12,
	"شباط": 2, "اذار": 3, "نيسان": 4, "ايار": 5, "حزيران": 6, "تموز": 7, "اب": 8, "ايلول": 9,
}

// Words that are also common words count as months only next to a number.
var ambiguous = map[string]bool{"may": true, "march": true, "mar": true, "اب": true, "ايار": true, "مارس": true}

// Two-word Levantine month names.
var twoWord = strings.NewReplacer(
	"كانون الثاني", "يناير", "تشرين الاول", "اكتوبر", "تشرين الثاني", "نوفمبر", "كانون الاول", "ديسمبر",
)

func foldDigits(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= '٠' && r <= '٩':
			return '0' + r - '٠'
		case r >= '۰' && r <= '۹':
			return '0' + r - '۰'
		case r == '٫':
			return '.'
		case r == '٬':
			return ','
		case r == 'أ' || r == 'إ' || r == 'آ':
			return 'ا'
		case r >= 0x064B && r <= 0x065F || r == 'ـ':
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

var (
	thousands = regexp.MustCompile(`(\d),(\d{3})\b`)
	digits    = regexp.MustCompile(`\p{Nd}+(?:\.\p{Nd}+)*`)
	words     = regexp.MustCompile(`\p{L}+|\d+`)
)

// numbers returns the digit groups and month numbers of s.
func digitNumbers(s string) map[string]bool {
	s = foldDigits(s)
	for thousands.MatchString(s) {
		s = thousands.ReplaceAllString(s, "$1$2")
	}
	out := map[string]bool{}
	for _, g := range digits.FindAllString(s, -1) {
		parts := strings.Split(g, ".")
		if len(parts) == 2 { // a decimal number
			v := trimZeros(parts[0])
			if f := strings.TrimRight(parts[1], "0"); f != "" {
				v += "." + f
			}
			out[v] = true
			continue
		}
		for _, p := range parts { // a single group, or a dotted date
			out[trimZeros(p)] = true
		}
	}
	return out
}

func numbers(s string) map[string]bool {
	out := digitNumbers(s)
	w := words.FindAllString(twoWord.Replace(foldDigits(s)), -1)
	isNum := func(i int) bool { return i >= 0 && i < len(w) && w[i][0] >= '0' && w[i][0] <= '9' }
	for i, word := range w {
		m := months[word]
		if m == 0 { // Arabic one-letter prefixes: بمارس, ومايو, لشهر
			for _, p := range []string{"و", "ب", "ل", "في"} {
				if rest, ok := strings.CutPrefix(word, p); ok && months[rest] > 0 && !ambiguous[rest] {
					m, word = months[rest], rest
					break
				}
			}
		}
		if m > 0 && (!ambiguous[word] || isNum(i-1) || isNum(i+1)) {
			out[strconv.Itoa(m)] = true
		}
	}
	return out
}

func trimZeros(s string) string {
	if t := strings.TrimLeft(s, "0"); t != "" {
		return t
	}
	return "0"
}

// numbersSupported reports whether every number of the statement is in source.
func numbersSupported(statement, source string) bool {
	statement = refGroup.ReplaceAllString(statement, " ")
	statement = fakeCite.ReplaceAllString(statement, " ")
	statement = listItem.ReplaceAllString(statement, "") // "1." is a list marker
	have := numbers(source)
	for n := range numbers(statement) {
		if !have[n] {
			return false
		}
	}
	return true
}
