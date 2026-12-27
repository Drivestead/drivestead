package odometer

import (
	"math"
	"testing"
	"time"
)

var today = day("2026-12-18")

func day(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

// steady returns n readings every `every` days, ending `endAgo` days before
// today, gaining perDay units a day from start.
func steady(n, every, endAgo int, start int64, perDay float64) []Reading {
	out := make([]Reading, n)
	for i := range n {
		ago := endAgo + (n-1-i)*every
		elapsed := (i) * every
		out[i] = Reading{Day: today.AddDate(0, 0, -ago), Odometer: start + int64(math.Round(perDay*float64(elapsed)))}
	}
	return out
}

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

func TestSteadyDrivingIsHighConfidence(t *testing.T) {
	// Weekly fill-ups for a year, 40 mi/day, last one 3 days ago.
	r := steady(52, 7, 3, 30_000, 40)
	p := Project(Input{Readings: r, Today: today})
	if p.Confidence != ConfidenceHigh || p.Reason != "" {
		t.Fatalf("confidence = %s (%s), want high", p.Confidence, p.Reason)
	}
	if !near(p.RatePerDay, 40, 0.01) {
		t.Fatalf("rate = %v, want 40", p.RatePerDay)
	}
	last := r[len(r)-1].Odometer
	if p.Odometer != last+120 {
		t.Fatalf("odometer = %d, want %d (last + 3 days × 40)", p.Odometer, last+120)
	}
	if !p.LastDay.Equal(today.AddDate(0, 0, -3)) || p.LastReading != last {
		t.Fatalf("basis = %v %d", p.LastDay, p.LastReading)
	}
}

func TestOutliersBarelyMoveTheRate(t *testing.T) {
	r := steady(20, 7, 2, 50_000, 30)
	// One mistyped reading far too high, one far too low.
	r[8].Odometer *= 10
	r[14].Odometer = 500
	p := Project(Input{Readings: r, Today: today})
	if !near(p.RatePerDay, 30, 1.5) {
		t.Fatalf("rate = %v, want about 30 despite outliers", p.RatePerDay)
	}
}

func TestSameDayReadingsKeepTheHighest(t *testing.T) {
	r := []Reading{
		{today.AddDate(0, 0, -40), 1000},
		{today.AddDate(0, 0, -20), 1400},
		{today.AddDate(0, 0, -20), 1395}, // service record and fill-up on the same day
		{today.AddDate(0, 0, -1), 1780},
	}
	p := Project(Input{Readings: r, Today: today})
	if p.Readings != 3 {
		t.Fatalf("readings = %d, want 3 after same-day dedupe", p.Readings)
	}
	if !near(p.RatePerDay, 20, 0.01) {
		t.Fatalf("rate = %v, want 20", p.RatePerDay)
	}
}

func TestFutureAndZeroReadingsIgnored(t *testing.T) {
	r := steady(10, 7, 1, 10_000, 25)
	r = append(r, Reading{today.AddDate(0, 0, 30), 99_999}, Reading{today.AddDate(0, 0, -5), 0})
	p := Project(Input{Readings: r, Today: today})
	if p.Readings != 10 || !near(p.RatePerDay, 25, 0.01) {
		t.Fatalf("readings %d rate %v: future-dated and zero readings must be ignored", p.Readings, p.RatePerDay)
	}
}

func TestNoEstimate(t *testing.T) {
	tests := []struct {
		name   string
		in     Input
		reason string
	}{
		{"archived", Input{Readings: steady(30, 7, 1, 1000, 30), Today: today, Archived: true}, ReasonArchived},
		{"no readings", Input{Today: today}, ReasonTooFew},
		{"one reading", Input{Readings: steady(1, 7, 1, 1000, 30), Today: today}, ReasonTooFew},
		{"span under two weeks", Input{Readings: steady(3, 6, 1, 1000, 30), Today: today}, ReasonShortHistory},
		{"last reading over 90 days ago", Input{Readings: steady(30, 7, 91, 1000, 30), Today: today}, ReasonStale},
		{"one reading, over 90 days ago", Input{Readings: steady(1, 7, 91, 1000, 30), Today: today}, ReasonStale},
		{"not driven", Input{Readings: steady(10, 7, 1, 1000, 0), Today: today}, ReasonNotDriven},
		{"going backwards", Input{Readings: []Reading{{today.AddDate(0, 0, -60), 5000}, {today.AddDate(0, 0, -30), 4000}, {today.AddDate(0, 0, -1), 3000}}, Today: today}, ReasonNotDriven},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := Project(tc.in)
			if p.Usable() || p.Confidence != ConfidenceNone || p.Reason != tc.reason {
				t.Fatalf("got %s/%s, want none/%s", p.Confidence, p.Reason, tc.reason)
			}
			if p.Alerting() {
				t.Fatal("no estimate must never alert")
			}
			if _, ok := p.DaysUntil(1_000_000); ok {
				t.Fatal("no estimate must give no date")
			}
		})
	}
}

