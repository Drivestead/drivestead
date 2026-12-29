package importer

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Date orders for numeric dates such as 03/04/2024.
const (
	OrderAuto = "auto"
	OrderMDY  = "mdy"
	OrderDMY  = "dmy"
)

// Decimal separators.
const (
	DecimalAuto  = "auto"
	DecimalDot   = "dot"
	DecimalComma = "comma"
)

// Date is a calendar date with an optional wall-clock time, as written in
// the file. It has no zone: the importer applies the user's time zone.
type Date struct {
	Y, M, D      int
	HasTime      bool
	Hour, Min, S int
}

// String formats the date as YYYY-MM-DD.
func (d Date) String() string {
	return time.Date(d.Y, time.Month(d.M), d.D, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
}

// In returns the instant in loc. Dates without a time are placed at noon,
// so a time-zone change never moves them to a different day.
func (d Date) In(loc *time.Location) time.Time {
	if !d.HasTime {
		return time.Date(d.Y, time.Month(d.M), d.D, 12, 0, 0, 0, loc)
	}
	return time.Date(d.Y, time.Month(d.M), d.D, d.Hour, d.Min, d.S, 0, loc)
}

var (
	// 2024-01-31, 2024/01/31, 2024.01.31, optionally followed by a time.
	isoDateRe = regexp.MustCompile(`^(\d{4})[-/.](\d{1,2})[-/.](\d{1,2})(?:[ T](.*))?$`)
	// 1/31/2024, 31.01.24, 31-01-2024, optionally followed by a time.
	numDateRe = regexp.MustCompile(`^(\d{1,2})([-/.])(\d{1,2})[-/.](\d{2}|\d{4})(?:[ T,]+(.*))?$`)
	timeRe    = regexp.MustCompile(`^(\d{1,2}):(\d{2})(?::(\d{2})(?:\.\d+)?)?\s*([AaPp]\.?[Mm]\.?)?\s*(Z|[+-]\d{2}:?\d{2})?$`)
)

// dateParts reports the first two numeric fields of a day-first-or-month-first
// date, or ok=false for ISO or unparseable values.
func dateParts(s string) (a, b int, sep string, ok bool) {
	m := numDateRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, 0, "", false
	}
	a, _ = strconv.Atoi(m[1])
	b, _ = strconv.Atoi(m[3])
	return a, b, m[2], true
}

// DetectDateOrder looks at every date in a column. A first field above 12
// proves day-first; a second field above 12 proves month-first. Dotted dates
// (31.01.2024) are day-first by convention. If nothing proves either, the
// result is month-first and ambiguous is true.
func DetectDateOrder(values []string) (order string, ambiguous bool) {
	dmy, mdy, dotted, numeric := false, false, 0, 0
	for _, v := range values {
		a, b, sep, ok := dateParts(v)
		if !ok {
			continue
		}
		numeric++
		if sep == "." {
			dotted++
		}
		if a > 12 {
			dmy = true
		}
		if b > 12 {
			mdy = true
		}
	}
	switch {
	case numeric == 0:
		return OrderMDY, false
	case dmy && !mdy:
		return OrderDMY, false
	case mdy && !dmy:
		return OrderMDY, false
	case dotted == numeric:
		return OrderDMY, false
	}
	return OrderMDY, true
}

// ParseDate parses ISO dates and numeric dates in the given order, with an
// optional time (24-hour or AM/PM). A trailing zone offset is ignored: the
// wall-clock time is kept as written.
func ParseDate(s, order string) (Date, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Date{}, errors.New("date is missing")
	}
	var d Date
	var rest string
	if m := isoDateRe.FindStringSubmatch(s); m != nil {
		d.Y, _ = strconv.Atoi(m[1])
		d.M, _ = strconv.Atoi(m[2])
		d.D, _ = strconv.Atoi(m[3])
		rest = m[4]
	} else if m := numDateRe.FindStringSubmatch(s); m != nil {
		a, _ := strconv.Atoi(m[1])
		b, _ := strconv.Atoi(m[3])
		if order == OrderDMY {
			d.D, d.M = a, b
		} else {
			d.M, d.D = a, b
		}
		d.Y, _ = strconv.Atoi(m[4])
		if len(m[4]) == 2 {
			// Two-digit years: 00-69 are 2000s, 70-99 are 1900s.
			if d.Y < 70 {
				d.Y += 2000
			} else {
				d.Y += 1900
			}
		}
		rest = m[5]
	} else {
		return Date{}, errors.New("unrecognized date: " + truncate(s, 40))
	}
	if d.M < 1 || d.M > 12 || d.D < 1 || d.D > 31 || d.Y < 1900 || d.Y > 2200 {
		return Date{}, errors.New("invalid date: " + truncate(s, 40))
	}
	if t := time.Date(d.Y, time.Month(d.M), d.D, 0, 0, 0, 0, time.UTC); t.Day() != d.D {
		return Date{}, errors.New("invalid date: " + truncate(s, 40))
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return d, nil
	}
	tm := timeRe.FindStringSubmatch(rest)
	if tm == nil {
		return Date{}, errors.New("unrecognized time: " + truncate(rest, 40))
	}
	d.Hour, _ = strconv.Atoi(tm[1])
	d.Min, _ = strconv.Atoi(tm[2])
	if tm[3] != "" {
		d.S, _ = strconv.Atoi(tm[3])
	}
	if ap := strings.ToLower(strings.ReplaceAll(tm[4], ".", "")); ap != "" {
		if d.Hour < 1 || d.Hour > 12 {
			return Date{}, errors.New("invalid time: " + truncate(rest, 40))
		}
		if ap == "am" && d.Hour == 12 {
			d.Hour = 0
		} else if ap == "pm" && d.Hour != 12 {
			d.Hour += 12
		}
	}
	if d.Hour > 23 || d.Min > 59 || d.S > 59 {
		return Date{}, errors.New("invalid time: " + truncate(rest, 40))
	}
	d.HasTime = true
	return d, nil
}

