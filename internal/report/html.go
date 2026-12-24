package report

import (
	"bytes"
	"html/template"
	"math"
	"slices"
	"strings"

	"github.com/Drivestead/drivestead/internal/brand"
)

// The email is drawn with tables and background colors only: mail apps run no
// scripts, often block images and mostly drop SVG. Every bar has its figure
// written beside it.

const (
	maxTiles     = 4
	columnHeight = 84 // px, of the tallest column
)

// View is what the email shows, already chosen and formatted. The template
// draws it, and so does the preview in the app, so that the two agree.
type View struct {
	Name       string      `json:"name"`
	Period     string      `json:"period"`
	Previous   string      `json:"previous"`
	URL        string      `json:"-"` // the email's link back to the app
	Compare    bool        `json:"compare"`
	NoVehicles bool        `json:"no_vehicles"`
	NothingDue bool        `json:"nothing_due"`
	Tiles      [][]Tile    `json:"tiles"` // two to a row
	Due        []Due       `json:"due"`
	Money      []Bar       `json:"money"`
	Vehicles   []Bar       `json:"vehicles"`
	Charts     []Chart     `json:"charts"`
	Sections   []ViewTable `json:"sections"`
	Estimate   string      `json:"estimate"`
}

// Tile is one headline figure.
type Tile struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Note  string `json:"note"`
}

// Bar is a figure with a bar under it.
type Bar struct {
	Label   string `json:"label"`
	Value   string `json:"value"`
	Sub     string `json:"sub"`
	Percent int    `json:"percent"`
}

// Column is one period of a Chart.
type Column struct {
	Name    string `json:"name"`
	Label   string `json:"label"` // the short figure above the column
	Full    string `json:"full"`
	Height  int    `json:"height"` // px
	Current bool   `json:"current"`
}

// Chart is a trend drawn as columns.
type Chart struct {
	Title   string   `json:"title"`
	Columns []Column `json:"columns"`
	Sparse  bool     `json:"sparse"` // fewer than two periods have figures
}

// Row is one metric in a ViewTable.
type Row struct {
	Label    string `json:"label"`
	Value    string `json:"value"`
	Previous string `json:"previous"`
	Change   string `json:"change"`
}

// ViewTable lists the metrics that aren't drawn.
type ViewTable struct {
	Name string `json:"name"`
	Rows []Row  `json:"rows"`
}

// Due is a scheduled service needing attention.
type Due struct {
	Badge string `json:"badge"`
	Text  string `json:"text"`
	Late  bool   `json:"late"`
}

// tileOrder puts the figures most people look for first; any other metric the
// report has can fill the remaining tiles.
var tileOrder = []string{MTotalSpend, MFuelSpend, MDistance, MEconomy, MCostPerDistance}

func (r Result) tileMetrics() []Metric {
	var out []Metric
	add := func(m Metric) {
		if len(out) < maxTiles && !m.Snapshot && !slices.ContainsFunc(out, func(x Metric) bool { return x.Key == m.Key }) {
			out = append(out, m)
		}
	}
	idx := Index(r.Metrics)
	for _, k := range tileOrder {
		if m, ok := idx[k]; ok {
			add(m)
		}
	}
	for _, m := range r.Metrics {
		add(m)
	}
	return out
}

// comparison words a change, so that it doesn't rest on an arrow or a color.
func (r Result) comparison(m Metric, s Section) string {
	if s.Previous == nil {
		return ""
	}
	v, p := s.Values[m.Key], s.Previous[m.Key]
	if p == nil {
		return "No earlier figure"
	}
	was := display(m, p, s.PreviousEstimated, false, r.Units)
	switch ch := Change(v, p); {
	case ch == "":
		return "was " + was
	case ch == "0%":
		return "No change from " + was
	case strings.HasPrefix(ch, "+"):
		return "▲ up " + ch[1:] + " from " + was
	default:
		return "▼ down " + ch[1:] + " from " + was
	}
}

func percent(v, top float64) int {
	if v <= 0 || top <= 0 {
		return 0
	}
	return max(2, int(math.Round(v/top*100)))
}