func TestStaleBoundary(t *testing.T) {
	if p := Project(Input{Readings: steady(30, 7, 90, 1000, 30), Today: today}); !p.Usable() {
		t.Fatalf("90 days without a reading should still project, got %s/%s", p.Confidence, p.Reason)
	}
}

func TestConfidenceGrades(t *testing.T) {
	tests := []struct {
		name       string
		r          []Reading
		confidence string
		reason     string
	}{
		{"few readings, short span", steady(3, 10, 1, 1000, 30), ConfidenceLow, ReasonFewReadings},
		{"three readings over 30 days", steady(3, 15, 1, 1000, 30), ConfidenceMedium, ReasonFewReadings},
		{"four readings over 60 days", steady(4, 20, 1, 1000, 30), ConfidenceMedium, ReasonFewReadings},
		{"good data but last reading 45 days ago", steady(20, 7, 45, 1000, 30), ConfidenceMedium, ReasonAgingReadings},
		{"few readings, last one 80 days ago", steady(2, 40, 80, 1000, 30), ConfidenceLow, ReasonAgingReadings},
		{"monthly readings (gap 70 days once)", append(steady(6, 30, 131, 1000, 30), steady(3, 30, 1, 1000+30*(150+70), 30)...), ConfidenceMedium, ReasonIrregular},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := Project(Input{Readings: tc.r, Today: today})
			if p.Confidence != tc.confidence || p.Reason != tc.reason {
				t.Fatalf("got %s/%s, want %s/%s", p.Confidence, p.Reason, tc.confidence, tc.reason)
			}
			if p.Alerting() != (tc.confidence != ConfidenceLow) {
				t.Fatalf("alerting = %v for %s", p.Alerting(), tc.confidence)
			}
		})
	}
}

// A summer-only car: driven weekly May to September, stored the rest of the
// year. The gap shows as irregular, so the estimate is low confidence and
// never drives a status change.
func TestSeasonalVehicleIsLowConfidence(t *testing.T) {
	var r []Reading
	odo := int64(20_000)
	for d := day("2026-05-01"); d.Before(day("2026-10-01")); d = d.AddDate(0, 0, 7) {
		r = append(r, Reading{d, odo})
		odo += 7 * 50
	}
	// Last season too, so the window holds the winter gap.
	var prev []Reading
	podo := int64(12_000)
	for d := day("2025-05-01"); d.Before(day("2025-10-01")); d = d.AddDate(0, 0, 7) {
		prev = append(prev, Reading{d, podo})
		podo += 7 * 50
	}
	r = append(prev, r...)
	p := Project(Input{Readings: r, Today: day("2026-11-15")})
	if p.Confidence != ConfidenceLow || p.Reason != ReasonIrregular {
		t.Fatalf("got %s/%s, want low/irregular", p.Confidence, p.Reason)
	}
	if p.Alerting() {
		t.Fatal("seasonal estimate must not alert")
	}
	// The in-season rate is 50/day; the rate used counts the winter idle
	// time, so it is the window average, well under that.
	first, last := r[0], r[len(r)-1]
	from := last.Day.AddDate(0, 0, -WindowDays)
	for _, x := range r {
		if !x.Day.Before(from) {
			first = x
			break
		}
	}
	avg := float64(last.Odometer-first.Odometer) / float64(daysBetween(first.Day, last.Day))
	if !near(p.RatePerDay, avg, 0.01) || p.RatePerDay > 30 {
		t.Fatalf("rate = %v, want the window average %v (not the 50/day in-season rate)", p.RatePerDay, avg)
	}
}

