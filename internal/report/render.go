package report

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/brand"
)

var currencySymbols = map[string]string{
	"USD": "$", "CAD": "CA$", "AUD": "A$", "NZD": "NZ$", "MXN": "MX$",
	"EUR": "€", "GBP": "£", "JPY": "¥", "CNY": "CN¥", "INR": "₹", "CHF": "CHF ",
}

// UnitLabels returns short labels for the owner's units.
func UnitLabels(u Units) (distance, volume, econ string) {
	distance = "mi"
	if u.Distance == "km" {
		distance = "km"
	}
	volume = "gal"
	if u.Volume == "l" {
		volume = "L"
	}
	switch u.Economy {
	case "l_100km":
		econ = "L/100km"
	case "km_l":
		econ = "km/L"
	default:
		econ = "MPG"
	}
	return
}

// group inserts thousands separators into the integer part of s.
func group(s string) string {
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	intPart, frac, hasFrac := strings.Cut(s, ".")
	var b strings.Builder
	for i, r := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	out := b.String()
	if hasFrac {
		out += "." + frac
	}
	if neg {
		out = "-" + out
	}
	return out
}

func number(v float64, digits int) string {
	return group(strconv.FormatFloat(v, 'f', digits, 64))
}

func moneyText(v float64, currency string, digits int) string {
	sym, ok := currencySymbols[strings.ToUpper(currency)]
	neg := v < 0
	s := number(math.Abs(v), digits)
	if ok {
		s = sym + s
	} else {
		s = strings.ToUpper(currency) + " " + s
	}
	if neg {
		s = "-" + s
	}
	return s
}

// FormatValue renders one metric value with its unit. nil is shown as "n/a"
// (no data for that figure in the period).
func FormatValue(kind string, v *float64, u Units) string {
	if v == nil {
		return "n/a"
	}
	dist, vol, econ := UnitLabels(u)
	switch kind {
	case KindDistance:
		return number(*v, 0) + " " + dist
	case KindVolume:
		return number(*v, 1) + " " + vol
	case KindEconomy:
		return number(*v, 1) + " " + econ
	case KindMoney:
		return moneyText(*v, u.Currency, 2)
	case KindPrice:
		return moneyText(*v, u.Currency, 3) + "/" + vol
	case KindCostPerDistance:
		return moneyText(*v, u.Currency, 3) + "/" + dist
	}
	return number(*v, 0)
}

// EstimateNote explains the "~" in front of a value.
const EstimateNote = "~ Estimated: miles between two odometer readings are spread evenly over the time between them."

// display is FormatValue for one of a section's values: estimates are marked
// and a missing cost per distance says why.
func display(m Metric, v *float64, estimated []string, noFuel bool, u Units) string {
	out := FormatValue(m.Kind, v, u)
	switch {
	case v == nil && noFuel && m.Kind == KindCostPerDistance:
		out += " (no fuel logged)"
	case v != nil && contains(estimated, m.Key):
		out = "~" + out
	}
	return out
}

func (r Result) hasEstimate() bool {
	for _, s := range r.sections() {
		if len(s.Estimated)+len(s.PreviousEstimated) > 0 {
			return true
		}
	}
	return false
}

// Change describes cur against prev as a signed percentage ("+12%"), or ""
// when there is nothing to compare.
func Change(cur, prev *float64) string {
	if cur == nil || prev == nil {
		return ""
	}
	if *prev == 0 {
		if *cur == 0 {
			return "0%"
		}
		return ""
	}
	pct := (*cur - *prev) / math.Abs(*prev) * 100
	if math.Abs(pct) < 0.5 {
		return "0%"
	}
	return fmt.Sprintf("%+.0f%%", pct)
}

func (r Result) sections() []Section {
	out := []Section{r.Total}
	return append(out, r.Vehicles...)
}

// Subject is the email subject line.
func (r Result) Subject() string {
	return brand.Name + " report: " + r.Name + " (" + r.PeriodLabel + ")"
}