func (r Result) trendCharts() []Chart {
	_, _, econ := UnitLabels(r.Units)
	per := map[string]string{"previous_week": "weeks", "previous_quarter": "quarters", "previous_year": "years"}[r.periodKind()]
	if per == "" {
		per = "months"
	}
	var out []Chart
	build := func(title string, value func(Point) *float64, short, full func(float64) string) {
		top, n := 0.0, 0
		for _, p := range r.Trend {
			if v := value(p); v != nil {
				top, n = max(top, *v), n+1
			}
		}
		if n == 0 {
			return
		}
		c := Chart{Title: title + ", last 6 " + per, Sparse: n < 2}
		for i, p := range r.Trend {
			col := Column{Name: p.Label, Label: "–", Full: "nothing recorded", Current: i == len(r.Trend)-1}
			if v := value(p); v != nil {
				col.Label, col.Full = short(*v), full(*v)
				if top > 0 {
					col.Height = int(math.Round(*v / top * columnHeight))
				}
			}
			c.Columns = append(c.Columns, col)
		}
		out = append(out, c)
	}
	build("Total spend", func(p Point) *float64 { return p.Spend },
		func(v float64) string { return moneyText(v, r.Units.Currency, 0) },
		func(v float64) string { return moneyText(v, r.Units.Currency, 2) })
	build("Fuel economy ("+econ+")", func(p Point) *float64 { return p.Economy },
		func(v float64) string { return number(v, 1) },
		func(v float64) string { return number(v, 1) + " " + econ })
	return out
}

// periodKind tells the trend's step from its labels, so that stored reports
// need no extra field.
func (r Result) periodKind() string {
	start, end := mustDate(r.PeriodStart), mustDate(r.PeriodEnd)
	switch days := daysBetween(start, end) + 1; {
	case days == 7:
		return PeriodPrevWeek
	case days > 300:
		return PeriodPrevYear
	case days > 80:
		return PeriodPrevQuarter
	}
	return PeriodPrevMonth
}

func (r Result) rows(s Section, skip []string) []Row {
	var out []Row
	for _, m := range r.Metrics {
		v, ok := s.Values[m.Key]
		if !ok || m.Key == MRemindersDue || slices.Contains(skip, m.Key) {
			continue
		}
		row := Row{Label: m.Label, Value: display(m, v, s.Estimated, s.NoFuel, r.Units)}
		if s.Previous != nil && !m.Snapshot {
			p := s.Previous[m.Key]
			row.Previous = display(m, p, s.PreviousEstimated, false, r.Units)
			row.Change = Change(v, p)
		}
		out = append(out, row)
	}
	return out
}

