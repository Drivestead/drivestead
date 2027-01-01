package report

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func day(t *testing.T, loc *time.Location, s string) time.Time {
	t.Helper()
	d, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	l, err := time.LoadLocation(name)
	if err != nil {
		t.Skip("tzdata unavailable:", err)
	}
	return l
}

func TestResolve(t *testing.T) {
	loc := mustLoc(t, "America/New_York")
	at := day(t, loc, "2026-12-01 07:00") // Tuesday
	cases := []struct {
		kind       string
		days       int
		start, end string // end inclusive
		label      string
	}{
		{PeriodPrevMonth, 0, "2026-11-01", "2026-11-30", "November 2026"},
		{PeriodPrevWeek, 0, "2026-11-23", "2026-11-29", "Nov 23 to 29, 2026"},
		{PeriodPrevQuarter, 0, "2026-07-01", "2026-09-30", "Q3 2026"},
		{PeriodPrevYear, 0, "2025-01-01", "2025-12-31", "2025"},
		{PeriodMTD, 0, "2026-12-01", "2026-12-01", "Dec 1, 2026"},
		{PeriodYTD, 0, "2026-01-01", "2026-12-01", "Jan 1 to Dec 1, 2026"},
		{PeriodLastNDays, 30, "2026-11-01", "2026-11-30", "Nov 1 to 30, 2026"},
	}
	for _, c := range cases {
		p, err := Resolve(c.kind, c.days, at)
		if err != nil {
			t.Fatal(c.kind, err)
		}
		if got := p.Start.Format(time.DateOnly); got != c.start {
			t.Errorf("%s start = %s, want %s", c.kind, got, c.start)
		}
		if got := p.Last().Format(time.DateOnly); got != c.end {
			t.Errorf("%s end = %s, want %s", c.kind, got, c.end)
		}
		if got := Label(c.kind, p); got != c.label {
			t.Errorf("%s label = %q, want %q", c.kind, got, c.label)
		}
	}
	// A Monday run covers the whole previous week.
	p, _ := Resolve(PeriodPrevWeek, 0, day(t, loc, "2026-11-30 07:00"))
	if p.Start.Format(time.DateOnly) != "2026-11-23" || p.Days() != 7 {
		t.Errorf("monday prev week = %v (%d days)", p.Start, p.Days())
	}
	// Previous month over a DST change is still whole days.
	p, _ = Resolve(PeriodPrevMonth, 0, day(t, loc, "2026-04-01 07:00"))
	if p.Days() != 31 {
		t.Errorf("March has %d days", p.Days())
	}
	if _, err := Resolve(PeriodLastNDays, 0, at); err == nil {
		t.Error("last_n_days with 0 days accepted")
	}
	if _, err := Resolve("bogus", 0, at); err == nil {
		t.Error("unknown kind accepted")
	}
}

func TestPrevious(t *testing.T) {
	loc := time.UTC
	at := day(t, loc, "2026-03-31 09:00")
	p, _ := Resolve(PeriodMTD, 0, at) // Mar 1-31
	pp := Previous(PeriodMTD, p)
	if pp.Start.Format(time.DateOnly) != "2026-02-01" || pp.Last().Format(time.DateOnly) != "2026-02-28" {
		t.Errorf("mtd previous = %v..%v", pp.Start, pp.Last())
	}
	p, _ = Resolve(PeriodYTD, 0, day(t, loc, "2028-02-29 09:00"))
	pp = Previous(PeriodYTD, p)
	if pp.Start.Format(time.DateOnly) != "2027-01-01" || pp.Last().Format(time.DateOnly) != "2027-02-28" {
		t.Errorf("ytd previous = %v..%v", pp.Start, pp.Last())
	}
	p, _ = Resolve(PeriodPrevQuarter, 0, day(t, loc, "2026-01-01 09:00"))
	pp = Previous(PeriodPrevQuarter, p)
	if pp.Start.Format(time.DateOnly) != "2025-07-01" {
		t.Errorf("quarter previous = %v", pp.Start)
	}
	p, _ = Resolve(PeriodLastNDays, 10, at)
	pp = Previous(PeriodLastNDays, p)
	if pp.Days() != 10 || !pp.End.Equal(p.Start) {
		t.Errorf("last n previous = %v..%v", pp.Start, pp.End)
	}
}

