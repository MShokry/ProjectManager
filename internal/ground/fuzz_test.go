package ground

import (
	"strings"
	"testing"
	"unicode"
)

func FuzzSentences(f *testing.F) {
	for _, seed := range []string{"Dr. A. B. studied charter.pdf [c:1].", "The answer is no. The review was signed.[c:2]",
		"المسافة 500 م. ثم وصلت [c:3].", "| A. | B. | [c:1] |", "1. See (Node.js).\n2. Repeat? [r:1, c:2]", "\n\n!.)\n|"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > 1<<16 {
			t.Skip()
		}
		removeSpace := func(s string) string {
			return strings.Map(func(r rune) rune {
				if unicode.IsSpace(r) {
					return -1
				}
				return r
			}, s)
		}
		for _, b := range split(raw) {
			var joined strings.Builder
			units := sentences(b)
			if b.table && len(units) != 1 {
				t.Fatal("table row split")
			}
			for _, unit := range units {
				joined.WriteString(removeSpace(unit.raw))
			}
			if joined.String() != removeSpace(b.raw) {
				t.Fatalf("split lost text in %q: %q", b.raw, joined.String())
			}
		}
	})
}
