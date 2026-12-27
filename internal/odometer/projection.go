// Package odometer estimates a vehicle's current odometer from its recent
// driving rate, so mileage-based services can be given a predicted due date.
//
// Everything here is computed on the fly from readings already stored (fuel
// logs, service records, upgrades and the purchase odometer); nothing is
// persisted. The estimate is deliberately conservative: it reports how
// confident it is, and callers only let medium or high confidence estimates
// change a reminder's status.
package odometer

import (
	"math"
	"sort"
	"time"
)

// Confidence levels, from best to worst. ConfidenceNone means no estimate.
const (
	ConfidenceHigh   = "high"
	ConfidenceMedium = "medium"
	ConfidenceLow    = "low"
	ConfidenceNone   = "none"
)

// Reasons explain a lowered (or missing) confidence. They are stable codes
// the UI maps to text.
const (
	ReasonArchived      = "archived"       // vehicle is archived: not projected
	ReasonTooFew        = "too_few"        // fewer than two usable readings
	ReasonShortHistory  = "short_history"  // readings span too few days (none under 14, lowered under 90)
	ReasonStale         = "stale"          // last reading is too old to project from
	ReasonNotDriven     = "not_driven"     // no distance gained in the window
	ReasonFewReadings   = "few_readings"   // projectable, but on thin data
	ReasonIrregular     = "irregular"      // long gaps between readings (seasonal or stored)
	ReasonAgingReadings = "aging_readings" // last reading is a while ago
)

// Tuning. Changing these changes what users see, so they are documented in
// docs/DECISIONS.md.
const (
	// WindowDays is how far back from the latest reading the rate looks. A
	// full year smooths out seasonal driving (less in winter, road trips in
	// summer) instead of chasing the last few weeks.
	WindowDays = 365
	// MaxStaleDays: with no reading for longer than this, the car may be
	// stored, sold or rarely driven; no estimate is made until a new reading.
	// A gap this long between readings also keeps the estimate at low
	// confidence.
	MaxStaleDays = 90
	// MinSpanDays: readings closer together than this say too little about
	// a typical rate.
	MinSpanDays = 14
	// MaxPoints caps the readings used (the most recent ones), which bounds
	// the O(n²) slope estimate.
	MaxPoints = 200
	// irregularGapDays: a gap between readings longer than this marks the
	// driving as irregular (seasonal or stored): no high confidence, and
	// the rate counts the idle time.
	irregularGapDays = 60
	// MaxHorizonDays: predicted dates further out than this are not shown.
	MaxHorizonDays = 3650
)

// LookbackDays is how far before today callers need to load readings: the
// rate window plus the longest gap since the last reading that still allows
// an estimate.
const LookbackDays = WindowDays + MaxStaleDays

// Reading is one dated odometer value. Day is a civil date at 00:00 UTC.
type Reading struct {
	Day      time.Time
	Odometer int64
}

// Projection is the estimate for one vehicle.
type Projection struct {
	Confidence string  // ConfidenceHigh … ConfidenceNone
	Reason     string  // why confidence is below high, or why there is none
	RatePerDay float64 // odometer units per day; 0 when Confidence is none
	Odometer   int64   // estimated odometer today; 0 when Confidence is none
	// Basis, for display.
	Readings    int       // distinct-day readings in the window
	SpanDays    int       // days from first to last reading in the window
	LastDay     time.Time // date of the latest reading
	LastReading int64     // odometer at the latest reading
}

// Usable reports whether there is an estimate at all.
func (p Projection) Usable() bool { return p.Confidence != ConfidenceNone }

// Alerting reports whether the estimate is good enough to change a
// reminder's status (and so trigger an email). Low-confidence estimates are
// shown but never alert.
func (p Projection) Alerting() bool {
	return p.Confidence == ConfidenceHigh || p.Confidence == ConfidenceMedium
}

// Input is what Project needs.
type Input struct {
	Readings []Reading
	Today    time.Time // civil date at 00:00 UTC, in the user's time zone
	// KnownMax is the highest odometer on record (any date). The estimate is
	// never lower than this.
	KnownMax int64
	Archived bool
}