func TestScheduleNext(t *testing.T) {
	loc := mustLoc(t, "America/New_York")
	cases := []struct {
		s     Schedule
		after string
		want  string
	}{
		{Schedule{Frequency: FreqMonthly, DayOfMonth: 1, Hour: 7}, "2026-12-19 10:00", "2027-01-01 07:00"},
		{Schedule{Frequency: FreqMonthly, DayOfMonth: 1, Hour: 7}, "2027-01-01 06:59", "2027-01-01 07:00"},
		{Schedule{Frequency: FreqMonthly, DayOfMonth: 1, Hour: 7}, "2027-01-01 07:00", "2027-02-01 07:00"},
		{Schedule{Frequency: FreqMonthly, DayOfMonth: 0, Hour: 20}, "2027-02-01 00:00", "2027-02-28 20:00"},
		{Schedule{Frequency: FreqMonthly, DayOfMonth: 0, Hour: 20}, "2028-02-01 00:00", "2028-02-29 20:00"},
		{Schedule{Frequency: FreqWeekly, DayOfWeek: 1, Hour: 6}, "2026-12-19 10:00", "2026-12-21 06:00"}, // Sat -> Mon
		{Schedule{Frequency: FreqWeekly, DayOfWeek: 6, Hour: 6}, "2026-12-19 05:00", "2026-12-19 06:00"},
		{Schedule{Frequency: FreqWeekly, DayOfWeek: 6, Hour: 6}, "2026-12-19 06:00", "2026-12-26 06:00"},
		{Schedule{Frequency: FreqQuarterly, DayOfMonth: 2, Hour: 8}, "2026-12-19 10:00", "2027-01-02 08:00"},
		{Schedule{Frequency: FreqQuarterly, DayOfMonth: 2, Hour: 8}, "2027-01-02 08:00", "2027-04-02 08:00"},
		{Schedule{Frequency: FreqYearly, DayOfMonth: 1, Hour: 0}, "2027-01-01 00:00", "2028-01-01 00:00"},
	}
	for _, c := range cases {
		got, ok := c.s.Next(day(t, loc, c.after), loc)
		if !ok || got.Format("2006-01-02 15:04") != c.want {
			t.Errorf("%+v after %s = %v (%v), want %s", c.s, c.after, got, ok, c.want)
		}
	}
	// 02:00 on the spring-forward day does not exist; it runs at 03:00 local.
	s := Schedule{Frequency: FreqMonthly, DayOfMonth: 8, Hour: 2}
	got, _ := s.Next(day(t, loc, "2026-03-01 00:00"), loc)
	if got.Format("2006-01-02 15:04") != "2026-03-08 03:00" {
		t.Errorf("DST gap run = %v", got)
	}
	if _, ok := (Schedule{Frequency: FreqNone}).Next(time.Now(), loc); ok {
		t.Error("on-demand report has a next run")
	}
	if (Schedule{Frequency: FreqMonthly, DayOfMonth: 29}).Validate() == nil {
		t.Error("day 29 accepted")
	}
}

func TestLatestDue(t *testing.T) {
	loc := time.UTC
	s := Schedule{Frequency: FreqMonthly, DayOfMonth: 1, Hour: 7}
	stored := day(t, loc, "2026-09-01 07:00")
	now := day(t, loc, "2026-12-19 10:00")
	if got := s.LatestDue(stored, now, loc); got.Format(time.DateOnly) != "2026-12-01" {
		t.Errorf("latest due = %v", got)
	}
	// Not yet missed: the stored time itself.
	if got := s.LatestDue(day(t, loc, "2026-12-01 07:00"), day(t, loc, "2026-12-01 07:03"), loc); got.Format(time.DateOnly) != "2026-12-01" {
		t.Errorf("latest due (on time) = %v", got)
	}
}

