// Package textnorm applies the same token normalization to the index and query.
package textnorm

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Token captures its original bounds, measured in runes.
type Token struct {
	Text       string
	Start, End int
}

var prefixes = []string{"وال", "بال", "كال", "فال", "لل", "ال"}

// Tokens preserves source offsets through compatibility expansions and combining
// sequences. Punctuation and whitespace delimit words.
func Tokens(s string) []Token {
	var tokens []Token
	var word strings.Builder
	start, end, offset := 0, 0, 0
	flush := func() {
		if word.Len() == 0 {
			return
		}
		t := word.String()
		for _, prefix := range prefixes {
			rest, ok := strings.CutPrefix(t, prefix)
			if ok && utf8.RuneCountInString(rest) >= 3 && strings.IndexFunc(rest, func(r rune) bool {
				return !unicode.IsLetter(r)
			}) < 0 {
				t = rest
				break
			}
		}
		tokens = append(tokens, Token{t, start, end})
		word.Reset()
	}
	for len(s) > 0 {
		n := norm.NFKC.NextBoundaryInString(s, true)
		if n <= 0 {
			n = len(s)
		}
		segment := s[:n]
		next := offset + utf8.RuneCountInString(segment)
		first, _ := utf8.DecodeRuneInString(segment)
		if first >= 0xfe70 && first <= 0xfe7f {
			// The compatibility decomposition of an Arabic mark in
			// presentation form can introduce a synthetic space.
			if word.Len() != 0 {
				end = next
			}
			offset, s = next, s[n:]
			continue
		}
		for _, r := range norm.NFKC.String(segment) {
			switch r {
			case 'أ', 'إ', 'آ', 'ٱ':
				r = 'ا'
			case 'ى', 'ئ':
				r = 'ي'
			case 'ة':
				r = 'ه'
			case 'ؤ':
				r = 'و'
			}
			switch {
			case r >= '٠' && r <= '٩':
				r = '0' + r - '٠'
			case r >= '۰' && r <= '۹':
				r = '0' + r - '۰'
			}
			switch {
			case r == 'ـ' || (unicode.IsMark(r) && r >= 0x0610 && r <= 0x08ff):
				if word.Len() != 0 {
					end = next
				}
			case unicode.IsLetter(r), unicode.IsNumber(r), unicode.Is(unicode.Co, r):
				if word.Len() == 0 {
					start = offset
				}
				end = next
				word.WriteRune(unicode.ToLower(r))
			case unicode.IsMark(r):
				if word.Len() != 0 {
					end = next
					word.WriteRune(r)
				}
			default:
				flush()
			}
		}
		offset, s = next, s[n:]
	}
	flush()
	return tokens
}

func Normalize(s string) string {
	tokens := Tokens(s)
	words := make([]string, len(tokens))
	for i, token := range tokens {
		words[i] = token.Text
	}
	return strings.Join(words, " ")
}
