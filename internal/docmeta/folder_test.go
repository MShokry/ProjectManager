package docmeta

import (
	"testing"

	"projectmanager/internal/core"
)

func TestFolderHelpsToFindTheType(t *testing.T) {
	for _, tt := range []struct{ path, body, want string }{
		{"invoices/INV-0016.txt", "Invoice INV-0016\nPayment status: UNPAID", "payment"},
		{"INV-0016.txt", "Amount 5", "unknown"},
		{"boq/Bill of quantities.xlsx", "Item code", "budget"},
		{"contracts/2026-12-20 progress meeting.docx", "Progress meeting no. 3", "minutes"},
		{"فواتير/16.txt", "فاتورة رقم 16", "payment"},
	} {
		meta, _ := Identify(core.Document{RelPath: tt.path, Title: "x"}, []core.Chunk{{Body: tt.body}})
		if meta.Type != tt.want {
			t.Errorf("%s: %s, want %s", tt.path, meta.Type, tt.want)
		}
	}
}

func TestOnlyReplaceableDocumentsFormADateSeries(t *testing.T) {
	series := func(path, body string) string {
		_, s := Identify(core.Document{RelPath: path, Title: "x"}, []core.Chunk{{Body: body}})
		return s
	}
	if series("2026-05-01 site minutes.txt", "attendees") == series("2026-05-08 site minutes.txt", "attendees") {
		t.Error("newer minutes must not make older ones outdated")
	}
	if series("Project schedule 2026-05-01.csv", "start finish") != series("Project schedule 2026-06-01.csv", "start finish") {
		t.Error("a newer schedule must replace the older one")
	}
	if series("Minutes 2026-05-01 rev 1.txt", "attendees") != series("Minutes 2026-05-01 rev 2.txt", "attendees") {
		t.Error("a new revision of the same minutes must replace the older one")
	}
}