func i64(n int64) *int64               { return &n }
func f64(v float64) *float64           { return &v }
func val(s Section, k string) *float64 { return s.Values[k] }

func testInput(t *testing.T, loc *time.Location) Input {
	at := func(s string) time.Time { return day(t, loc, s) }
	return Input{
		Units: Units{Distance: "mi", Volume: "gal_us", Economy: "mpg_us", Currency: "USD"},
		Vehicles: []Vehicle{
			{ID: 1, Name: "2019 Toyota Tacoma", OdometerUnit: "mi"},
			{ID: 2, Name: "2015 Honda Fit", OdometerUnit: "km"},
			{ID: 3, Name: "Old car", OdometerUnit: "mi", Archived: true},
		},
		Fills: []Fill{
			// Tacoma: full in October (anchor), full Nov 10, partial Nov 20, full Nov 28.
			{ID: 10, VehicleID: 1, At: at("2026-10-28 12:00"), Odometer: i64(10000), Liters: 50, CostCents: 5000, IsFull: true},
			{ID: 11, VehicleID: 1, At: at("2026-11-10 12:00"), Odometer: i64(10300), Liters: 45.42, CostCents: 4200, IsFull: true},
			{ID: 12, VehicleID: 1, At: at("2026-11-20 12:00"), Odometer: i64(10450), Liters: 20, CostCents: 1800, IsFull: false},
			{ID: 13, VehicleID: 1, At: at("2026-11-28 12:00"), Odometer: i64(10600), Liters: 25.42, CostCents: 2300, IsFull: true},
			{ID: 14, VehicleID: 1, At: at("2026-12-02 12:00"), Odometer: i64(10900), Liters: 40, CostCents: 3900, IsFull: true},
			// Fit: trip-meter only (km), one fill in November.
			{ID: 20, VehicleID: 2, At: at("2026-11-15 08:00"), TripDistance: f64(400), Liters: 30, CostCents: 3000, IsFull: true},
		},
		Services: []Service{
			{VehicleID: 1, Date: "2026-11-05", Odometer: i64(10200), CostCents: 8999},
			{VehicleID: 1, Date: "2026-10-05", CostCents: 1000},
		},
		Upgrades:  []Upgrade{{VehicleID: 1, Date: "2026-11-30", CostCents: 25000}, {VehicleID: 3, Date: "2026-06-01", CostCents: 100}},
		Expenses:  []Expense{{VehicleID: 2, Date: "2026-11-01", CategoryID: 7, AmountCents: 12000}},
		Attention: []Attention{{VehicleID: 1, Line: "[DUE NOW] Tacoma: Oil change"}},
		Catalogue: Catalogue([]Category{{ID: 7, Name: "Insurance"}}),
	}
}

