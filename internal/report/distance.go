package report

import (
	"math"
	"time"
)

// Reading is an odometer value on a date.
type Reading struct {
	At  time.Time
	Odo int64
}

// splitAfterDays is how long before a period the last earlier reading may be
// before the miles since it stop counting wholly towards that period.
const splitAfterDays = 14

// Driven is the distance covered in the period beginning at start, in the
// odometer's unit: the highest reading in the period minus the last reading
// before it. When that earlier reading is more than splitAfterDays old, the
// miles up to the first reading in the period are spread evenly over time and
// only the period's share counts; estimated is then true. With no earlier
// reading the lowest one in the period is the starting point. ok is false when
// the period has no readings.
func Driven(readings []Reading, start time.Time, inPeriod func(time.Time) bool) (distance float64, estimated, ok bool) {
	var first, base Reading
	var high, low int64
	hasBase := false
	for _, r := range readings {
		switch {
		case inPeriod(r.At):
			if !ok {
				first, high, low, ok = r, r.Odo, r.Odo, true
				continue
			}
			high, low = max(high, r.Odo), min(low, r.Odo)
			if d := daysBetween(first.At, r.At); d < 0 || (d == 0 && r.Odo < first.Odo) {
				first = r
			}
		case r.At.Before(start):
			// Of equal readings the latest counts: the vehicle had not moved.
			if !hasBase || r.Odo > base.Odo || (r.Odo == base.Odo && r.At.After(base.At)) {
				base, hasBase = r, true
			}
		}
	}
	if !ok {
		return 0, false, false
	}
	if !hasBase {
		return float64(high - low), false, true
	}
	from := float64(base.Odo)
	if before := daysBetween(base.At, start); before > splitAfterDays && first.Odo > base.Odo {
		share := float64(before) / float64(daysBetween(base.At, first.At))
		from += float64(first.Odo-base.Odo) * share
		estimated = true
	}
	return math.Max(float64(high)-from, 0), estimated, true
}
