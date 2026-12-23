package report

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"html/template"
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

type htmlRow struct {
	Label, Value, Previous, Change string
	Up, Down                       bool
}

type htmlSection struct {
	Name string
	Rows []htmlRow
}

var htmlTmpl = template.Must(template.New("report").Parse(`<!DOCTYPE html>
<html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>{{.Name}}</title></head>
<body style="margin:0;padding:0;background:#f4f5f7;font-family:-apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:#111827">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f4f5f7"><tr><td align="center" style="padding:24px 12px">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:600px;background:#ffffff;border-radius:8px;border:1px solid #e5e7eb">
<tr><td style="padding:20px 24px 8px">
<div style="font-size:12px;letter-spacing:.08em;text-transform:uppercase;color:#6b7280">` + brand.Name + ` report</div>
<h1 style="margin:4px 0 2px;font-size:22px;line-height:1.3">{{.Name}}</h1>
<div style="font-size:14px;color:#374151">{{.Period}}{{if .Previous}} &middot; compared with {{.Previous}}{{end}}</div>
</td></tr>
{{range .Sections}}
<tr><td style="padding:16px 24px 4px">
<h2 style="margin:0 0 8px;font-size:16px">{{.Name}}</h2>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="border-collapse:collapse;font-size:14px;table-layout:fixed">
{{range .Rows}}<tr>
<td width="{{if $.Compare}}50%{{else}}65%{{end}}" style="padding:6px 0;border-bottom:1px solid #f0f1f3;color:#374151">{{.Label}}</td>
<td width="{{if $.Compare}}22%{{else}}35%{{end}}" align="right" style="padding:6px 0;border-bottom:1px solid #f0f1f3;font-weight:600;white-space:nowrap">{{.Value}}</td>
{{if $.Compare}}<td width="28%" align="right" style="padding:6px 0 6px 12px;border-bottom:1px solid #f0f1f3;color:#6b7280;white-space:nowrap;font-size:13px">{{if .Previous}}was {{.Previous}}{{end}}{{if .Change}} <span style="color:#374151">({{.Change}})</span>{{end}}</td>{{end}}
</tr>{{end}}
</table>
</td></tr>
{{end}}
{{if .Attention}}<tr><td style="padding:16px 24px 4px">
<h2 style="margin:0 0 8px;font-size:16px">Scheduled services needing attention</h2>
<ul style="margin:0;padding-left:18px;font-size:14px;color:#374151">{{range .Attention}}<li style="margin:2px 0">{{.}}</li>{{end}}</ul>
</td></tr>{{end}}
{{if .Estimate}}<tr><td style="padding:12px 24px 0;font-size:12px;color:#6b7280">{{.Estimate}}</td></tr>{{end}}
{{if .NoVehicles}}<tr><td style="padding:16px 24px 4px;font-size:14px;color:#374151">This report has no vehicles. Edit it in ` + brand.Name + ` to pick some.</td></tr>{{end}}
<tr><td style="padding:16px 24px 20px;font-size:12px;color:#6b7280">
{{if .URL}}<a href="{{.URL}}" style="color:#2563eb">Open ` + brand.Name + `</a> &middot; {{end}}You get this email because you scheduled this report. Change or turn it off under Reports.
</td></tr>
</table></td></tr></table></body></html>`))

// HTML renders the report as a self-contained HTML email: inline styles, no
// images, scripts or remote resources. All values are escaped by html/template.
func (r Result) HTML(appURL string) (string, error) {
	data := struct {
		Name, Period, Previous, URL string
		Compare, NoVehicles         bool
		Sections                    []htmlSection
		Attention                   []string
		Estimate                    string
	}{Name: r.Name, Period: r.PeriodLabel + " (" + RangeLabel(mustDate(r.PeriodStart), mustDate(r.PeriodEnd)) + ")",
		Previous: r.PreviousLabel, Compare: r.PreviousLabel != "", NoVehicles: r.VehicleCount == 0, Attention: r.Attention}
	if strings.HasPrefix(appURL, "https://") || strings.HasPrefix(appURL, "http://") {
		data.URL = appURL
	}
	if r.hasEstimate() {
		data.Estimate = EstimateNote
	}
	for _, s := range r.sections() {
		hs := htmlSection{Name: s.Name}
		for _, m := range r.Metrics {
			v, ok := s.Values[m.Key]
			if !ok {
				continue
			}
			row := htmlRow{Label: m.Label, Value: display(m, v, s.Estimated, s.NoFuel, r.Units)}
			if s.Previous != nil && !m.Snapshot {
				p := s.Previous[m.Key]
				row.Previous = display(m, p, s.PreviousEstimated, false, r.Units)
				row.Change = Change(v, p)
			}
			hs.Rows = append(hs.Rows, row)
		}
		data.Sections = append(data.Sections, hs)
	}
	var buf bytes.Buffer
	if err := htmlTmpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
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