// Project estimates today's odometer and the daily driving rate.
//
// The rate is the Theil–Sen estimator: the median of the slopes between every
// pair of readings in the window. Unlike a straight line between the first
// and last reading, one mistyped odometer (too high or too low) barely moves
// it, and unlike least squares it isn't dragged around by a single outlier.
// Today's estimate is anchored on the latest reading plus rate × days since.
func Project(in Input) Projection {
	none := func(reason string) Projection { return Projection{Confidence: ConfidenceNone, Reason: reason} }
	if in.Archived {
		return none(ReasonArchived)
	}
	pts := dedupe(in.Readings, in.Today)
	if len(pts) == 0 {
		return none(ReasonTooFew)
	}
	last := pts[len(pts)-1]
	stale := daysBetween(last.Day, in.Today)
	if stale > MaxStaleDays {
		p := none(ReasonStale)
		p.LastDay, p.LastReading = last.Day, last.Odometer
		return p
	}
	// Keep the window ending at the latest reading.
	from := last.Day.AddDate(0, 0, -WindowDays)
	start := sort.Search(len(pts), func(i int) bool { return !pts[i].Day.Before(from) })
	pts = pts[start:]
	if len(pts) > MaxPoints {
		pts = pts[len(pts)-MaxPoints:]
	}
	if len(pts) < 2 {
		return none(ReasonTooFew)
	}
	span := daysBetween(pts[0].Day, last.Day)
	if span < MinSpanDays {
		return none(ReasonShortHistory)
	}
	rate := theilSen(pts)
	gap := maxGap(pts)
	if gap > irregularGapDays {
		// Long gaps (a summer-only car, a car stored for months) mean the
		// median pairwise slope is mostly the in-season rate. Use the
		// window average, which counts the idle time, if it is lower: a
		// later predicted date is the safer mistake for a car that may be
		// sitting in a garage.
		if avg := float64(last.Odometer-pts[0].Odometer) / float64(span); avg < rate {
			rate = avg
		}
	}
	if !(rate > 0) || math.IsInf(rate, 0) {
		return none(ReasonNotDriven)
	}

	est := last.Odometer + int64(math.Round(rate*float64(stale)))
	if est < in.KnownMax {
		est = in.KnownMax
	}
	p := Projection{
		RatePerDay: rate, Odometer: est, Readings: len(pts), SpanDays: span,
		LastDay: last.Day, LastReading: last.Odometer,
	}
	p.Confidence, p.Reason = grade(len(pts), span, stale, gap)
	return p
}

// grade turns the shape of the data into a confidence level, and names the
// main thing holding it back.
func grade(n, span, stale, gap int) (string, string) {
	if n >= 5 && span >= 90 && stale <= 30 && gap <= irregularGapDays {
		return ConfidenceHigh, ""
	}
	conf := ConfidenceLow
	if n >= 3 && span >= 30 && stale <= MaxStaleDays && gap <= MaxStaleDays {
		conf = ConfidenceMedium
	}
	switch {
	case gap > irregularGapDays:
		return conf, ReasonIrregular
	case stale > 30:
		return conf, ReasonAgingReadings
	case n < 5:
		return conf, ReasonFewReadings
	default:
		return conf, ReasonShortHistory
	}
}

// dedupe sorts readings by day, keeps the highest odometer per day and drops
// readings dated after today (a future-dated record is a typo or a plan).
func dedupe(in []Reading, today time.Time) []Reading {
	pts := make([]Reading, 0, len(in))
	for _, r := range in {
		if r.Odometer <= 0 || r.Day.After(today) {
			continue
		}
		pts = append(pts, Reading{Day: civil(r.Day), Odometer: r.Odometer})
	}
	sort.Slice(pts, func(i, j int) bool {
		if !pts[i].Day.Equal(pts[j].Day) {
			return pts[i].Day.Before(pts[j].Day)
		}
		return pts[i].Odometer > pts[j].Odometer
	})
	out := pts[:0]
	for _, r := range pts {
		if len(out) > 0 && out[len(out)-1].Day.Equal(r.Day) {
			continue // same day: the first (highest) wins
		}
		out = append(out, r)
	}
	return out
}

// theilSen returns the median pairwise slope (units per day). Points have
// distinct days, so no pair divides by zero.
func theilSen(pts []Reading) float64 {
	slopes := make([]float64, 0, len(pts)*(len(pts)-1)/2)
	for i := 0; i < len(pts); i++ {
		for j := i + 1; j < len(pts); j++ {
			dt := float64(daysBetween(pts[i].Day, pts[j].Day))
			slopes = append(slopes, float64(pts[j].Odometer-pts[i].Odometer)/dt)
		}
	}
	sort.Float64s(slopes)
	n := len(slopes)
	if n%2 == 1 {
		return slopes[n/2]
	}
	return (slopes[n/2-1] + slopes[n/2]) / 2
}

func maxGap(pts []Reading) int {
	g := 0
	for i := 1; i < len(pts); i++ {
		if d := daysBetween(pts[i-1].Day, pts[i].Day); d > g {
			g = d
		}
	}
	return g
}

// DaysUntil returns the whole days until the odometer is expected to reach
// target, counted from today: positive in the future, negative if the
// estimate says it was passed that many days ago, and ok=false when there is
// no usable estimate or the date is beyond MaxHorizonDays.
func (p Projection) DaysUntil(target int64) (days int, ok bool) {
	if !p.Usable() || !(p.RatePerDay > 0) {
		return 0, false
	}
	rem := float64(target - p.Odometer)
	var d float64
	if rem >= 0 {
		d = math.Ceil(rem / p.RatePerDay) // reached during that day
	} else {
		d = -math.Floor(-rem / p.RatePerDay)
	}
	if math.Abs(d) > MaxHorizonDays {
		return 0, false
	}
	return int(d), true
}

func civil(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func daysBetween(a, b time.Time) int {
	return int(math.Round(civil(b).Sub(civil(a)).Hours() / 24))
}
