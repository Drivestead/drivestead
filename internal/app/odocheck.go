package app

import (
	"fmt"
	"math"
	"sort"
	"strconv"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/economy"
	"github.com/Drivestead/drivestead/internal/units"
)

// Odometer sanity checks for fill-ups.
//
// A typo in one odometer reading wrecks every economy figure around it, so
// the server checks a reading against the vehicle's history before saving.
// Each finding is a warning, not an error: odometer replacements, rollovers
// and back-entered receipts are legitimate, so the client may resubmit with
// confirm_odometer=true to save anyway. Checks:
//
//   - order: a reading lower than an earlier fill-up (by date), higher than a
//     later one, or lower than the odometer at purchase;
//   - jump: distance since the previous fill-up longer than the tank could
//     plausibly cover (tank size estimated from the largest fill on record,
//     times the best economy seen, plus margin), or a flat cap while the
//     vehicle has too little history; skipped when the user says they missed
//     logging the previous fill-up;
//   - economy: a fill that closes a measured segment whose economy is far
//     outside the vehicle's own range;
//   - trip mode: the trip distance gets the same jump check, and when an
//     odometer reading is entered too, the two must roughly agree.

const (
	// minSegmentsForStats is how many measured segments a vehicle needs before
	// its own history replaces the flat limits.
	minSegmentsForStats = 3
	// flatJumpKm caps the distance between fills for a vehicle with little
	// history (about 2,000 mi). Plug-in hybrids can exceed it; it's a warning.
	flatJumpKm = 3200.0
	// rangeMargin is applied to the estimated tank range.
	rangeMargin = 1.5
	// highEconomyFactor and lowEconomyFactor bound a new segment's economy
	// relative to the vehicle's best and median segments.
	highEconomyFactor = 1.5
	lowEconomyFactor  = 0.4
	// tripTolerance is how far trip distance and odometer gap may differ:
	// the larger of this fraction and tripToleranceAbs (vehicle units).
	tripTolerance    = 0.10
	tripToleranceAbs = 20.0
)

// odoWarning is one finding, tied to the form field it concerns.
type odoWarning struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// odoCandidate is the fill-up being saved, in storage units.
type odoCandidate struct {
	ID             int64 // 0 for a new fill-up
	FilledAt       int64
	Odometer       *int64
	TripTenths     *int64
	VolumeMilli    int64
	VolumeUnit     string
	IsFull         bool
	MissedPrevious bool
}

func fmtDist(d float64, unit string) string {
	return groupThousands(int64(math.Round(d))) + " " + unit
}

func groupThousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := ""
	if n < 0 {
		neg, s = "-", s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return neg + s
}

// kmPerLiter returns a segment's economy, or false if it can't be computed.
func kmPerLiter(seg economy.Segment, odoUnit string) (float64, bool) {
	if seg.Liters <= 0 || seg.Distance <= 0 {
		return 0, false
	}
	return units.ToKm(seg.Distance, odoUnit) / seg.Liters, true
}

