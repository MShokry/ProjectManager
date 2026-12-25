package ground

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"projectmanager/internal/core"
	"projectmanager/internal/server/fakestore"
)

func ptr(s string) *string { return &s }

func TestCheck(t *testing.T) {
	ctx := context.Background()
	s := fakestore.New()
	a, _ := s.CreateProject(ctx, core.Project{Slug: "a", RootDir: "/a", Name: "A"})
	b, _ := s.CreateProject(ctx, core.Project{Slug: "b", RootDir: "/b", Name: "B"})
	c1 := s.AddChunk(a.ID, "Plan", "p. 1", "Go live is 3 March 2026. Budget is 1,200 SAR.")
	c2 := s.AddChunk(a.ID, "خطة", "p. 2", "الميزانية ١٢٠٠ ريال والتسليم في ١٥ مايو")
	other := s.AddChunk(b.ID, "Other", "p. 1", "Secret of project B 99")
	unseen := s.AddChunk(a.ID, "Unseen", "p. 9", "never shown")
	gone := s.AddChunk(a.ID, "Gone", "p. 3", "removed later")
	r, _ := s.CreateRecord(ctx, a.ID, core.RecordPatch{Kind: ptr("task"), Title: ptr("Order servers")})

	body := map[int64]string{}
	for _, c := range s.ChunkList {
		body[c.ID] = c.Body
	}
	log := func(ref, text string) {
		s.LogRetrievals(ctx, []core.Retrieval{{SessionID: "s", ProjectID: a.ID, Ref: ref, Text: text}})
	}
	for _, id := range []int64{c1, c2, other, gone} {
		log(fmt.Sprintf("c:%d", id), body[id])
	}
	log(fmt.Sprintf("r:%d", r.ID), "Order servers, status todo")
	s.RemoveChunk(gone)

	C := func(id int64) string { return fmt.Sprintf("[c:%d]", id) }
	R := fmt.Sprintf("[r:%d]", r.ID)

	tests := []struct {
		name, raw       string
		proposed        bool
		status          string
		removed, cites  int
		contains, lacks string
		warning         bool
	}{
		{name: "grounded", raw: "Budget is 1200 SAR " + C(c1) + ".", status: Grounded, cites: 1, contains: "SAR [1]."},
		{name: "made-up ref", raw: "It rains [c:99999].", status: Refused, removed: 1},
		{name: "not retrieved", raw: "Never " + C(unseen) + ".", status: Refused, removed: 1},
		{name: "other project", raw: "Secret 99 " + C(other) + ".", status: Refused, removed: 1},
		{name: "deleted source", raw: "Old " + C(gone) + ".", status: Refused, removed: 1},
		{name: "no ref", raw: "The project is fine.", status: Refused, removed: 1},
		{name: "mixed blocks", raw: "Budget is 1200 " + C(c1) + ".\n\nEveryone is happy.", status: Partial, removed: 1, cites: 1, lacks: "happy"},
		{name: "invalid ref dropped from kept block", raw: "Budget is 1200 " + C(c1) + " [c:424242].", status: Grounded, cites: 1, lacks: "424242"},
		{name: "grouped refs", raw: fmt.Sprintf("Servers and budget [c:%d, r:%d].", c1, r.ID), status: Grounded, cites: 2, contains: "[1][2]"},
		{name: "table", raw: "| Item | Value |\n|---|---|\n| Budget | 1200 " + C(c1) + " |\n| Risk | none |", status: Partial, removed: 1, cites: 1, contains: "| Item | Value |", lacks: "Risk"},
		{name: "table without rows", raw: "Intro:\n\n| Item | Value |\n|---|---|\n| Risk | none |\n\nBudget 1200 " + C(c1), status: Partial, removed: 1, cites: 1, lacks: "Item"},
		{name: "empty heading dropped", raw: "## Budget\nIt is 1200 " + C(c1) + "\n\n## Risks\nNothing to worry.", status: Partial, removed: 1, cites: 1, contains: "## Budget", lacks: "## Risks"},
		{name: "intro dropped", raw: "Open tasks:\n- servers are fine", status: Refused, removed: 1},
		{name: "intro kept", raw: "Open tasks:\n- Order servers " + R, status: Grounded, cites: 1, contains: "Open tasks:\n- Order servers [1]"},
		{name: "list numbers are not facts", raw: "1. Order servers " + R + "\n2. Order servers " + R, status: Grounded, cites: 1},
		{name: "missing line", raw: "Budget 1200 " + C(c1) + "\nMissing: the vendor name.", status: Grounded, cites: 1, contains: "Missing:"},
		{name: "missing line with a ref", raw: "Budget 1200 " + C(c1) + "\nMissing: who pays the 1200 " + C(c1), status: Grounded, cites: 1, contains: "Missing: who pays the 1200"},
		{name: "only missing", raw: "Missing: everything.", status: Refused},
		{name: "number mismatch", raw: "Budget is 5000 SAR " + C(c1), status: Partial, cites: 1, warning: true},
		{name: "date forms", raw: "Go live is 2026-03-03 " + C(c1), status: Grounded, cites: 1},
		{name: "wrong month", raw: "Go live is 3 April 2026 " + C(c1), status: Partial, cites: 1, warning: true},
		{name: "Arabic digits", raw: "Budget is 1200, delivery 15 May " + C(c2), status: Grounded, cites: 1},
		{name: "Arabic answer", raw: "الميزانية ١٬٢٠٠ ريال " + C(c1), status: Grounded, cites: 1},
		{name: "not found", raw: " NOT_FOUND\n", status: NotFound},
		{name: "empty", raw: "  ", status: Refused},
		{name: "fake numbering", raw: "Trust me [1].", status: Refused, removed: 1},
		{name: "approval kept", raw: "The proposal is awaiting approval.", proposed: true, status: Grounded},
		{name: "approval arabic", raw: "اقترحت المهمة وهي بانتظار الموافقة.", proposed: true, status: Grounded},
		{name: "English paragraph", raw: "A fabricated claim. Budget is 1200 " + C(c1) + ".", status: Partial, removed: 1, cites: 1, lacks: "fabricated"},
		{name: "Arabic terminators", raw: "المشروع مكتمل؟ الميزانية ١٢٠٠۔ " + C(c2) + " التسليم غداً!", status: Partial, removed: 2, cites: 1, contains: "١٢٠٠۔ [1]", lacks: "غداً"},
		{name: "mixed newline and post-terminator ref", raw: "Budget is 1200! " + C(c1) + "\nموعد مجهول\nالتسليم في ١٥ مايو " + C(c2), status: Partial, removed: 1, cites: 2, lacks: "مجهول"},
		{name: "dates decimals initials URLs and abbreviations", raw: "1. Dr. A. B. visited https://example.com/a.b?q=a!b on 3.3.2026, e.g. today, see example.com " + C(c1) + ".", status: Grounded, cites: 1, contains: "1. Dr. A. B."},
		{name: "long structural labels need refs", raw: "## The work will all be complete before we start\nThere are 99 in the list:\nBudget 1200 " + C(c1), status: Partial, removed: 2, cites: 1, lacks: "before we start"},
		{name: "cited heading", raw: "## 1200 SAR " + C(c1) + "\nBudget " + C(c1), status: Grounded, cites: 1, contains: "## 1200"},
		{name: "missing line as-is", raw: "Budget " + C(c1) + "\nMissing: 12 or ١٢٠٠   [12].", status: Grounded, cites: 1, contains: "Missing: 12 or ١٢٠٠   [12]."},
		{name: "unsupported missing digits", raw: "Budget " + C(c1) + "\nMissing: 888 details.", status: Partial, removed: 1, cites: 1, lacks: "888"},
		{name: "offer kept", raw: "Would you like me to propose tasks?", status: Grounded, contains: "propose tasks"},
		{name: "unverified approval claims", raw: "All milestones passed and the proposal is awaiting approval. The proposal is awaiting approval.", proposed: true, status: Partial, removed: 1, lacks: "milestones"},
		{name: "digit in approval sentence", raw: "Proposal 2 is awaiting approval.", proposed: true, status: Refused, removed: 1},
		{name: "list structure survives removal", raw: "- An unverified claim. Budget " + C(c1), status: Partial, removed: 1, cites: 1, contains: "- Budget"},
		{name: "one cited table row", raw: "| Item | Value |\n|---|---|\n| Dr. Ali | Approved. Signed " + C(c1) + " |", status: Grounded, cites: 1, contains: "| Dr. Ali | Approved. Signed [1] |"},
		{name: "table without leading pipes", raw: "Name | Comment\n--- | ---\nDr. Ali | Approved. Signed " + C(c1), status: Grounded, cites: 1, contains: "| Dr. Ali | Approved. Signed [1]"},
		{name: "uncited table row removed whole", raw: "| Dr. Ali | Approved. Signed |\nBudget " + C(c1), status: Partial, removed: 1, cites: 1, lacks: "Approved"},
		{name: "dots inside tokens", raw: "See charter.pdf for Node.js v2.4.1 and e-mail ahmed@acme.sa " + C(c1) + ".", status: Partial, cites: 1, warning: true, contains: "charter.pdf for Node.js v2.4.1 and e-mail ahmed@acme.sa"},
		{name: "no before a new sentence", raw: "The answer is no. The budget " + C(c1) + ".", status: Partial, removed: 1, cites: 1, lacks: "answer"},
		{name: "no before a digit", raw: "See item no. 1200 " + C(c1) + ".", status: Grounded, cites: 1, contains: "item no. 1200"},
		{name: "single capital at sentence end", raw: "Go with Plan B. The budget " + C(c1) + ".", status: Partial, removed: 1, cites: 1, lacks: "Plan B"},
		{name: "etc before a new sentence", raw: "Cancel switches, cables, etc. The budget " + C(c1) + ".", status: Partial, removed: 1, cites: 1, lacks: "cancel"},
		{name: "Arabic abbreviated unit", raw: "المسافة 500 م. ثم الميزانية " + C(c2) + ".", status: Partial, removed: 1, cites: 1, lacks: "500"},
		{name: "initial before surname with title", raw: "Ask Dr. A. Smith " + C(c1) + ".", status: Grounded, cites: 1, contains: "Dr. A. Smith"},
		{name: "quote and bracket closers", raw: `(Unverified.)“Unverified.”Budget ` + C(c1) + ".", status: Partial, removed: 2, cites: 1, lacks: "Unverified"},
		{name: "adjacent reference group", raw: "Budget." + C(c1) + " Unknown.", status: Partial, removed: 1, cites: 1, lacks: "Unknown"},

		{name: "approval without proposal", raw: "It is waiting for approval.", status: Refused, removed: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := Check(ctx, s, "s", []int64{a.ID}, false, tt.proposed, "Where is the value 12?", tt.raw)
			if err != nil {
				t.Fatal(err)
			}
			if res.Status != tt.status || res.Removed != tt.removed || len(res.Citations) != tt.cites {
				t.Fatalf("got %s removed=%d cites=%d answer=%q", res.Status, res.Removed, len(res.Citations), res.Answer)
			}
			if tt.contains != "" && !strings.Contains(res.Answer, tt.contains) {
				t.Errorf("answer %q lacks %q", res.Answer, tt.contains)
			}
			if tt.lacks != "" && strings.Contains(res.Answer, tt.lacks) {
				t.Errorf("answer %q contains %q", res.Answer, tt.lacks)
			}
			warned := len(res.Citations) > 0 && res.Citations[0].Warning == WarnNumber
			if warned != tt.warning {
				t.Errorf("warning = %v, want %v", warned, tt.warning)
			}
		})
	}
	repeated, err := Check(ctx, s, "s", []int64{a.ID}, false, false, "",
		"Budget is 1200 "+C(c1)+". Budget is 999 "+C(c1)+".")
	if err != nil || repeated.Status != Partial || len(repeated.Citations) != 2 || repeated.Citations[0].Warning != "" || repeated.Citations[1].Warning != WarnNumber {
		t.Fatalf("warnings must be local to the citation occurrence: %+v %v", repeated, err)
	}
	res, _ := Check(ctx, s, "another-session", []int64{a.ID}, false, false, "", "Budget "+C(c1))
	if res.Status != Refused {
		t.Errorf("ref from another session accepted: %s", res.Status)
	}
}

