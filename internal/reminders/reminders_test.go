package reminders

import (
	"errors"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/odometer"
)

func d(s string) time.Time   { t, _ := ParseDate(s); return t }
func i64(v int64) *int64     { return &v }
func ip(v int) *int          { return &v }
func dp(s string) *time.Time { t := d(s); return &t }

func TestClassify(t *testing.T) {
	tests := []struct {
		rem, lead, over int64
		want            string
	}{
		{1001, 1000, 500, StatusOK},
		{1000, 1000, 500, StatusUpcoming},
		{1, 1000, 500, StatusUpcoming},
		{0, 1000, 500, StatusDue},
		{-499, 1000, 500, StatusDue},
		{-500, 1000, 500, StatusOverdue},
		{-10000, 1000, 500, StatusOverdue},
		{0, 0, 0, StatusDue},
		{-1, 0, 0, StatusOverdue},
		{1, 0, 0, StatusOK},
	}
	for _, tc := range tests {
		if got := classify(tc.rem, tc.lead, tc.over); got != tc.want {
			t.Errorf("classify(%d, lead %d, over %d) = %s, want %s", tc.rem, tc.lead, tc.over, got, tc.want)
		}
	}
}

func TestEvaluate(t *testing.T) {
	th := Thresholds{LeadDistance: 500, LeadDays: 14, OverdueDistance: 500, OverdueDays: 14}
	today := d("2026-06-15")
	tests := []struct {
		name string
		in   Input
		want string
	}{
		{"distance ok", Input{Mode: ModeDistance, DueOdometer: i64(20000), Odometer: 19000, OdoKnown: true, Today: today}, StatusOK},
		{"distance upcoming", Input{Mode: ModeDistance, DueOdometer: i64(20000), Odometer: 19600, OdoKnown: true, Today: today}, StatusUpcoming},
		{"distance due", Input{Mode: ModeDistance, DueOdometer: i64(20000), Odometer: 20100, OdoKnown: true, Today: today}, StatusDue},
		{"distance overdue", Input{Mode: ModeDistance, DueOdometer: i64(20000), Odometer: 20600, OdoKnown: true, Today: today}, StatusOverdue},
		{"distance unknown odometer", Input{Mode: ModeDistance, DueOdometer: i64(20000), Today: today}, StatusOK},
		{"date upcoming", Input{Mode: ModeDate, DueDate: dp("2026-06-20"), Today: today}, StatusUpcoming},
		{"date due today", Input{Mode: ModeDate, DueDate: dp("2026-06-15"), Today: today}, StatusDue},
		{"date overdue", Input{Mode: ModeDate, DueDate: dp("2026-05-01"), Today: today}, StatusOverdue},
		{"date mode ignores odometer", Input{Mode: ModeDate, DueDate: dp("2027-01-01"), DueOdometer: i64(1), Odometer: 99999, OdoKnown: true, Today: today}, StatusOK},
		{"either: worse of the two (date)", Input{Mode: ModeEither, DueOdometer: i64(30000), Odometer: 10000, OdoKnown: true, DueDate: dp("2026-06-01"), Today: today}, StatusOverdue},
		{"either: worse of the two (distance)", Input{Mode: ModeEither, DueOdometer: i64(10100), Odometer: 10000, OdoKnown: true, DueDate: dp("2027-06-01"), Today: today}, StatusUpcoming},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Evaluate(tc.in, th).Status; got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
	r := Evaluate(Input{Mode: ModeEither, DueOdometer: i64(20000), Odometer: 20250, OdoKnown: true, DueDate: dp("2026-06-10"), Today: today}, th)
	if *r.DistanceRemaining != -250 || *r.DaysRemaining != -5 {
		t.Fatalf("remaining = %d / %d, want -250 / -5", *r.DistanceRemaining, *r.DaysRemaining)
	}
}

func TestAddMonths(t *testing.T) {
	tests := []struct {
		in   string
		n    int
		want string
	}{
		{"2026-01-31", 1, "2026-02-28"},
		{"2028-01-31", 1, "2028-02-29"},
		{"2026-03-31", 1, "2026-04-30"},
		{"2026-11-15", 3, "2027-02-15"},
		{"2026-08-31", 6, "2027-02-28"},
		{"2026-05-10", 12, "2027-05-10"},
		{"2026-05-10", 0, "2026-05-10"},
	}
	for _, tc := range tests {
		if got := AddMonths(d(tc.in), tc.n).Format(time.DateOnly); got != tc.want {
			t.Errorf("AddMonths(%s, %d) = %s, want %s", tc.in, tc.n, got, tc.want)
		}
	}
}

func TestNext(t *testing.T) {
	s := Schedule{Mode: ModeEither, IntervalDistance: i64(5000), IntervalMonths: ip(6)}
	odo, date, err := Next(s, i64(42000), d("2026-01-31"), nil)
	if err != nil || *odo != 47000 || date.Format(time.DateOnly) != "2026-07-31" {
		t.Fatalf("got %v %v %v", odo, date, err)
	}
	// Unknown service odometer rolls forward from the previous due point.
	odo, _, err = Next(Schedule{Mode: ModeDistance, IntervalDistance: i64(5000)}, nil, d("2026-01-01"), i64(40000))
	if err != nil || *odo != 45000 {
		t.Fatalf("roll forward: got %v %v", odo, err)
	}
	if _, _, err := Next(Schedule{Mode: ModeDistance, IntervalDistance: i64(5000)}, nil, d("2026-01-01"), nil); err == nil {
		t.Fatal("expected error without any odometer")
	}
	if _, _, err := Next(Schedule{Mode: ModeDate}, nil, d("2026-01-01"), nil); !errors.Is(err, ErrNotRecurring) {
		t.Fatalf("one-off: got %v", err)
	}
	// Date mode leaves odometer nil.
	odo, date, err = Next(Schedule{Mode: ModeDate, IntervalMonths: ip(12)}, i64(1), d("2026-02-28"), nil)
	if err != nil || odo != nil || date.Format(time.DateOnly) != "2027-02-28" {
		t.Fatalf("date mode: %v %v %v", odo, date, err)
	}
}

func TestTodayUsesTimeZone(t *testing.T) {
	now := time.Date(2026, 3, 1, 3, 0, 0, 0, time.UTC) // still Feb 28 in Los Angeles
	if got := Today(now, "America/Los_Angeles").Format(time.DateOnly); got != "2026-02-28" {
		t.Fatalf("got %s", got)
	}
	if got := Today(now, "not/a-zone").Format(time.DateOnly); got != "2026-03-01" {
		t.Fatalf("invalid zone should fall back to UTC, got %s", got)
	}
}

func proj(conf string, odo int64, rate float64) *odometer.Projection {
	return &odometer.Projection{Confidence: conf, Odometer: odo, RatePerDay: rate}
}

func TestEvaluateWithProjection(t *testing.T) {
	th := Thresholds{LeadDistance: 500, LeadDays: 14, OverdueDistance: 500, OverdueDays: 14}
	today := d("2026-06-15")
	base := func(p *odometer.Projection) Input {
		// Last recorded reading 19,000; due at 20,000.
		return Input{Mode: ModeDistance, DueOdometer: i64(20000), Odometer: 19000, OdoKnown: true, Today: today, Projection: p}
	}
	tests := []struct {
		name      string
		in        Input
		status    string
		estimated bool
		projDays  *int
		projRem   *int64
	}{
		{"no projection", base(nil), StatusOK, false, nil, nil},
		{"far off: date only", base(proj(odometer.ConfidenceHigh, 19100, 10)), StatusOK, false, ip(90), i64(900)},
		{"inside lead distance: estimated upcoming", base(proj(odometer.ConfidenceHigh, 19600, 10)), StatusUpcoming, true, ip(40), i64(400)},
		{"inside lead days only: estimated upcoming", base(proj(odometer.ConfidenceMedium, 19300, 100)), StatusUpcoming, true, ip(7), i64(700)},
		{"projected past: estimated due", base(proj(odometer.ConfidenceHigh, 20100, 50)), StatusDue, true, ip(-2), i64(-100)},
		{"projected well past: estimated overdue", base(proj(odometer.ConfidenceHigh, 20600, 40)), StatusOverdue, true, ip(-15), i64(-600)},
		{"low confidence: date shown, status unchanged", base(proj(odometer.ConfidenceLow, 20600, 40)), StatusOK, false, ip(-15), i64(-600)},
		{"unusable projection ignored", base(&odometer.Projection{Confidence: odometer.ConfidenceNone}), StatusOK, false, nil, nil},
		{"beyond horizon: nothing", base(proj(odometer.ConfidenceHigh, 19000, 0.0001)), StatusOK, false, nil, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := Evaluate(tc.in, th)
			if r.Status != tc.status || r.Estimated != tc.estimated {
				t.Fatalf("status %s estimated %v, want %s %v", r.Status, r.Estimated, tc.status, tc.estimated)
			}
			if (r.ProjectedDays == nil) != (tc.projDays == nil) || (tc.projDays != nil && *r.ProjectedDays != *tc.projDays) {
				t.Fatalf("projected days = %v, want %v", deref(r.ProjectedDays), deref(tc.projDays))
			}
			if (r.ProjectedDistanceRemaining == nil) != (tc.projRem == nil) || (tc.projRem != nil && *r.ProjectedDistanceRemaining != *tc.projRem) {
				t.Fatalf("projected remaining = %v, want %v", r.ProjectedDistanceRemaining, tc.projRem)
			}
			// The recorded distance remaining is never replaced by the estimate.
			if *r.DistanceRemaining != 1000 {
				t.Fatalf("recorded remaining = %d, want 1000", *r.DistanceRemaining)
			}
		})
	}
}

