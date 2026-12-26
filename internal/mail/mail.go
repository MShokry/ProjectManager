// Package mail turns an e-mail thread that the user opened into numbered
// sentences, and checks what the agent says about them. It has no network
// access and never runs the agent itself.
package mail

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits of one thread.
const (
	MaxMessages  = 400
	MaxSentences = 6000
	maxSentence  = 300
	// MaxRun is the most message text of one agent run.
	MaxRun = 40000
)

// Thread is what the extension read from the page.
type Thread struct {
	ID       string    `json:"id"` // the mail service's thread id, may be empty
	Subject  string    `json:"subject"`
	Messages []Message `json:"messages"`
}

// Message is one message as the page showed it.
type Message struct {
	ID          string   `json:"id"`
	From        string   `json:"from"`
	Date        string   `json:"date"`
	Text        string   `json:"text"` // quoted lines start with ">"
	Attachments []string `json:"attachments"`
}

// Sentence is one numbered sentence of a stored message.
type Sentence struct {
	Text   string `json:"t"`
	Quoted bool   `json:"q,omitempty"` // copied by a later sender, who could have edited it
}

// Stored is one cleaned message.
type Stored struct {
	Key         string     `json:"key"`
	From        string     `json:"from"`
	Date        string     `json:"date"`
	Attachments []string   `json:"attachments,omitempty"`
	Sentences   []Sentence `json:"sentences"`
	Read        bool       `json:"read"` // the agent has seen it
}

// Ref is the number of sentence j (from 0) of message i (from 0).
func Ref(i, j int) string { return fmt.Sprintf("m%d.%d", i+1, j+1) }

var (
	// A line that starts a copy of an older message inside a reply.
	history = regexp.MustCompile(`(?i)^\s*(-{2,}\s*(original message|forwarded message|الرسالة الأصلية).*|on .{6,200}wrote:|في .{6,200}(كتب|كتبت).{0,100}:?|from:\s.+|من:\s.+)\s*$`)
	header  = regexp.MustCompile(`(?i)^\s*(sent|to|cc|subject|date|تاريخ الإرسال|إلى|الموضوع|التاريخ):`)
	ends    = regexp.MustCompile(`[.!?؟。]+(\s+|$)`)
)

// printable drops control, direction and zero width characters, which can
// hide or reorder text.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if r == '\t' || r == '\u00a0' {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}

func line(s string, n int) string {
	s = strings.Join(strings.Fields(printable(s)), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// split cuts a text into sentences of at most maxSentence characters. A new
// line always ends a sentence.
func split(text string) []string {
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		for utf8.RuneCountInString(s) > maxSentence {
			r := []rune(s)
			cut := maxSentence
			for i := cut; i > maxSentence/2; i-- {
				if r[i] == ' ' {
					cut = i
					break
				}
			}
			out = append(out, strings.TrimSpace(string(r[:cut])))
			s = strings.TrimSpace(string(r[cut:]))
		}
		if s != "" {
			out = append(out, s)
		}
	}
	start := 0
	for _, m := range ends.FindAllStringIndex(text, -1) {
		add(text[start:m[1]])
		start = m[1]
	}
	add(text[start:])
	return out
}

func fold(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// Key identifies a message. A changed text gives a new key.
func Key(m Message) string {
	sum := sha256.Sum256([]byte(m.ID + "\x00" + fold(m.From) + "\x00" + fold(unquoted(m.Text))))
	return hex.EncodeToString(sum[:12])
}

func unquoted(text string) string {
	var b strings.Builder
	for _, l := range strings.Split(text, "\n") {
		if history.MatchString(l) {
			break
		}
		if !strings.HasPrefix(strings.TrimSpace(l), ">") {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

// Clean splits a thread into messages of numbered sentences. A quoted sentence
// that the thread already holds is left out, and so is a long sentence that is
// repeated, such as a signature or a disclaimer. removed counts both.
func Clean(t Thread, known []Stored) (out []Stored, removed int) {
	out = known
	seen := map[string]bool{}
	keys := map[string]bool{}
	total := 0
	for _, m := range out {
		keys[m.Key] = true
		for _, s := range m.Sentences {
			seen[fold(s.Text)] = true
			total++
		}
	}
	for _, m := range t.Messages {
		key := Key(m)
		if keys[key] || len(out) >= MaxMessages {
			continue
		}
		keys[key] = true
		s := Stored{Key: key, From: line(m.From, 120), Date: line(m.Date, 60)}
		for _, a := range m.Attachments {
			if a = line(a, 200); a != "" && len(s.Attachments) < 50 {
				s.Attachments = append(s.Attachments, a)
			}
		}
		copied := false
		for _, l := range strings.Split(printable(strings.ReplaceAll(m.Text, "\r", "")), "\n") {
			l = strings.TrimSpace(l)
			quoted := strings.HasPrefix(l, ">")
			l = strings.TrimSpace(strings.TrimLeft(l, "> "))
			if history.MatchString(l) {
				copied = true
				continue
			}
			if l == "" || copied && header.MatchString(l) {
				continue
			}
			quoted = quoted || copied
			for _, text := range split(l) {
				k := fold(text)
				if seen[k] && (quoted || utf8.RuneCountInString(k) >= 80) {
					removed++
					continue
				}
				if total >= MaxSentences {
					removed++
					continue
				}
				seen[k] = true
				total++
				s.Sentences = append(s.Sentences, Sentence{Text: text, Quoted: quoted})
			}
		}
		if len(s.Sentences) > 0 || len(s.Attachments) > 0 {
			out = append(out, s)
		}
	}
	return out, removed
}

// Batch writes the messages that the agent has not read, up to MaxRun
// characters. It returns the text and the messages that it holds.
func Batch(msgs []Stored) (string, []int) {
	var b strings.Builder
	var held []int
	for i := range msgs {
		if msgs[i].Read {
			continue
		}
		text := Format(msgs, i)
		if len(held) > 0 && utf8.RuneCountInString(b.String())+utf8.RuneCountInString(text) > MaxRun {
			break
		}
		b.WriteString(text)
		held = append(held, i)
	}
	return b.String(), held
}

// Format writes one message with its sentence numbers.
func Format(msgs []Stored, i int) string {
	m := msgs[i]
	var b strings.Builder
	fmt.Fprintf(&b, "\n=== message %d, from %s, %s ===\n", i+1, m.From, m.Date)
	for j, s := range m.Sentences {
		mark := ""
		if s.Quoted {
			mark = " (quoted copy)"
		}
		fmt.Fprintf(&b, "[%s]%s %s\n", Ref(i, j), mark, s.Text)
	}
	if len(m.Attachments) > 0 {
		fmt.Fprintf(&b, "attachments: %s\n", strings.Join(m.Attachments, "; "))
	}
	return b.String()
}