// Text renders the report as plain text, for the email's text part.
func (r Result) Text(appURL string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n%s (%s)\n", r.Name, r.PeriodLabel, RangeLabel(mustDate(r.PeriodStart), mustDate(r.PeriodEnd)))
	if r.PreviousLabel != "" {
		fmt.Fprintf(&b, "Compared with %s\n", r.PreviousLabel)
	}
	width := 0
	for _, m := range r.Metrics {
		width = max(width, len([]rune(m.Label)))
	}
	for _, s := range r.sections() {
		fmt.Fprintf(&b, "\n%s\n%s\n", s.Name, strings.Repeat("-", len([]rune(s.Name))))
		for _, m := range r.Metrics {
			v, ok := s.Values[m.Key]
			if !ok {
				continue
			}
			line := fmt.Sprintf("%-*s  %s", width, m.Label, display(m, v, s.Estimated, s.NoFuel, r.Units))
			if s.Previous != nil && !m.Snapshot {
				p := s.Previous[m.Key]
				line += "   (was " + display(m, p, s.PreviousEstimated, false, r.Units)
				if ch := Change(v, p); ch != "" {
					line += ", " + ch
				}
				line += ")"
			}
			b.WriteString(line + "\n")
		}
	}
	if len(r.Breakdown) > 0 {
		b.WriteString("\nWhere the money went\n")
		for _, p := range r.Breakdown {
			fmt.Fprintf(&b, "- %s: %s\n", p.Label, moneyText(p.Value, r.Units.Currency, 2))
		}
	}
	for _, c := range r.trendCharts() {
		fmt.Fprintf(&b, "\n%s\n", c.Title)
		for _, col := range c.Columns {
			fmt.Fprintf(&b, "- %s: %s\n", col.Name, col.Full)
		}
	}
	if len(r.Attention) > 0 {
		b.WriteString("\nScheduled services needing attention\n")
		for _, a := range r.Attention {
			b.WriteString("- " + a + "\n")
		}
	}
	if r.hasEstimate() {
		b.WriteString("\n" + EstimateNote + "\n")
	}
	if r.VehicleCount == 0 {
		b.WriteString("\nThis report has no vehicles. Edit it in " + brand.Name + " to pick some.\n")
	}
	if appURL != "" {
		b.WriteString("\nOpen " + brand.Name + ": " + appURL + "\n")
	}
	b.WriteString("You get this email because you scheduled this report. Change or turn it off under Reports.\n")
	return b.String()
}

func mustDate(s string) time.Time {
	t, _ := time.Parse(time.DateOnly, s)
	return t
}

// csvSafe neutralises spreadsheet formula injection: cells a spreadsheet
// would treat as a formula are prefixed with a single quote.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func changePct(cur, prev *float64) string {
	if cur == nil || prev == nil || *prev == 0 {
		return ""
	}
	return strconv.FormatFloat(math.Round((*cur-*prev)/math.Abs(*prev)*1000)/10, 'f', -1, 64)
}

func csvNum(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

// CSV renders the report as one row per section and metric. Numbers are
// plain (no symbols or separators) so spreadsheets can sum them.
func (r Result) CSV() ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	dist, vol, econ := UnitLabels(r.Units)
	unit := map[string]string{
		KindDistance: dist, KindVolume: vol, KindEconomy: econ, KindMoney: r.Units.Currency,
		KindPrice: r.Units.Currency + "/" + vol, KindCostPerDistance: r.Units.Currency + "/" + dist, KindCount: "",
	}
	header := []string{"report", "period_start", "period_end", "scope", "metric", "label", "unit", "value"}
	if r.PreviousLabel != "" {
		header = append(header, "previous_value", "change_pct")
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}
	for _, s := range r.sections() {
		for _, m := range r.Metrics {
			v, ok := s.Values[m.Key]
			if !ok {
				continue
			}
			row := []string{csvSafe(r.Name), r.PeriodStart, r.PeriodEnd, csvSafe(s.Name), m.Key, csvSafe(m.Label), csvSafe(unit[m.Kind]), csvNum(v)}
			if r.PreviousLabel != "" {
				var p *float64
				if s.Previous != nil && !m.Snapshot {
					p = s.Previous[m.Key]
				}
				row = append(row, csvNum(p), changePct(v, p))
			}
			if err := w.Write(row); err != nil {
				return nil, err
			}
		}
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}
