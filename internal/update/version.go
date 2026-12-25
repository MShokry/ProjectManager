package update

import (
	"regexp"
	"strings"
)

var semver = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)
var digits = regexp.MustCompile(`^[0-9]+$`)

func parseVersion(v string) []string {
	m := semver.FindStringSubmatch(v)
	if m != nil {
		for _, part := range strings.Split(m[4], ".") {
			if len(part) > 1 && part[0] == '0' && digits.MatchString(part) {
				return nil
			}
		}
	}
	return m
}

func ValidVersion(v string) bool { return len(v) <= 100 && parseVersion(v) != nil }

func compareNumber(a, b string) int {
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	return strings.Compare(a, b)
}

func newer(a, b string) bool {
	x, y := parseVersion(a), parseVersion(b)
	if x == nil || y == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		if n := compareNumber(x[i], y[i]); n != 0 {
			return n > 0
		}
	}
	if x[4] == "" || y[4] == "" {
		return x[4] == "" && y[4] != ""
	}
	xp, yp := strings.Split(x[4], "."), strings.Split(y[4], ".")
	for i := range min(len(xp), len(yp)) {
		a, b := xp[i], yp[i]
		if a == b {
			continue
		}
		an, bn := digits.MatchString(a), digits.MatchString(b)
		switch {
		case an && bn:
			return compareNumber(a, b) > 0
		case an != bn:
			return bn
		default:
			return a > b
		}
	}
	return len(xp) > len(yp)
}
