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
	refGroup = regexp.MustCompile(`\[\s*(?:[crpk]:\d+|k:today)(?:\s*[,;،]\s*(?:[crpk]:\d+|k:today))*\s*\]`)
	oneRef   = regexp.MustCompile(`(?:[crpk]:\d+|k:today)`)
	// Bare numbers in brackets would look like our citation numbers.
	fakeCite = regexp.MustCompile(`\[\s*[0-9٠-٩]+\s*\]`)
	listItem = regexp.MustCompile(`^\s*(?:[-*+•]|[0-9٠-٩]{1,3}[.)])\s+`)
	tableSep = regexp.MustCompile(`^\s*\|?[\s:|-]*-[\s:|-]*\|?\s*$`)
	heading  = regexp.MustCompile(`^\s{0,3}(#{1,6})\s`)
	// A line that is only bold text is a heading too.
	boldLine = regexp.MustCompile(`^\s{0,3}\*\*[^*\n]+\*\*[:：]?\s*$`)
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
			case head, intro:
				b.keep = b.keep || !hasDigits(b.raw) && len(words.FindAllString(b.raw, 9)) <= 8
			case tHead:
				// Column names need no source; prune drops a table left without rows.
				b.keep = true
			}
		}
		if !b.keep {
			res.Removed++
		}
	}
	// A short "No." or "Probably not." stands on the sentence that explains it.
	for i, b := range blocks {
		if b.keep || b.kind != text || b.table || i > 0 && blocks[i-1].group == b.group || i+1 == len(blocks) {
			continue
		}
		if next := blocks[i+1]; next.group == b.group && next.keep && len(next.refs) > 0 && verdict(b.raw) {
			b.keep = true
			res.Removed--
		}
	}
	prune(blocks)

	// Number citations in order of appearance and rewrite the refs.
	nums := map[string]int{}
	flagged := false
	var out []string
	// A number computed by calc earlier in the session is checked already. The
	// question is not evidence: a wrong figure in it must still be marked.
	everything, results := "", ""
	for ref, shown := range retrieved {
		everything += shown + "\n"
		if strings.HasPrefix(ref, "k:") {
			result, _, _ := strings.Cut(shown, "\nInputs:")
			results += result + "\n"
		}
	}
	content := 0
	prevIdx := -1
	var prefix string
	for i, b := range blocks {
		if i == 0 || blocks[i-1].group != b.group {
			prefix = ""
		}
		if !b.keep {
			switch {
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
					if strings.HasPrefix(ref, "k:") {
						shown[j], _, _ = strings.Cut(shown[j], "\nInputs:")
					}
				}
				if !numbersSupported(knownCodes(b.raw, everything), strings.Join(shown, "\n")+"\n"+results) {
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
	res.Answer = balanceBold(strings.Join(out, "\n"))
	return res, nil
}

var verdictStart = map[string]bool{"yes": true, "no": true, "not": true, "probably": true, "partly": true, "apparently": true,
	"likely": true, "unlikely": true, "نعم": true, "لا": true, "ليس": true, "ايوه": true, "غالبا": true, "جزييا": true, "جزئيا": true, "مش": true, "لسه": true}

// arabicSpelling removes the marks and letter variants that do not change a word.
var arabicSpelling = strings.NewReplacer("\u064b", "", "\u064c", "", "\u064d", "", "\u064e", "", "\u064f", "", "\u0650", "",
	"\u0651", "", "\u0652", "", "أ", "ا", "إ", "ا", "آ", "ا", "ة", "ه")

// verdict reports a short yes-or-no opening that states nothing by itself: at
// most 8 words in parts of at most 3, with no number, ref or name.
func verdict(sentence string) bool {
	s := strings.TrimSpace(strings.Trim(plain(sentence), "*_.!?؟۔ "))
	if hasDigits(s) || strings.ContainsAny(s, "[]|") {
		return false
	}
	total := 0
	for i, part := range strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(",;:،؛.—–()", r) }) {
		fields := strings.Fields(strings.Trim(part, "*_ "))
		if len(fields) > 3 {
			return false
		}
		for j, w := range fields {
			w = strings.Trim(w, "*_\"'“”")
			first, _ := utf8.DecodeRuneInString(w)
			switch {
			case i == 0 && j == 0:
				if !verdictStart[arabicSpelling.Replace(strings.ToLower(w))] {
					return false
				}
			case unicode.IsUpper(first) && !verdictStart[strings.ToLower(w)]:
				return false // a name
			}
		}
		total += len(fields)
	}
	return total > 0 && total <= 8
}

