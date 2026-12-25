//go:build pmtest

package clock

import (
	"os"
	"time"
)

func testToday() string {
	date := os.Getenv("PM_TODAY")
	if _, err := time.Parse(time.DateOnly, date); err == nil {
		return date
	}
	return ""
}
