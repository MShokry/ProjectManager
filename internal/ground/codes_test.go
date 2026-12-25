package ground

import "testing"

func TestIdentifiersAreNotFigures(t *testing.T) {
	shown := "Change request CR-03, invoice INV-0016, risk R-02. Price EGP 640,000."
	for _, tt := range []struct {
		statement, source string
		want              bool
	}{
		{"CR-03 needs a signed order.", "No variation without a signed order.", true},
		{"CR-07 needs a signed order.", "No variation without a signed order.", false},
		{"CR-03 costs EGP 700,000.", "No variation without a signed order.", false},
		{"INV-0016 is unpaid since 5 May.", "unpaid", false},
		{"EGP640 is the price.", "nothing", false},
	} {
		if got := numbersSupported(knownCodes(tt.statement, shown), tt.source); got != tt.want {
			t.Errorf("%q: %v, want %v", tt.statement, got, tt.want)
		}
	}
}