func TestCompute(t *testing.T) {
	loc := mustLoc(t, "America/Chicago")
	in := testInput(t, loc)
	def := Definition{Name: "Monthly summary", PeriodKind: PeriodPrevMonth, ComparePrevious: true, PerVehicle: true,
		Metrics: []string{MDistance, MEconomy, MFuelSpend, MTotalSpend, MFillUps, MServiceCount, MAvgPrice,
			MCostPerDistance, MRemindersDue, MOtherSpend, CategoryKey(7), CategoryKey(99), MBestEconomy, MWorstEconomy}}
	res, err := Compute(def, in, day(t, loc, "2026-12-01 07:00"))
	if err != nil {
		t.Fatal(err)
	}
	if res.PeriodLabel != "November 2026" || res.PreviousLabel != "October 2026" {
		t.Errorf("labels %q / %q", res.PeriodLabel, res.PreviousLabel)
	}
	if len(res.MissingMetrics) != 1 || res.MissingMetrics[0] != CategoryKey(99) {
		t.Errorf("missing = %v", res.MissingMetrics)
	}
	tot := res.Total
	// Tacoma: 10600 - 10000 (last reading before Nov) = 600 mi. Fit: 400 km trip = 248.5 mi.
	if d := val(tot, MDistance); d == nil || *d < 848.4 || *d > 848.6 {
		t.Errorf("distance = %v", d)
	}
	if v := *val(tot, MFuelSpend); v != 113 {
		t.Errorf("fuel spend = %v", v)
	}
	// total: fuel 113 + service 89.99 + upgrade 250 + other 120
	if v := *val(tot, MTotalSpend); v != 572.99 {
		t.Errorf("total spend = %v", v)
	}
	if v := *val(tot, MFillUps); v != 4 {
		t.Errorf("fill-ups = %v", v)
	}
	if v := *val(tot, MRemindersDue); v != 1 {
		t.Errorf("attention = %v", v)
	}
	if v := *val(tot, CategoryKey(7)); v != 120 {
		t.Errorf("insurance = %v", v)
	}
	if _, ok := tot.Previous[MRemindersDue]; ok {
		t.Error("snapshot metric has a previous value")
	}
	if v := tot.Previous[MFuelSpend]; v == nil || *v != 50 {
		t.Errorf("previous fuel = %v", v)
	}
	// October has no measured segment (the anchor is the first fill).
	if v := tot.Previous[MEconomy]; v != nil {
		t.Errorf("previous economy = %v", *v)
	}
	if e := val(tot, MEconomy); e == nil || *e < 20 || *e > 40 {
		t.Errorf("economy = %v", e)
	}
	if b, w := val(tot, MBestEconomy), val(tot, MWorstEconomy); b == nil || w == nil || *b < *w {
		t.Errorf("best %v worst %v", b, w)
	}
	// Per vehicle: archived car with no activity in either period is left out.
	if len(res.Vehicles) != 2 {
		t.Fatalf("vehicles = %d", len(res.Vehicles))
	}
	tac := res.Vehicles[0]
	if *val(tac, MDistance) != 600 || *val(tac, MServiceCount) != 1 {
		t.Errorf("tacoma distance %v services %v", *val(tac, MDistance), *val(tac, MServiceCount))
	}
	if len(res.Attention) != 1 {
		t.Errorf("attention lines = %v", res.Attention)
	}

	// Output formats.
	txt := res.Text("https://vet.example/")
	for _, want := range []string{"Monthly summary", "November 2026", "Distance driven", "$572.99", "was $50.00", "Oil change"} {
		if !strings.Contains(txt, want) {
			t.Errorf("text missing %q:\n%s", want, txt)
		}
	}
	h, err := res.HTML("https://vet.example/")
	if err != nil || !strings.Contains(h, "$572.99") {
		t.Errorf("html: %v", err)
	}
	b, err := res.CSV()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
	if err != nil || rows[0][9] != "change_pct" || len(rows) < 10 {
		t.Errorf("csv rows %d err %v", len(rows), err)
	}
}