var (
	commaDecimalRe = regexp.MustCompile(`^-?\d+,\d{1,2}$|^-?\d+,\d{4,}$|^-?\d{1,3}(\.\d{3})+,\d+$`)
	dotDecimalRe   = regexp.MustCompile(`^-?\d+\.\d{1,2}$|^-?\d+\.\d{4,}$|^-?\d{1,3}(,\d{3})+\.\d+$`)
)

// DetectDecimal decides between "1,234.56" and "1.234,56" style numbers.
// Values that are proof of one style (for example "12,5" or "1.234,56")
// decide it; "12,345" alone is ambiguous and defaults to dot.
func DetectDecimal(values []string) string {
	comma, dot := 0, 0
	for _, v := range values {
		v = stripNumber(v)
		switch {
		case commaDecimalRe.MatchString(v):
			comma++
		case dotDecimalRe.MatchString(v):
			dot++
		}
	}
	if comma > dot {
		return DecimalComma
	}
	return DecimalDot
}

// stripNumber removes currency symbols, letters and spaces around a number.
func stripNumber(s string) string {
	s = strings.TrimSpace(s)
	var sb strings.Builder
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r == '.', r == ',', r == '-':
			sb.WriteRune(r)
		case r == '(':
			sb.WriteRune('-') // accounting negatives: (12.34)
		}
	}
	return sb.String()
}

// ParseNumber parses a decimal number written with the given separator.
// Empty input returns (0, false, nil). Currency symbols, unit suffixes and
// grouping separators are ignored.
func ParseNumber(s, decimal string) (float64, bool, error) {
	raw := strings.TrimSpace(s)
	if raw == "" {
		return 0, false, nil
	}
	if strings.IndexFunc(raw, unicode.IsDigit) < 0 {
		return 0, false, errors.New("not a number: " + truncate(raw, 30))
	}
	n := stripNumber(raw)
	if decimal == DecimalComma {
		n = strings.ReplaceAll(n, ".", "")
		n = strings.ReplaceAll(n, ",", ".")
	} else {
		n = strings.ReplaceAll(n, ",", "")
	}
	if strings.Count(n, "-") > 1 || strings.LastIndex(n, "-") > 0 {
		return 0, false, errors.New("not a number: " + truncate(raw, 30))
	}
	f, err := strconv.ParseFloat(n, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false, errors.New("not a number: " + truncate(raw, 30))
	}
	return f, true, nil
}

// ParseBool accepts the usual spreadsheet spellings. Empty is false.
func ParseBool(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "0", "false", "no", "n", "f", "off":
		return false, nil
	case "1", "true", "yes", "y", "t", "x", "on", "-1":
		return true, nil
	}
	return false, errors.New("expected yes/no, got " + truncate(s, 20))
}

// sanitizeText drops control characters other than newline and tab, and
// normalizes line endings. Stored text is shown through React (escaped)
// and exported through the formula-neutralising CSV writer.
func sanitizeText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var sb strings.Builder
	for _, r := range s {
		if r == '\n' || r == '\t' {
			sb.WriteRune(r)
			continue
		}
		if unicode.IsControl(r) || r == '\uFFFD' || r == '\u2028' || r == '\u2029' ||
			(r >= '\u202A' && r <= '\u202E') || (r >= '\u2066' && r <= '\u2069') {
			continue // also drops bidi overrides that could disguise text
		}
		sb.WriteRune(r)
	}
	return strings.TrimSpace(sb.String())
}

// Text sanitizes and caps a free-text value; empty becomes nil.
func Text(s string, max int) *string {
	t := truncate(sanitizeText(s), max)
	t = strings.TrimSpace(t)
	if t == "" {
		return nil
	}
	return &t
}

// DecimalAmbiguous reports that nothing in the numbers shows which mark is
// the decimal separator, yet one of them could be read both ways ("1,234").
func DecimalAmbiguous(values []string) bool {
	doubt := false
	for _, v := range values {
		v = stripNumber(v)
		if commaDecimalRe.MatchString(v) || dotDecimalRe.MatchString(v) {
			return false
		}
		doubt = doubt || strings.Contains(v, ",")
	}
	return doubt
}
