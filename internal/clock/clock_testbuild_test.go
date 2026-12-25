//go:build pmtest

package clock

import "testing"

func TestTodayCanBeFixedInTestBuilds(t *testing.T) {
	t.Setenv("PM_TODAY", "2026-12-25")
	if got := Today(); got != "2026-12-25" {
		t.Fatal(got)
	}
}