func TestComputeNewVehicleAndEmpty(t *testing.T) {
	loc := time.UTC
	in := Input{
		Units:    Units{Distance: "km", Volume: "l", Economy: "l_100km", Currency: "EUR"},
		Vehicles: []Vehicle{{ID: 1, Name: "New", OdometerUnit: "km"}},
		Fills: []Fill{
			{ID: 1, VehicleID: 1, At: day(t, loc, "2026-11-02 10:00"), Odometer: i64(100), Liters: 40, CostCents: 6000, IsFull: true},
			{ID: 2, VehicleID: 1, At: day(t, loc, "2026-11-20 10:00"), Odometer: i64(600), Liters: 35, CostCents: 5000, IsFull: true},
		},
		Catalogue: Catalogue(nil),
	}
	res, err := Compute(Definition{Name: "x", PeriodKind: PeriodPrevMonth, Metrics: []string{MDistance, MEconomy, MCostPerDistance, "expense_category:5"}},
		in, day(t, loc, "2026-12-01 07:00"))
	if err != nil {
		t.Fatal(err)
	}
	// No reading before the period: first reading in it is the base.
	if v := *val(res.Total, MDistance); v != 500 {
		t.Errorf("distance = %v", v)
	}
	if v := *val(res.Total, MEconomy); v != 7 { // 35 L / 500 km
		t.Errorf("economy = %v", v)
	}
	if len(res.MissingMetrics) != 1 { // a category the user does not have
		t.Errorf("missing = %v", res.MissingMetrics)
	}
	// Empty period: distance unknown, spends zero, ratios n/a.
	res, _ = Compute(Definition{Name: "x", PeriodKind: PeriodPrevMonth, Metrics: []string{MDistance, MCostPerDistance}},
		in, day(t, loc, "2027-03-01 07:00"))
	if val(res.Total, MDistance) != nil || val(res.Total, MCostPerDistance) != nil {
		t.Errorf("empty period values = %v", res.Total.Values)
	}
	if _, err := Compute(Definition{PeriodKind: PeriodPrevMonth, Metrics: []string{"nope"}}, in, time.Now()); err != ErrNoMetrics {
		t.Errorf("err = %v", err)
	}
}

