package extract

import (
	"encoding/xml"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
)

type sheetStyles struct {
	date1904 bool
	formats  [][]numberFormat
}

func loadSheetStyles(a *archive, date1904 bool) (sheetStyles, error) {
	s := sheetStyles{date1904: date1904}
	if a.files["xl/styles.xml"] == nil {
		return s, nil
	}
	var ids []int
	custom := map[int][]numberFormat{}
	err := a.parse("xl/styles.xml", "styleSheet", func(d *xml.Decoder, root xml.StartElement) error {
		return visit(d, root, func(tag xml.StartElement) (bool, error) {
			switch tag.Name.Local {
			case "numFmt":
				code := attr(tag, "formatCode")
				if len(code) > 4096 || len(custom) >= 65536 {
					return false, errors.New("spreadsheet number formats exceed extraction limit")
				}
				if id, err := strconv.Atoi(attr(tag, "numFmtId")); err == nil {
					custom[id] = parseFormats(code)
				}
			case "cellXfs":
				return true, visit(d, tag, func(xf xml.StartElement) (bool, error) {
					if xf.Name.Local != "xf" {
						return false, nil
					}
					if len(ids) >= 65536 {
						return false, errors.New("too many spreadsheet cell formats")
					}
					id, _ := strconv.Atoi(attr(xf, "numFmtId"))
					ids = append(ids, id)
					return true, d.Skip()
				})
			}
			return false, nil
		})
	})
	if err != nil {
		return s, err
	}
	for _, id := range ids {
		formats, ok := custom[id]
		if !ok {
			formats = parseFormats(builtInNumberFormat(id))
			custom[id] = formats
		}
		s.formats = append(s.formats, formats)
	}
	return s, nil
}

type numberFormat struct {
	date, clock, elapsed             bool
	decimals, optional, percentCount int
	op                               string
	threshold                        float64
}

func parseFormats(code string) []numberFormat {
	var formats []numberFormat
	var format numberFormat
	var quoted, fraction, month bool
	finish := func() {
		format.date = format.date || month && !format.clock
		formats = append(formats, format)
		format = numberFormat{}
		fraction, month = false, false
	}
	for i := 0; i < len(code); i++ {
		ch := code[i]
		if ch == '"' {
			quoted = !quoted
			continue
		}
		if quoted {
			continue
		}
		switch ch {
		case '\\', '_', '*':
			i++
		case ';':
			finish()
			if len(formats) == 3 {
				return formats
			} // the fourth section formats text
		case '[':
			end := strings.IndexByte(code[i+1:], ']')
			if end < 0 {
				return nil
			}
			token := strings.ToLower(code[i+1 : i+1+end])
			switch token {
			case "h", "hh", "m", "mm", "s", "ss":
				format.elapsed, format.clock = true, true
			default:
				value := strings.TrimLeft(token, "<=>")
				if len(value) < len(token) {
					if threshold, err := strconv.ParseFloat(value, 64); err == nil {
						format.op, format.threshold = token[:len(token)-len(value)], threshold
					}
				}
			}
			i += end + 1
		case 'd', 'D', 'y', 'Y':
			format.date = true
		case 'h', 'H', 's', 'S':
			format.clock = true
		case 'm', 'M':
			month = true
		case '%':
			format.percentCount++
		case '.':
			fraction = true
		case '0', '#', '?':
			if fraction && format.decimals < 15 {
				format.decimals++
				if ch != '0' {
					format.optional++
				} else {
					format.optional = 0
				}
			}
		}
	}
	finish()
	return formats
}

func selectFormat(formats []numberFormat, value float64) numberFormat {
	if len(formats) == 0 {
		return numberFormat{}
	}
	conditional := false
	for _, f := range formats {
		conditional = conditional || f.op != ""
	}
	if conditional {
		for _, f := range formats {
			match := false
			switch f.op {
			case "":
				match = true
			case "<":
				match = value < f.threshold
			case "<=":
				match = value <= f.threshold
			case "=":
				match = value == f.threshold
			case "<>":
				match = value != f.threshold
			case ">":
				match = value > f.threshold
			case ">=":
				match = value >= f.threshold
			}
			if match {
				return f
			}
		}
		return numberFormat{}
	}
	switch {
	case value < 0 && len(formats) > 1:
		return formats[1]
	case value == 0 && len(formats) > 2:
		return formats[2]
	default:
		return formats[0]
	}
}

func builtInNumberFormat(id int) string {
	switch id {
	case 9:
		return "0%"
	case 10:
		return "0.00%"
	case 14, 15, 16, 17, 27, 28, 29, 30, 31, 34, 35, 36, 50, 51, 52, 53, 54, 57, 58:
		return "yyyy-mm-dd"
	case 18, 20, 32, 55:
		return "hh:mm"
	case 19, 21, 33, 45, 56:
		return "hh:mm:ss"
	case 22:
		return "yyyy-mm-dd hh:mm"
	case 46:
		return "[h]:mm:ss"
	case 47:
		return "mm:ss.0"
	}
	return ""
}

func (s sheetStyles) format(raw, style string) string {
	index, err := strconv.Atoi(style)
	if style == "" {
		index, err = 0, nil
	}
	if err != nil || index < 0 || index >= len(s.formats) {
		return raw
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return raw
	}
	f := selectFormat(s.formats[index], value)
	if f.percentCount > 0 {
		percent := value * math.Pow(100, float64(f.percentCount))
		if math.IsInf(percent, 0) {
			return raw
		}
		number := strconv.FormatFloat(percent, 'f', f.decimals, 64)
		for n := 0; n < f.optional && strings.HasSuffix(number, "0"); n++ {
			number = strings.TrimSuffix(number, "0")
		}
		return strings.TrimSuffix(number, ".") + strings.Repeat("%", f.percentCount)
	}
	if !f.date && !f.clock || math.Abs(value) > 3_000_000 {
		return raw
	}
	day, fraction := math.Floor(value), value-math.Floor(value)
	date := time.Date(1899, 12, 31, 0, 0, 0, 0, time.UTC)
	switch {
	case s.date1904:
		date = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	case day >= 60:
		// Excel reserves serial 60 for the nonexistent 1900-02-29.
		day--
	}
	date = date.AddDate(0, 0, int(day))
	if f.elapsed {
		seconds := math.Abs(value) * 86400
		hours := int64(seconds / 3600)
		seconds -= float64(hours) * 3600
		minutes := int64(seconds) / 60
		seconds -= float64(minutes) * 60
		sign := ""
		if value < 0 {
			sign = "-"
		}
		return sign + "PT" + strconv.FormatInt(hours, 10) + "H" + strconv.FormatInt(minutes, 10) + "M" +
			strconv.FormatFloat(seconds, 'f', f.decimals, 64) + "S"
	}
	if !f.clock {
		return date.Format(time.DateOnly)
	}
	// Round binary serials to the displayed precision, including midnight rollover.
	precision := min(f.decimals, 9)
	unit := time.Second / time.Duration(math.Pow10(precision))
	elapsed := time.Duration(math.Round(fraction*float64(24*time.Hour)/float64(unit))) * unit
	stamp := date.Add(elapsed)
	clock := stamp.Format(time.TimeOnly)
	if precision > 0 {
		clock += stamp.Format("." + strings.Repeat("0", precision))
	}
	if f.date {
		return stamp.Format(time.DateOnly) + "T" + clock
	}
	return clock
}