// balanceBold removes the bold marks whose pair was removed with its sentence.
func balanceBold(answer string) string {
	var out []string
	for _, line := range strings.Split(answer, "\n") {
		var open, lone []int
		for i := 0; i+1 < len(line); i++ {
			if line[i] != '*' || line[i+1] != '*' {
				continue
			}
			before, after := i > 0 && line[i-1] != ' ', i+2 < len(line) && line[i+2] != ' '
			switch {
			case before && len(open) > 0:
				open = open[:len(open)-1]
			case after:
				open = append(open, i)
			default:
				lone = append(lone, i)
			}
			i++
		}
		lone = append(lone, open...)
		if len(lone) == 0 {
			out = append(out, line)
			continue
		}
		slices.Sort(lone)
		for i := len(lone) - 1; i >= 0; i-- {
			line = line[:lone[i]] + line[lone[i]+2:]
		}
		line = strings.TrimRight(line, " \t")
		if strings.TrimSpace(listItem.ReplaceAllString(line+" ", "")) != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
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
	blank, table := false, false
	var continuation []string
	finish := func() {
		if len(continuation) != 0 {
			open.raw = strings.Join(continuation, "\n")
			continuation = nil
		}
	}
	add := func(b *block) *block {
		b.blank = blank && len(out) > 0
		blank = false
		out = append(out, b)
		return b
	}
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		t := strings.TrimSpace(line)
		separator := strings.Contains(t, "|") && tableSep.MatchString(t)
		tableHeader := strings.Contains(t, "|") && i+1 < len(lines) &&
			strings.Contains(lines[i+1], "|") && tableSep.MatchString(lines[i+1])
		isRow := strings.HasPrefix(t, "|") || tableHeader || table && strings.Contains(t, "|")
		table = isRow
		switch {
		case t == "":
			finish()
			open, blank = nil, true
		case strings.HasPrefix(t, "```"):
			// A code block is one statement, without its fences.
			var body []string
			for i++; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "```"); i++ {
				body = append(body, lines[i])
			}
			finish()
			open = nil
			if len(body) > 0 {
				add(&block{kind: text, raw: strings.Join(body, "\n")})
			}
		case heading.MatchString(line):
			finish()
			open = nil
			add(&block{kind: head, level: len(heading.FindStringSubmatch(line)[1]), raw: line})
		case boldLine.MatchString(line) && !hasDigits(line) && len(words.FindAllString(line, 9)) <= 8 && statement(line):
			// A claim set in bold needs its own source, so it stands alone:
			// it may not borrow the reference of the line below it.
			finish()
			open = nil
			add(&block{kind: text, raw: line})
		case boldLine.MatchString(line) && !hasDigits(line) && len(words.FindAllString(line, 9)) <= 8:
			finish()
			open = nil
			// Below every Markdown level: it ends at the next heading of any kind.
			add(&block{kind: head, level: 7, raw: line})
		case isRow:
			finish()
			open = nil
			k := text
			if separator || tableHeader {
				k = tHead
			}
			if !strings.HasPrefix(t, "|") {
				line = "| " + t
			}
			add(&block{kind: k, raw: line, table: true})
		case isMissing(t):
			finish()
			open = nil
			add(&block{kind: missing, raw: strings.TrimRight(refGroup.ReplaceAllString(line, ""), " ")})
		case isIntro(t):
			finish()
			open = nil
			add(&block{kind: intro, raw: line})
		case listItem.MatchString(line):
			finish()
			open = add(&block{kind: text, raw: line})
		case open != nil:
			if len(continuation) == 0 {
				continuation = append(continuation, open.raw)
			}
			continuation = append(continuation, line)
		default:
			open = add(&block{kind: text, raw: line})
		}
	}
	finish()
	return out
}

// A full stop, an auxiliary verb, or "accepted" and the like after a subject
// make a short bold line a statement and not a heading.
var claimWords = regexp.MustCompile(`(?i)\b(?:is|are|was|were|has|have|had|will|been)\b|\S\s+(?:accepted|approved|rejected|agreed|confirmed|paid)\b|(?:^|\s)(?:تم|تمت|قد|سوف|لن|لم|وافق|وافقت|رفض|رفضت)(?:\s|$)`)

func statement(line string) bool {
	t := strings.TrimSpace(strings.TrimRight(plain(line), ":："))
	t = strings.TrimSpace(strings.Trim(t, "*_"))
	if strings.HasSuffix(t, "?") || strings.HasSuffix(t, "؟") {
		return false
	}
	return strings.HasSuffix(t, ".") || strings.Contains(t, ". ") || claimWords.MatchString(t)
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
	urlToken             = regexp.MustCompile(`(?i)(?:(?:[a-z][a-z0-9+.-]*://|www\.)[^\s<>"|\[\]]+|(?:[a-z0-9-]+\.)+(?:com|org|net|edu|gov|io|co|eg)(?:/[^\s<>"|\[\]]*)?)`)
	titlePrefix          = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:mr|mrs|ms|dr|prof|sr)\.$`)
	inlineAbbreviation   = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:etc|e\.g|i\.e|vs|a\.m|p\.m)\.$`)
	moneyAbbreviation    = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:excl|incl|approx)\.$`)
	numberedAbbreviation = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:no|fig|p|pp)\.$`)
	initial              = regexp.MustCompile(`(?:^|[^\p{L}])([A-Z])\.$`)
	nextInitial          = regexp.MustCompile(`^[A-Z]\.`)
	nameContext          = regexp.MustCompile(`(?:^|[^\p{L}])(?:(?i:mr|ms|mrs|dr|prof)\.\s+|[A-Z]\.\s*)[A-Z]\.$`)
	nameLead             = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:by|contact|ask|attn:)\s+[A-Z]\.$`)
	surname              = regexp.MustCompile(`^\p{Lu}[\p{L}'’–-]+`)
	lowercaseStarter     = regexp.MustCompile(`^(?:the|then|there|this|these|they|he|she|we|it|you)(?:$|[^\p{L}])`)
	sentenceStarter      = regexp.MustCompile(`^(?:A|An|And|But|He|I|It|She|That|The|Then|There|These|They|This|Those|We|When|Yet|You)(?:$|[^\p{L}])`)
	leadingRef           = regexp.MustCompile(`^` + refGroup.String())
)

