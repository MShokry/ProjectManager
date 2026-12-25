package ground

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"projectmanager/internal/core"
	"projectmanager/internal/server/fakestore"
)

func TestShortVerdictStaysWithItsReason(t *testing.T) {
	for _, c := range []struct{ raw, want string }{
		{"**No, not yet.** P1 is overdue [R].", "**No, not yet.** P1 is overdue [1]."},
		{"**No. Do not start work until the order is signed [R].**", "**No. Do not start work until the order is signed [1].**"},
		{"Yes. About 85,000 records is above the assumption [R].", "Yes. About 85,000 records is above the assumption [1]."},
		{"- Probably not. The notice period ran out [R].", "- Probably not. The notice period ran out [1]."},
		{"لا، لسه. الدفعة متأخرة [R].", "لا، لسه. الدفعة متأخرة [1]."},
		{"أيوة. العقد يسمح بذلك [R].", "أيوة. العقد يسمح بذلك [1]."},
	} {
		res := check(t, c.raw)
		if res.Answer != c.want || res.Removed != 0 {
			t.Errorf("%q: removed %d answer %q", c.raw, res.Removed, res.Answer)
		}
	}
}

func TestVerdictIsNoBackDoor(t *testing.T) {
	for _, raw := range []string{
		"Yes, the client accepted the delay claim. The fee is due [R].",
		"Yes, the client accepted the delay claim.\n\nThe fee is due [R].",
		"Yes, Omar agreed. The fee is due [R].",
		"No penalty applies here at all, ever. The fee is due [R].",
		"Yes, 5 days. The fee is due [R].",
		"No. The client accepted it. The fee is due [R].",
		"The fee is due [R]. No. Work may stop [R].",
		"Yes.\n\nThe fee is due [R].",
	} {
		res := check(t, raw)
		for _, gone := range []string{"Yes", "No", "accepted", "agreed", "penalty"} {
			if strings.Contains(res.Answer, gone) {
				t.Errorf("%q kept %q: %q", raw, gone, res.Answer)
			}
		}
	}
}

func TestTableHeaderStaysWithItsRows(t *testing.T) {
	for _, header := range []string{"| Payment | Amount (EGP) | Expected | What stands in the way |", "| | 120 TR on 31 Jan | 110 TR |"} {
		res := check(t, header+"\n|---|---|---|---|\n| P1 | is due [R] | soon | none |")
		if !strings.HasPrefix(res.Answer, header+"\n|---|") || res.Removed != 0 {
			t.Errorf("removed %d answer %q", res.Removed, res.Answer)
		}
		if res = check(t, "The fee is due [R].\n\n"+header+"\n|---|---|---|---|\n| P1 | no source | x | y |"); strings.Contains(res.Answer, "|") {
			t.Errorf("header without rows: %q", res.Answer)
		}
	}
}

func TestBoldMarksStayBalanced(t *testing.T) {
	res := check(t, "Send it with a copy by e-mail [R]\n**To:** Dr. Hala Mostafa [R]\n**By:** courier [R]")
	if strings.Count(res.Answer, "**") != 4 || !strings.Contains(res.Answer, "**To:** Dr. Hala") || !strings.Contains(res.Answer, "**By:** courier") {
		t.Errorf("%q", res.Answer)
	}
	for _, raw := range []string{
		"**The fee is due [R]. The client is happy.**",
		"**The client is happy. The fee is due [R].**",
		"The fee is due [R].\n**\nAnother line [R].",
	} {
		res := check(t, raw)
		for _, line := range strings.Split(res.Answer, "\n") {
			if strings.Count(line, "**")%2 != 0 || strings.TrimSpace(line) == "**" {
				t.Errorf("%q: %q", raw, res.Answer)
			}
		}
	}
	res = check(t, "By March two payments are due, totalling EGP 100 excl. VAT [R].")
	if !strings.HasPrefix(res.Answer, "By March") || res.Removed != 0 {
		t.Errorf("%q", res.Answer)
	}
}

// check runs an answer in which [R] cites a source that holds its numbers.
func check(t *testing.T, raw string) Result {
	t.Helper()
	ctx := context.Background()
	s := fakestore.New()
	p, _ := s.CreateProject(ctx, core.Project{Slug: "a", RootDir: "/a", Name: "A"})
	body := "P1 overdue 85,000 records, total 100, notice on 31 Jan."
	ref := fmt.Sprintf("c:%d", s.AddChunk(p.ID, "Plan", "p. 1", body))
	s.LogRetrievals(ctx, []core.Retrieval{{SessionID: "s", ProjectID: p.ID, Ref: ref, Text: body}})
	res, err := Check(ctx, s, "s", []int64{p.ID}, false, false, "", strings.ReplaceAll(raw, "[R]", "["+ref+"]"))
	if err != nil {
		t.Fatal(err)
	}
	return res
}
