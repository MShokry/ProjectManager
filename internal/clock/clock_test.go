//go:build !pmtest

package clock

import "testing"

func TestReleaseBuildsIgnorePMToday(t *testing.T) {
	t.Setenv("PM_TODAY", "2000-01-01")
	if got := Today(); got == "2000-01-01" {
		t.Fatal(got)
	}
}