// View lays the report out. The lists are never null, so that the app can
// walk them.
func (r Result) View(appURL string) View {
	d := View{Tiles: [][]Tile{}, Due: []Due{}, Money: []Bar{}, Vehicles: []Bar{}, Charts: []Chart{}, Sections: []ViewTable{},
		Name: r.Name, Period: r.PeriodLabel + " (" + RangeLabel(mustDate(r.PeriodStart), mustDate(r.PeriodEnd)) + ")",
		Previous: r.PreviousLabel, Compare: r.PreviousLabel != "", NoVehicles: r.VehicleCount == 0}
	if strings.HasPrefix(appURL, "https://") || strings.HasPrefix(appURL, "http://") {
		d.URL = appURL
	}
	if r.hasEstimate() {
		d.Estimate = EstimateNote
	}
	idx := Index(r.Metrics)

	// Headline figures. Whatever isn't drawn somewhere is listed in a table,
	// so that every metric the report asks for is in the email.
	var shown []string
	var tiles []Tile
	for _, m := range r.tileMetrics() {
		v, ok := r.Total.Values[m.Key]
		if !ok {
			continue
		}
		tiles = append(tiles, Tile{Label: m.Label, Value: display(m, v, r.Total.Estimated, r.Total.NoFuel, r.Units), Note: r.comparison(m, r.Total)})
		shown = append(shown, m.Key)
	}
	for len(tiles) > 0 {
		n := min(2, len(tiles))
		d.Tiles = append(d.Tiles, tiles[:n])
		tiles = tiles[n:]
	}

	for _, a := range r.Attention {
		due := Due{Text: a}
		if label, rest, ok := strings.Cut(strings.TrimPrefix(a, "["), "] "); ok && strings.HasPrefix(a, "[") {
			due = Due{Badge: label, Text: rest, Late: !strings.HasPrefix(label, "APPROACHING")}
		}
		d.Due = append(d.Due, due)
	}
	if _, ok := idx[MRemindersDue]; ok && len(d.Due) == 0 && r.VehicleCount > 0 {
		d.NothingDue = true
	}

	if len(r.Breakdown) > 0 {
		top := r.Breakdown[0].Value
		for _, p := range r.Breakdown {
			d.Money = append(d.Money, Bar{Label: p.Label, Value: moneyText(p.Value, r.Units.Currency, 2), Percent: percent(p.Value, top)})
		}
		for _, p := range spendParts {
			if slices.ContainsFunc(r.Breakdown, func(x Part) bool { return x.Label == p.label }) {
				shown = append(shown, p.key)
			}
		}
	}
	d.Charts = append(d.Charts, r.trendCharts()...)

	if rows := r.rows(r.Total, shown); len(rows) > 0 {
		name := "More figures"
		if len(d.Tiles) == 0 {
			name = r.Total.Name
		}
		d.Sections = append(d.Sections, ViewTable{Name: name, Rows: rows})
	}

	// One bar per vehicle when the report has a spending figure to compare
	// them by; a table each otherwise.
	bar := ""
	for _, k := range []string{MTotalSpend, MFuelSpend} {
		if _, ok := idx[k]; ok && bar == "" {
			bar = k
		}
	}
	top := 0.0
	for _, s := range r.Vehicles {
		if v := s.Values[bar]; v != nil {
			top = max(top, *v)
		}
	}
	for _, s := range r.Vehicles {
		if bar == "" {
			d.Sections = append(d.Sections, ViewTable{Name: s.Name, Rows: r.rows(s, nil)})
			continue
		}
		used := []string{bar}
		var sub []string
		for _, k := range []string{MDistance, MEconomy, MFuelSpend} {
			m, ok := idx[k]
			if !ok || k == bar || s.Values[k] == nil {
				continue
			}
			text := display(m, s.Values[k], s.Estimated, s.NoFuel, r.Units)
			if k == MFuelSpend {
				text = "fuel " + text
			}
			sub, used = append(sub, text), append(used, k)
		}
		hb := Bar{Label: s.Name, Value: display(idx[bar], s.Values[bar], s.Estimated, s.NoFuel, r.Units), Sub: strings.Join(sub, " · ")}
		if v := s.Values[bar]; v != nil {
			hb.Percent = percent(*v, top)
		}
		d.Vehicles = append(d.Vehicles, hb)
		if rows := r.rows(s, used); len(rows) > 0 {
			d.Sections = append(d.Sections, ViewTable{Name: s.Name, Rows: rows})
		}
	}
	return d
}

// Dark colors for mail apps that follow the system setting. The light ones
// are inline, for apps that drop this block.
const darkCSS = `@media (prefers-color-scheme: dark){
.bg{background:#101113!important}.card{background:#1a1b1e!important;border-color:#2e3035!important}
.ink{color:#f0f1f3!important}.sub{color:#c3c6cc!important}.mut{color:#9a9ea6!important}
.line{border-color:#2e3035!important}.tile{background:#222327!important;border-color:#2e3035!important}
.bar{background:#3987e5!important}.old{background:#4a4d55!important}.track{background:#27292e!important}
.link{color:#8ab8f5!important}.late{background:#3a1c1c!important;color:#ffb4b4!important}.soon{background:#33290f!important;color:#f3d58a!important}}`