func hasDigits(text string) bool { return strings.IndexFunc(text, unicode.IsDigit) >= 0 }

func isNotice(line string, proposed bool) bool {
	line = strings.TrimRight(plain(line), ".!?؟۔ ")
	return !hasDigits(line) && (offer.MatchString(line) || proposed && approval.MatchString(line))
}

const sentenceClosers = "\"'”’»›\x60*_)]}）】」』"

func abbreviationContinues(prefix, suffix string) bool {
	// Bound look-behind work independently of the sentence length.
	if len(prefix) > 128 {
		prefix = prefix[len(prefix)-128:]
	}
	rest := strings.TrimLeft(suffix, " \t")
	next, _ := utf8.DecodeRuneInString(rest)
	switch {
	case moneyAbbreviation.MatchString(prefix) && (unicode.IsDigit(next) || unicode.IsUpper(next) && !sentenceStarter.MatchString(rest)):
		return true
	case unicode.IsDigit(next):
		return numberedAbbreviation.MatchString(prefix)
	case unicode.IsLower(next):
		return !lowercaseStarter.MatchString(rest) && (inlineAbbreviation.MatchString(prefix) || nameContext.MatchString(prefix))
	case unicode.IsUpper(next):
		if titlePrefix.MatchString(prefix) {
			return nextInitial.MatchString(rest) || !sentenceStarter.MatchString(rest)
		}
		if !initial.MatchString(prefix) {
			return false
		}
		return nextInitial.MatchString(rest) || !sentenceStarter.MatchString(rest) &&
			(nameContext.MatchString(prefix) || surname.MatchString(rest) && nameLead.MatchString(prefix))
	}
	return false
}

// sentences splits prose while preserving punctuation and citation placement.
func sentences(b *block) []*block {
	if b.table {
		return []*block{b}
	}
	raw := b.raw
	var out []*block
	start, skip := 0, 0
	newline := false
	linkRanges := urlToken.FindAllStringIndex(raw, -1)
	linkIndex := 0
	markerEnd := 0
	if marker := listItem.FindStringIndex(raw); marker != nil {
		markerEnd = marker[1]
	}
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
		for linkIndex < len(linkRanges) && i >= linkRanges[linkIndex][1] {
			linkIndex++
		}
		if r != '\n' && linkIndex < len(linkRanges) && i >= linkRanges[linkIndex][0] {
			continue
		}
		if r == '.' {
			next, _ := utf8.DecodeRuneInString(raw[end:])
			tail := raw[end:]
			if tail != "" && !unicode.IsSpace(next) && !strings.ContainsRune(sentenceClosers, next) &&
				!(next == '[' && leadingRef.MatchString(tail)) {
				continue
			}
			if end < markerEnd || abbreviationContinues(raw[start:end], tail) {
				continue
			}
		}
		// Consume repeated terminators, closing quotes and any immediately
		// following reference groups before moving on to the next sentence.
		// After a line break, "**" opens the next line's sentence.
		if r != '\n' {
			end += len(raw[end:]) - len(strings.TrimLeft(raw[end:], ".!?؟۔"+sentenceClosers))
		}
		for {
			rest := strings.TrimLeftFunc(raw[end:], unicode.IsSpace)
			m := leadingRef.FindStringIndex(rest)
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
	if typ == "k" && shown != "" {
		c := &core.Citation{Ref: ref, Title: "Calculation", Locator: "calculation", Text: shown}
		if len(projectIDs) == 1 {
			c.ProjectID = projectIDs[0]
		}
		if num == "today" {
			c.Title = "Today"
			c.Locator = "date"
		}
		return c, nil
	}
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
					c.DocumentID, c.Title, c.Locator, c.Main = ch.DocumentID, ch.DocTitle, ch.Locator, ch.Main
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

// codeName is an identifier such as CR-03, R-02, INV-0016 or P1.
var codeName = regexp.MustCompile(`\b[A-Z]{1,5}-?\d{1,6}(?:-\d{1,6})*\b`)

// knownCodes removes identifiers that a source of this session contains: the
// digits in a name are not a figure. An unknown code stays and is checked.
func knownCodes(statement, shown string) string {
	return codeName.ReplaceAllStringFunc(statement, func(code string) string {
		for _, found := range codeName.FindAllString(shown, -1) {
			if found == code {
				return " "
			}
		}
		return code
	})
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
