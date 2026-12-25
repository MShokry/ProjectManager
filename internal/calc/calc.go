// Package calc implements project calendar and exact decimal arithmetic.
package calc

import (
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"

	"projectmanager/internal/core"
)

type Calendar struct {
	Weekend  []int
	Holidays []string
}

func invalid(message string) error { return fmt.Errorf("%w: %s", core.ErrInvalid, message) }

func Add(date string, n int, unit string, cal Calendar) (string, error) {
	day, err := time.Parse(time.DateOnly, date)
	if err != nil || day.Year() == 0 {
		return "", invalid("date must be YYYY-MM-DD")
	}
	if n < -36600 || n > 36600 {
		return "", invalid("date offset is out of range")
	}
	switch unit {
	case "calendar":
		day = day.AddDate(0, 0, n)
	case "week":
		day = day.AddDate(0, 0, 7*n)
	case "month":
		first := day.AddDate(0, 0, 1-day.Day()).AddDate(0, n, 0)
		last := first.AddDate(0, 1, -1).Day()
		day = first.AddDate(0, 0, min(day.Day(), last)-1)
	case "business":
		weekend := cal.Weekend
		if weekend == nil {
			weekend = []int{5, 6}
		}
		skips := map[time.Weekday]bool{}
		for _, w := range weekend {
			if w < 0 || w > 6 {
				return "", invalid("invalid weekend weekday")
			}
			skips[time.Weekday(w)] = true
		}
		if len(skips) == 7 {
			return "", invalid("at least one weekday must be a working day")
		}
		holidays := map[string]bool{}
		for _, holiday := range cal.Holidays {
			holidays[holiday] = true
		}
		step := 1
		if n < 0 {
			step, n = -1, -n
		}
		for n > 0 {
			day = day.AddDate(0, 0, step)
			if !skips[day.Weekday()] && !holidays[day.Format(time.DateOnly)] {
				n--
			}
		}
	default:
		return "", invalid("unit must be calendar, business, week or month")
	}
	if day.Year() < 1 || day.Year() > 9999 {
		return "", invalid("calculated date is out of range")
	}
	return day.Format(time.DateOnly), nil
}

func Between(first, last string) (int, error) {
	a, e1 := time.Parse(time.DateOnly, first)
	b, e2 := time.Parse(time.DateOnly, last)
	if e1 != nil || e2 != nil {
		return 0, invalid("dates must be YYYY-MM-DD")
	}
	return int((b.Unix() - a.Unix()) / 86400), nil
}

var strictDecimal = regexp.MustCompile(`^[+-]?\d+(?:\.\d+)?$`)

func IsDecimal(s string) bool { return len(s) <= 100 && strictDecimal.MatchString(s) }

var digits = strings.NewReplacer("٠", "0", "١", "1", "٢", "2", "٣", "3", "٤", "4", "٥", "5", "٦", "6", "٧", "7", "٨", "8", "٩", "9",
	"۰", "0", "۱", "1", "۲", "2", "۳", "3", "۴", "4", "۵", "5", "۶", "6", "۷", "7", "۸", "8", "۹", "9", "٫", ".", "٬", ",", "−", "-")

func FoldDigits(s string) string { return digits.Replace(s) }

var numberPattern = regexp.MustCompile(`[+-]?(?:\d{1,3}(?:,\d{3})+|\d+)(?:\.\d+)?`)

func Numbers(text string) []string {
	nums := numberPattern.FindAllString(FoldDigits(text), -1)
	for i, s := range nums {
		nums[i] = strings.ReplaceAll(s, ",", "")
	}
	return nums
}

// A comma is accepted only between groups of three digits: "1,5" is not 15.
var grouped = regexp.MustCompile(`^[+-]?\d{1,3}(?:,\d{3})+(?:\.\d+)?$`)

func Decimal(s string) (*big.Rat, error) {
	s = FoldDigits(strings.TrimSpace(s))
	if grouped.MatchString(s) {
		s = strings.ReplaceAll(s, ",", "")
	}
	if !IsDecimal(s) {
		return nil, invalid("expected a decimal value")
	}
	r, _ := new(big.Rat).SetString(s)
	return r, nil
}

// DecimalText formats the exact result of finite decimal operations.
func DecimalText(n *big.Rat) string {
	if places, exact := n.FloatPrec(); exact {
		return n.FloatString(places)
	}
	return n.RatString()
}

func Calculate(op string, values []string, unit string, cal Calendar) (result, detail string, err error) {
	if len(values) == 0 || len(values) > 200 {
		return "", "", invalid("provide 1 to 200 inputs")
	}
	if op == "count" {
		result = strconv.Itoa(len(values))
		return result, "count of " + result + " references", nil
	}
	if op != "sum" && len(values) != 2 {
		return "", "", invalid("this operation requires two inputs")
	}
	if (op == "add" || op == "subtract") && (unit != "" || len(values[0]) == 10 && strings.Count(values[0], "-") == 2) {
		offset, e := strconv.Atoi(FoldDigits(values[1]))
		if e != nil {
			return "", "", invalid("date offset must be an integer")
		}
		if unit == "" {
			unit = "calendar"
		}
		sign := "+"
		signed := offset
		if op == "subtract" {
			sign, signed = "-", -offset
		}
		result, err = Add(values[0], signed, unit, cal)
		detail = fmt.Sprintf("%s %s %d %s = %s", values[0], sign, offset, unit, result)
		if unit == "business" && len(cal.Holidays) == 0 {
			detail += " (holidays not counted)"
		}
		return
	}
	switch op {
	case "days_between", "full_weeks_between", "compare_dates":
		days, e := Between(values[0], values[1])
		if e != nil {
			return "", "", e
		}
		if op == "full_weeks_between" {
			days /= 7
		}
		if op == "compare_dates" {
			// -1 means the first date is earlier, 0 equal, 1 later.
			days = max(-1, min(1, -days))
		}
		result = strconv.Itoa(days)
		return result, fmt.Sprintf("%s(%s, %s) = %s", op, values[0], values[1], result), nil
	}
	ns := make([]*big.Rat, len(values))
	for i, v := range values {
		ns[i], err = Decimal(v)
		if err != nil {
			return "", "", err
		}
	}
	out := new(big.Rat)
	switch op {
	case "sum", "add":
		for _, n := range ns {
			out.Add(out, n)
		}
	case "subtract":
		out.Sub(ns[0], ns[1])
	case "multiply":
		out.Mul(ns[0], ns[1])
	case "percent":
		out.Quo(out.Mul(ns[0], ns[1]), big.NewRat(100, 1))
	default:
		return "", "", invalid("unknown calculation operation")
	}
	result = DecimalText(out)
	return result, fmt.Sprintf("%s(%s) = %s", op, strings.Join(values, ", "), result), nil
}