var htmlTmpl = template.Must(template.New("report").Parse(`<!DOCTYPE html>
<html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><meta name="color-scheme" content="light dark"><meta name="supported-color-schemes" content="light dark"><title>{{.Name}}</title><style>` + darkCSS + `</style></head>
<body class="bg" style="margin:0;padding:0;background:#f4f5f7;font-family:-apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:#111827">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" class="bg" style="background:#f4f5f7"><tr><td align="center" style="padding:20px 8px">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" class="card" style="max-width:600px;background:#ffffff;border-radius:8px;border:1px solid #e5e7eb;border-collapse:separate">
<tr><td style="padding:20px 20px 0">
<div class="mut" style="font-size:12px;letter-spacing:.08em;text-transform:uppercase;color:#6b7280">` + brand.Name + ` report</div>
<h1 class="ink" style="margin:4px 0 2px;font-size:22px;line-height:1.3;color:#111827">{{.Name}}</h1>
<div class="sub" style="font-size:14px;color:#374151">{{.Period}}{{if .Previous}} &middot; compared with {{.Previous}}{{end}}</div>
</td></tr>
{{if .Tiles}}<tr><td style="padding:12px 16px 0"><table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="table-layout:fixed">
{{range .Tiles}}<tr>{{range .}}<td width="50%" valign="top" style="padding:4px"><table role="presentation" width="100%" cellpadding="0" cellspacing="0" class="tile" style="border:1px solid #e5e7eb;border-radius:8px;border-collapse:separate"><tr><td style="padding:10px 12px">
<div class="mut" style="font-size:12px;color:#6b7280">{{.Label}}</div>
<div class="ink" style="font-size:20px;font-weight:700;color:#111827">{{.Value}}</div>
{{if .Note}}<div class="sub" style="font-size:12px;color:#374151">{{.Note}}</div>{{end}}
</td></tr></table></td>{{end}}{{if eq (len .) 1}}<td width="50%"></td>{{end}}</tr>{{end}}
</table></td></tr>{{end}}
{{if or .Due .NothingDue}}<tr><td style="padding:18px 20px 4px">
<h2 class="ink" style="margin:0 0 10px;font-size:16px;color:#111827">Needs attention</h2>
{{range .Due}}<div style="margin-bottom:8px;font-size:14px">{{if .Badge}}<span class="{{if .Late}}late{{else}}soon{{end}}" style="display:inline-block;{{if .Late}}background:#fde8e8;color:#9b1c1c{{else}}background:#fdf3d6;color:#6b4e00{{end}};font-size:11px;font-weight:700;border-radius:4px;padding:2px 6px;margin-right:8px">{{.Badge}}</span>{{end}}<span class="sub" style="color:#374151">{{.Text}}</span></div>{{end}}
{{if .NothingDue}}<div class="sub" style="font-size:14px;color:#374151">Nothing is due.</div>{{end}}
</td></tr>{{end}}
{{define "bars"}}{{range .}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="font-size:14px;margin-bottom:12px">
<tr><td class="sub" style="color:#374151">{{.Label}}</td><td class="ink" align="right" style="font-weight:600;color:#111827;white-space:nowrap;padding-left:8px">{{.Value}}</td></tr>
{{if .Percent}}<tr><td colspan="2" style="padding-top:4px"><table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr><td class="bar" width="{{.Percent}}%" bgcolor="#2a78d6" style="background:#2a78d6;height:10px;font-size:0;line-height:0;border-radius:0 4px 4px 0">&nbsp;</td>{{if lt .Percent 100}}<td class="track" bgcolor="#f0f1f3" style="background:#f0f1f3;height:10px;font-size:0;line-height:0">&nbsp;</td>{{end}}</tr></table></td></tr>{{end}}
{{if .Sub}}<tr><td class="mut" colspan="2" style="padding-top:3px;font-size:12px;color:#6b7280">{{.Sub}}</td></tr>{{end}}
</table>{{end}}{{end}}
{{if .Money}}<tr><td style="padding:18px 20px 0">
<h2 class="ink" style="margin:0 0 10px;font-size:16px;color:#111827">Where the money went</h2>
{{template "bars" .Money}}
</td></tr>{{end}}
{{range .Charts}}<tr><td style="padding:18px 20px 4px">
<h2 class="ink" style="margin:0 0 10px;font-size:16px;color:#111827">{{.Title}}</h2>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="table-layout:fixed">
<tr>{{range .Columns}}<td valign="bottom" align="center" width="16%">
<div class="{{if .Current}}ink{{else}}mut{{end}}" style="font-size:11px;{{if .Current}}font-weight:700;color:#111827{{else}}color:#6b7280{{end}};padding-bottom:3px;white-space:nowrap">{{.Label}}</div>
{{if .Height}}<table role="presentation" width="70%" align="center" cellpadding="0" cellspacing="0"><tr><td class="{{if .Current}}bar{{else}}old{{end}}" height="{{.Height}}" bgcolor="{{if .Current}}#2a78d6{{else}}#c5c9d1{{end}}" style="{{if .Current}}background:#2a78d6{{else}}background:#c5c9d1{{end}};height:{{.Height}}px;font-size:0;line-height:0;border-radius:4px 4px 0 0">&nbsp;</td></tr></table>{{end}}
</td>{{end}}</tr>
<tr>{{range .Columns}}<td class="mut line" align="center" style="border-top:1px solid #d1d5db;padding-top:4px;font-size:11px;color:#6b7280">{{.Name}}</td>{{end}}</tr>
</table>
{{if .Sparse}}<div class="mut" style="margin-top:6px;font-size:12px;color:#6b7280">Trends fill in as you add more records.</div>{{end}}
</td></tr>{{end}}
{{if .Vehicles}}<tr><td style="padding:18px 20px 0">
<h2 class="ink" style="margin:0 0 10px;font-size:16px;color:#111827">By vehicle</h2>
{{template "bars" .Vehicles}}
</td></tr>{{end}}
{{range .Sections}}<tr><td style="padding:16px 20px 4px">
<h2 class="ink" style="margin:0 0 8px;font-size:16px;color:#111827">{{.Name}}</h2>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="border-collapse:collapse;font-size:14px;table-layout:fixed">
{{range .Rows}}<tr>
<td class="sub line" width="{{if $.Compare}}46%{{else}}65%{{end}}" style="padding:6px 0;border-bottom:1px solid #f0f1f3;color:#374151">{{.Label}}</td>
<td class="ink line" width="{{if $.Compare}}24%{{else}}35%{{end}}" align="right" style="padding:6px 0;border-bottom:1px solid #f0f1f3;font-weight:600;color:#111827;white-space:nowrap">{{.Value}}</td>
{{if $.Compare}}<td class="mut line" width="30%" align="right" style="padding:6px 0 6px 6px;border-bottom:1px solid #f0f1f3;color:#6b7280;font-size:12px">{{if .Previous}}was {{.Previous}}{{end}}{{if .Change}} ({{.Change}}){{end}}</td>{{end}}
</tr>{{end}}
</table>
</td></tr>{{end}}
{{if .Estimate}}<tr><td class="mut" style="padding:12px 20px 0;font-size:12px;color:#6b7280">{{.Estimate}}</td></tr>{{end}}
{{if .NoVehicles}}<tr><td class="sub" style="padding:16px 20px 4px;font-size:14px;color:#374151">This report has no vehicles. Edit it in ` + brand.Name + ` to pick some.</td></tr>{{end}}
<tr><td class="mut" style="padding:18px 20px 20px;font-size:12px;color:#6b7280">
{{if .URL}}<a class="link" href="{{.URL}}" style="color:#2563eb">Open ` + brand.Name + `</a> &middot; {{end}}You get this email because you scheduled this report. Change or turn it off under Reports.
</td></tr>
</table></td></tr></table></body></html>`))

// HTML renders the report as a self-contained HTML email: no images, scripts
// or remote resources. All values are escaped by html/template.
func (r Result) HTML(appURL string) (string, error) {
	var buf bytes.Buffer
	if err := htmlTmpl.Execute(&buf, r.View(appURL)); err != nil {
		return "", err
	}
	return buf.String(), nil
}
