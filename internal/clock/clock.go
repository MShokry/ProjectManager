package clock

import "time"

func Today() string {
	if date := testToday(); date != "" {
		return date
	}
	return time.Now().Format(time.DateOnly)
}