// A car driven a few times a year: a drive with a fill-up at each end every few
// months. After a while without a reading there is no estimate. A new reading
// brings one back, at the pace of the whole year and with low confidence.
func TestRarelyDrivenVehicle(t *testing.T) {
	r := []Reading{
		{day("2025-12-20"), 40_000}, {day("2025-12-21"), 40_200},
		{day("2026-04-10"), 40_210}, {day("2026-04-11"), 40_400},
		{day("2026-07-28"), 40_410}, {day("2026-07-29"), 40_600},
	}
	if p := Project(Input{Readings: r, Today: today}); p.Usable() || p.Reason != ReasonStale || !p.LastDay.Equal(day("2026-07-29")) {
		t.Fatalf("before the new reading: got %s/%s, last %v", p.Confidence, p.Reason, p.LastDay)
	}
	r = append(r, Reading{day("2026-12-16"), 40_610}, Reading{day("2026-12-17"), 40_800})
	p := Project(Input{Readings: r, Today: today})
	if p.Confidence != ConfidenceLow || p.Reason != ReasonIrregular || p.Alerting() {
		t.Fatalf("after the new reading: got %s/%s, want low/irregular", p.Confidence, p.Reason)
	}
	// 800 in a year is about 2 a day, not the 200 of a driving day.
	if p.RatePerDay < 1 || p.RatePerDay > 800.0/362 {
		t.Fatalf("rate = %v, want the pace of the whole year at most", p.RatePerDay)
	}
}

func TestKnownMaxIsAFloor(t *testing.T) {
	r := steady(10, 7, 1, 10_000, 10)
	p := Project(Input{Readings: r, Today: today, KnownMax: 50_000})
	if p.Odometer != 50_000 {
		t.Fatalf("odometer = %d, want the known max 50000", p.Odometer)
	}
}

func TestWindowUsesTheLastYearOnly(t *testing.T) {
	// Two years ago the car did 100/day; for the last year 20/day.
	old := steady(30, 7, 400, 0, 100)
	recent := steady(52, 7, 1, old[len(old)-1].Odometer+5000, 20)
	p := Project(Input{Readings: append(old, recent...), Today: today})
	if !near(p.RatePerDay, 20, 0.01) {
		t.Fatalf("rate = %v, want 20 from the last year only", p.RatePerDay)
	}
	if p.SpanDays > WindowDays {
		t.Fatalf("span %d exceeds window", p.SpanDays)
	}
}

func TestMaxPointsCap(t *testing.T) {
	// Daily readings for a year: more than MaxPoints, still the right rate.
	r := steady(365, 1, 0, 1000, 33)
	p := Project(Input{Readings: r, Today: today})
	if p.Readings != MaxPoints || !near(p.RatePerDay, 33, 0.01) {
		t.Fatalf("readings %d rate %v", p.Readings, p.RatePerDay)
	}
}

func TestDaysUntil(t *testing.T) {
	p := Projection{Confidence: ConfidenceHigh, RatePerDay: 40, Odometer: 10_000}
	tests := []struct {
		target int64
		days   int
		ok     bool
	}{
		{10_000, 0, true},
		{10_001, 1, true}, // reached during tomorrow
		{10_040, 1, true}, // exactly one day
		{10_041, 2, true}, // a bit more
		{9_960, -1, true}, // passed a day ago
		{9_959, -1, true}, // passed during yesterday
		{9_920, -2, true}, // two days ago
		{10_000 + 40*MaxHorizonDays, MaxHorizonDays, true},
		{10_000 + 40*MaxHorizonDays + 40, 0, false}, // too far out to show
	}
	for _, tc := range tests {
		d, ok := p.DaysUntil(tc.target)
		if d != tc.days || ok != tc.ok {
			t.Errorf("DaysUntil(%d) = %d,%v want %d,%v", tc.target, d, ok, tc.days, tc.ok)
		}
	}
	if _, ok := (Projection{Confidence: ConfidenceLow, RatePerDay: 0}).DaysUntil(1); ok {
		t.Fatal("zero rate must give no date")
	}
}

func TestShortSpanWithManyReadings(t *testing.T) {
	// Twelve weekly readings: plenty of points, but only 77 days of history.
	p := Project(Input{Readings: steady(12, 7, 1, 1000, 30), Today: today})
	if p.Confidence != ConfidenceMedium || p.Reason != ReasonShortHistory {
		t.Fatalf("got %s/%s, want medium/short_history", p.Confidence, p.Reason)
	}
}