func TestBoldLinesAreHeadings(t *testing.T) {
	store := fakestore.New()
	project, err := store.CreateProject(context.Background(), core.Project{Name: "P", Slug: "p", RootDir: "/p"})
	if err != nil {
		t.Fatal(err)
	}
	chunk := store.AddChunk(project.ID, "Plan", "p. 1", "The review is planned.")
	ref := fmt.Sprintf("c:%d", chunk)
	if err := store.LogRetrievals(context.Background(), []core.Retrieval{{SessionID: "s", ProjectID: project.ID, Ref: ref, Text: "The review is planned."}}); err != nil {
		t.Fatal(err)
	}
	line := "- The review is planned [" + ref + "]."
	raw := "**Raise**\n" + line + "\n\n**Decisions to get**\n" + line + "\n\n**What could hurt you:**\n" + line + "\n\n**Before the meeting**\n" + line + "\n\n**Empty part**"
	res, err := Check(context.Background(), store, "s", []int64{project.ID}, false, false, "", raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"**Raise**", "**Decisions to get**", "**What could hurt you:**", "**Before the meeting**"} {
		if !strings.Contains(res.Answer, want) {
			t.Error("lost", want)
		}
	}
	if res.Removed != 0 || strings.Contains(res.Answer, "Empty part") || res.Status != Grounded {
		t.Fatalf("%s removed %d:\n%s", res.Status, res.Removed, res.Answer)
	}
	// A bold statement with a number is still a statement and needs a source.
	res, err = Check(context.Background(), store, "s", []int64{project.ID}, false, false, "", "**Pay 500 now**\n"+line)
	if err != nil || res.Removed != 1 {
		t.Fatal(res, err)
	}
}
