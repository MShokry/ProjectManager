package store

import (
	"testing"

	"projectmanager/internal/core"
)

func TestReportedDoneIsNotAcceptedUnseen(t *testing.T) {
	for _, tt := range []struct {
		name, group, kind, status, done, quote string
		want                                   bool
	}{
		{"handed over", "duties", "obligation", "", "", "Performance bond and insurance policy were handed over on 20 September 2026.", true},
		{"arabic", "duties", "obligation", "", "", "تم تسليم خطاب الضمان", true},
		{"already recorded", "duties", "obligation", "met", "2026-09-20", "handed over on 20 September 2026", false},
		{"contract duty", "duties", "obligation", "", "", "shall be handed over within 15 days after signature", false},
		{"invoice received is not paid", "payments", "payment", "", "", "invoice approved on 18 November 2026", false},
		{"paid", "payments", "payment", "", "", "The advance was paid on 10 September 2026", true},
		{"term", "terms", "term", "", "", "signed on 6 September 2026", false},
	} {
		item := core.SetupItem{Group: tt.group}
		item.Fields.Kind, item.Fields.Status, item.Fields.DoneOn = ptr(tt.kind), ptr(tt.status), ptr(tt.done)
		item.Evidence = []core.SetupEvidence{{Ref: "c:1", Quote: tt.quote}}
		if got := reportedDone(&item); got != tt.want {
			t.Errorf("%s: %v", tt.name, got)
		}
	}
}