func median(xs []float64) float64 {
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// sortLogs orders fill-ups the way ListFuelLogs does.
func sortLogs(logs []store.FuelLog) {
	sort.SliceStable(logs, func(i, j int) bool {
		a, b := logs[i], logs[j]
		if a.FilledAt != b.FilledAt {
			return a.FilledAt < b.FilledAt
		}
		ao, bo := int64(-1), int64(-1)
		if a.Odometer != nil {
			ao = *a.Odometer
		}
		if b.Odometer != nil {
			bo = *b.Odometer
		}
		if ao != bo {
			return ao < bo
		}
		return a.ID < b.ID
	})
}

// checkOdometer runs the sanity checks for cand against the vehicle's other
// fill-ups (logs may include the record being edited; it is skipped).
func checkOdometer(veh store.Vehicle, logs []store.FuelLog, cand odoCandidate) []odoWarning {
	unit := veh.OdometerUnit
	others := make([]store.FuelLog, 0, len(logs))
	for _, l := range logs {
		if cand.ID == 0 || l.ID != cand.ID {
			others = append(others, l)
		}
	}
	sortLogs(others)

	// The vehicle's own history, without the candidate.
	var hist []float64
	for _, sg := range economy.Segments(fills(others)) {
		if e, ok := kmPerLiter(sg, unit); ok {
			hist = append(hist, e)
		}
	}
	maxLiters := units.MilliToLiters(cand.VolumeMilli, cand.VolumeUnit)
	for _, l := range others {
		maxLiters = math.Max(maxLiters, units.MilliToLiters(l.VolumeMilli, l.VolumeUnit))
	}
	// jumpLimit is the longest plausible distance between two fills, in vehicle units.
	jumpLimit := units.FromKm(flatJumpKm, unit)
	if len(hist) >= minSegmentsForStats {
		best := hist[0]
		for _, e := range hist {
			best = math.Max(best, e)
		}
		jumpLimit = units.FromKm(maxLiters*best*rangeMargin, unit)
	}

	// Neighbours by date: the nearest earlier and later fills, and the nearest
	// ones that carry an odometer reading.
	var prevAny, prevOdo, nextOdo *store.FuelLog
	for i := range others {
		l := &others[i]
		before := l.FilledAt < cand.FilledAt || (l.FilledAt == cand.FilledAt && cand.ID != 0 && l.ID < cand.ID) ||
			(l.FilledAt == cand.FilledAt && cand.ID == 0)
		if before {
			prevAny = l
			if l.Odometer != nil {
				prevOdo = l
			}
		} else if l.Odometer != nil && nextOdo == nil {
			nextOdo = l
		}
	}

	var out []odoWarning
	add := func(field, code, msg string) { out = append(out, odoWarning{field, code, msg}) }
	jumped := false

	if cand.Odometer != nil {
		odo := *cand.Odometer
		switch {
		case prevOdo != nil && odo < *prevOdo.Odometer:
			add("odometer", "odometer_lower",
				fmt.Sprintf("%s is lower than the previous fill-up's reading of %s. Typo, or was the odometer replaced or rolled over?",
					fmtDist(float64(odo), unit), fmtDist(float64(*prevOdo.Odometer), unit)))
		case nextOdo != nil && odo > *nextOdo.Odometer:
			add("odometer", "odometer_higher_than_later",
				fmt.Sprintf("%s is higher than a later fill-up's reading of %s. Check the reading or the date.",
					fmtDist(float64(odo), unit), fmtDist(float64(*nextOdo.Odometer), unit)))
		case prevOdo == nil && veh.PurchaseOdometer != nil && odo < *veh.PurchaseOdometer:
			add("odometer", "odometer_below_purchase",
				fmt.Sprintf("%s is lower than the odometer at purchase (%s).",
					fmtDist(float64(odo), unit), fmtDist(float64(*veh.PurchaseOdometer), unit)))
		}
		// Jump since the previous reading. Only meaningful when that reading
		// is on the immediately previous fill: a gap of unlogged trip-mode
		// fills in between would add up legitimately.
		if !cand.MissedPrevious && prevOdo != nil && prevOdo == prevAny && odo > *prevOdo.Odometer {
			d := float64(odo - *prevOdo.Odometer)
			if d > jumpLimit {
				jumped = true
				add("odometer", "odometer_jump",
					fmt.Sprintf("That's %s since the last fill-up, more than this vehicle usually covers on a tank (about %s). Check for a typo, or tick \"I missed logging the previous fill-up\".",
						fmtDist(d, unit), fmtDist(jumpLimit, unit)))
			}
		}
	}

	if cand.TripTenths != nil {
		trip := float64(*cand.TripTenths) / 10
		if !cand.MissedPrevious && trip > jumpLimit {
			jumped = true
			add("trip_distance", "trip_jump",
				fmt.Sprintf("A trip of %s is more than this vehicle usually covers on a tank (about %s). Check for a typo.",
					fmtDist(trip, unit), fmtDist(jumpLimit, unit)))
		}
		if cand.Odometer != nil && prevAny != nil && prevAny.Odometer != nil && *cand.Odometer > *prevAny.Odometer {
			gap := float64(*cand.Odometer - *prevAny.Odometer)
			if math.Abs(gap-trip) > math.Max(tripTolerance*trip, tripToleranceAbs) {
				add("trip_distance", "trip_mismatch",
					fmt.Sprintf("Trip distance %s doesn't match the odometer, which moved %s since the last fill-up.",
						fmtDist(trip, unit), fmtDist(gap, unit)))
			}
		}
	}

	// Economy of the segment this fill closes, against the vehicle's range.
	if len(hist) >= minSegmentsForStats && cand.IsFull && !cand.MissedPrevious && !jumped {
		withCand := append(append([]store.FuelLog(nil), others...), store.FuelLog{
			ID: -1, FilledAt: cand.FilledAt, Odometer: cand.Odometer, TripDistanceTenths: cand.TripTenths,
			VolumeMilli: cand.VolumeMilli, VolumeUnit: cand.VolumeUnit, IsFull: 1,
		})
		sortLogs(withCand)
		for _, sg := range economy.Segments(fills(withCand)) {
			if sg.EndFillID != -1 {
				continue
			}
			e, ok := kmPerLiter(sg, unit)
			if !ok {
				break
			}
			best, med := hist[0], median(hist)
			for _, h := range hist {
				best = math.Max(best, h)
			}
			field := "odometer"
			if cand.Odometer == nil {
				field = "trip_distance"
			}
			switch {
			case e > best*highEconomyFactor:
				add(field, "economy_high",
					fmt.Sprintf("This would be far better economy than this vehicle has ever recorded (%s over %s). Check the reading and the volume.",
						fmtDist(sg.Distance, unit), fmtVolume(sg.Liters, cand.VolumeUnit)))
			case e < med*lowEconomyFactor:
				add(field, "economy_low",
					fmt.Sprintf("This would be far worse economy than usual for this vehicle (%s over %s). Check the reading and the volume.",
						fmtDist(sg.Distance, unit), fmtVolume(sg.Liters, cand.VolumeUnit)))
			}
			break
		}
	}
	return out
}

func fmtVolume(liters float64, unit string) string {
	if unit == units.USGallons {
		return strconv.FormatFloat(liters/units.LitersPerUSGallon, 'f', 1, 64) + " gal"
	}
	return strconv.FormatFloat(liters, 'f', 1, 64) + " L"
}

// odoWarningFields folds warnings into the per-field map of a 422 response.
func odoWarningFields(ws []odoWarning) map[string]string {
	m := map[string]string{}
	for _, w := range ws {
		if cur, ok := m[w.Field]; ok {
			m[w.Field] = cur + " " + w.Message
		} else {
			m[w.Field] = w.Message
		}
	}
	return m
}