func TestFormatting(t *testing.T) {
	u := Units{Distance: "mi", Volume: "gal_us", Economy: "mpg_us", Currency: "USD"}
	cases := map[string]string{
		FormatValue(KindDistance, f64(12345.6), u):             "12,346 mi",
		FormatValue(KindMoney, f64(1234567.5), u):              "$1,234,567.50",
		FormatValue(KindMoney, f64(-3), u):                     "-$3.00",
		FormatValue(KindPrice, f64(3.4567), u):                 "$3.457/gal",
		FormatValue(KindEconomy, f64(27.44), u):                "27.4 MPG",
		FormatValue(KindCount, f64(3), u):                      "3",
		FormatValue(KindMoney, nil, u):                         "n/a",
		FormatValue(KindMoney, f64(5), Units{Currency: "SEK"}): "SEK 5.00",
		Change(f64(112), f64(100)):                             "+12%",
		Change(f64(90), f64(100)):                              "-10%",
		Change(f64(5), f64(0)):                                 "",
		Change(f64(0), f64(0)):                                 "0%",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestRenderEscapes(t *testing.T) {
	res := Result{Name: `=HYPERLINK("x")<script>`, PeriodLabel: "November 2026", PeriodStart: "2026-11-01", PeriodEnd: "2026-11-30",
		Units: Units{Currency: "USD"}, Metrics: []Metric{{Key: MFuelSpend, Label: "Fuel spend", Kind: KindMoney}},
		Total: Section{Name: "@SUM(1)", Values: map[string]*float64{MFuelSpend: f64(1)}}, VehicleCount: 1}
	h, err := res.HTML("javascript:alert(1)")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(h, "<script>") || strings.Contains(h, "javascript:") {
		t.Error("html not escaped")
	}
	b, _ := res.CSV()
	rows, _ := csv.NewReader(bytes.NewReader(b)).ReadAll()
	if !strings.HasPrefix(rows[1][0], "'=") || !strings.HasPrefix(rows[1][3], "'@") {
		t.Errorf("csv injection not neutralised: %v", rows[1])
	}
}

func TestCategoryKey(t *testing.T) {
	if id, ok := categoryID(CategoryKey(42)); !ok || id != 42 {
		t.Error("round trip")
	}
	for _, bad := range []string{"expense_category:", "expense_category:-1", "expense_category:1x", "expense_category:0", "other"} {
		if _, ok := categoryID(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestCharts(t *testing.T) {
	loc := time.UTC
	odo := func(n int64) *int64 { return &n }
	in := Input{
		Units:     Units{Distance: "mi", Volume: "gal_us", Economy: "mpg_us", Currency: "USD"},
		Vehicles:  []Vehicle{{ID: 1, Name: "Truck", OdometerUnit: "mi"}, {ID: 2, Name: "Hatch <b>", OdometerUnit: "mi"}},
		Catalogue: Catalogue(nil),
		Fills: []Fill{
			{ID: 1, VehicleID: 1, At: day(t, loc, "2026-10-05 08:00"), Odometer: odo(1000), Liters: 40, CostCents: 4000, IsFull: true},
			{ID: 2, VehicleID: 1, At: day(t, loc, "2026-11-05 08:00"), Odometer: odo(1300), Liters: 40, CostCents: 5000, IsFull: true},
		},
		Services:  []Service{{VehicleID: 2, Date: "2026-11-10", CostCents: 7000, Repair: true}, {VehicleID: 2, Date: "2026-11-10", CostCents: 2000}},
		Attention: []Attention{{VehicleID: 1, Line: "[DUE NOW] Truck: Oil change (in 0 days)"}},
	}
	def := Definition{Name: "Monthly", PeriodKind: PeriodPrevMonth, ComparePrevious: true, PerVehicle: true,
		Metrics: []string{MDistance, MEconomy, MFuelSpend, MTotalSpend, MFillUps, MRemindersDue}}
	res, err := Compute(def, in, day(t, loc, "2026-12-01 07:00"))
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(res.Breakdown) != "[{Repairs 70} {Fuel 50} {Maintenance 20}]" {
		t.Errorf("breakdown = %+v", res.Breakdown)
	}
	// Service spend alone is drawn as its two parts.
	def.Metrics = []string{MServiceSpend}
	if only, err := Compute(def, in, day(t, loc, "2026-12-01 07:00")); err != nil || fmt.Sprint(only.Breakdown) != "[{Repairs 70} {Maintenance 20}]" || *only.Total.Values[MServiceSpend] != 90 {
		t.Errorf("service only = %+v %v", only, err)
	}
	if len(res.Trend) != 6 || res.Trend[5].Label != "Nov" || res.Trend[0].Spend != nil || *res.Trend[4].Spend != 40 || *res.Trend[5].Spend != 140 {
		t.Errorf("trend = %+v", res.Trend)
	}
	h, err := res.HTML("https://app.example/")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Where the money went", "Total spend, last 6 months", "By vehicle", "DUE NOW", "Hatch &lt;b&gt;",
		"▲ up 250% from $40.00", "More figures", "Fill-ups", "prefers-color-scheme: dark", `height="84"`} {
		if !strings.Contains(h, want) {
			t.Errorf("html is missing %q", want)
		}
	}
	for _, not := range []string{"<img", "<script", "<svg", "ZgotmplZ", "Hatch <b>"} {
		if strings.Contains(h, not) {
			t.Errorf("html contains %q", not)
		}
	}
	if text := res.Text(""); !strings.Contains(text, "Total spend, last 6 months") || !strings.Contains(text, "- Nov: $140.00") {
		t.Errorf("text lacks the chart figures:\n%s", text)
	}

	// The app's preview is drawn from the same layout as the email.
	view := res.View("")
	b, err := json.Marshal(view)
	if err != nil || strings.Contains(string(b), "null") || len(view.Charts) != 2 || len(view.Money) != 3 || len(view.Vehicles) != 2 {
		t.Errorf("view = %s, %v", b, err)
	}

	// Part-months have no trend.
	def.PeriodKind = PeriodMTD
	if res, err = Compute(def, in, day(t, loc, "2026-11-20 07:00")); err != nil || res.Trend != nil {
		t.Errorf("month to date trend = %+v, %v", res.Trend, err)
	}

	months := Months(in, 2026, day(t, loc, "2026-11-20 07:00"))
	if len(months) != 12 || *months[9].Spend != 40 || *months[10].Spend != 140 || months[11].Spend != nil || months[0].Spend != nil {
		t.Errorf("months = %+v", months)
	}
}
