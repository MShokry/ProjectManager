package calc

import "testing"

func TestDates(t *testing.T) {
	cal := Calendar{Weekend: []int{5, 6}}
	for _, c := range []struct {
		date string
		n    int
		unit string
		want string
	}{
		{"2026-09-06", 10, "calendar", "2026-09-16"}, {"2026-09-10", 14, "calendar", "2026-09-24"},
		{"2026-09-24", 30, "calendar", "2026-10-24"}, {"2026-09-24", 150, "calendar", "2027-02-21"},
		{"2026-09-24", 180, "calendar", "2027-03-23"}, {"2027-03-23", 12, "month", "2028-03-23"},
		{"2027-03-23", 30, "calendar", "2027-04-22"}, {"2027-02-21", -60, "calendar", "2026-12-23"},
		{"2026-11-22", 10, "business", "2026-12-06"}, {"2027-03-23", -10, "business", "2027-03-09"},
		{"2026-01-31", 1, "month", "2026-02-28"}, {"2028-01-31", 1, "month", "2028-02-29"},
		{"2026-12-25", 2, "week", "2027-01-08"},
	} {
		if got, err := Add(c.date, c.n, c.unit, cal); err != nil || got != c.want {
			t.Errorf("%s %d %s = %q %v, want %s", c.date, c.n, c.unit, got, err, c.want)
		}
	}
	// A holiday is not a business day.
	cal.Holidays = []string{"2026-11-23"}
	if got, _ := Add("2026-11-22", 1, "business", cal); got != "2026-11-24" {
		t.Error(got)
	}
}