func deref(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestProjectionNeverMasksARecordedStatus(t *testing.T) {
	th := Thresholds{LeadDistance: 500, OverdueDistance: 500}
	// Recorded reading is already past due: the real reading decides, the
	// projection adds nothing and nothing is marked estimated.
	r := Evaluate(Input{Mode: ModeDistance, DueOdometer: i64(20000), Odometer: 20700, OdoKnown: true,
		Today: d("2026-06-15"), Projection: proj(odometer.ConfidenceHigh, 21000, 40)}, th)
	if r.Status != StatusOverdue || r.Estimated || r.ProjectedDays != nil {
		t.Fatalf("got %s estimated=%v projected=%v", r.Status, r.Estimated, r.ProjectedDays)
	}
	// Recorded upcoming, projection says only upcoming too: not estimated.
	r = Evaluate(Input{Mode: ModeDistance, DueOdometer: i64(20000), Odometer: 19700, OdoKnown: true,
		Today: d("2026-06-15"), Projection: proj(odometer.ConfidenceHigh, 19750, 1)}, Thresholds{LeadDistance: 500})
	if r.Status != StatusUpcoming || r.Estimated {
		t.Fatalf("got %s estimated=%v, want upcoming from the real reading", r.Status, r.Estimated)
	}
}

func TestProjectionModes(t *testing.T) {
	th := Thresholds{LeadDistance: 500, LeadDays: 14, OverdueDistance: 500, OverdueDays: 14}
	today := d("2026-06-15")
	p := proj(odometer.ConfidenceHigh, 19600, 10) // due at 20,000 in 40 days (Jul 25)
	// Date mode ignores the projection entirely.
	r := Evaluate(Input{Mode: ModeDate, DueDate: dp("2027-01-01"), DueOdometer: i64(20000), Odometer: 19000, OdoKnown: true, Today: today, Projection: p}, th)
	if r.Status != StatusOK || r.ProjectedDays != nil {
		t.Fatalf("date mode: %s %v", r.Status, r.ProjectedDays)
	}
	// Either mode, date comes first (Jul 1 before Jul 25): projection dropped.
	r = Evaluate(Input{Mode: ModeEither, DueDate: dp("2026-07-01"), DueOdometer: i64(20000), Odometer: 19000, OdoKnown: true, Today: today, Projection: p}, th)
	if r.ProjectedDays != nil || r.Estimated {
		t.Fatalf("either, date first: projected %v estimated %v", r.ProjectedDays, r.Estimated)
	}
	// Either mode, mileage comes first: projection applies.
	r = Evaluate(Input{Mode: ModeEither, DueDate: dp("2026-12-01"), DueOdometer: i64(20000), Odometer: 19000, OdoKnown: true, Today: today, Projection: p}, th)
	if r.ProjectedDays == nil || *r.ProjectedDays != 40 || r.Status != StatusUpcoming || !r.Estimated {
		t.Fatalf("either, mileage first: %v %s %v", deref(r.ProjectedDays), r.Status, r.Estimated)
	}
	// No recorded odometer at all (new vehicle) but an estimate: still applies.
	r = Evaluate(Input{Mode: ModeDistance, DueOdometer: i64(20000), Today: today, Projection: p}, th)
	if r.DistanceRemaining != nil || r.ProjectedDays == nil || !r.Estimated {
		t.Fatalf("unknown odometer: %v %v %v", r.DistanceRemaining, r.ProjectedDays, r.Estimated)
	}
}
