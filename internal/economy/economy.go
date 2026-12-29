// Package economy computes fuel economy from fill-up records.
//
// Rules:
//   - Economy is reported only on a full fill that follows an earlier full fill
//     in the same unbroken chain (the "anchor").
//   - Fuel from partial fills between the anchor and the full fill counts
//     toward that segment.
//   - A fill flagged "missed previous" breaks the chain: fuel went in that was
//     never recorded, so no economy is reported across the gap. If the flagged
//     fill is full, it becomes the new anchor.
//   - Segment distance comes from odometer readings when the anchor and the
//     closing fill both have one; otherwise from the sum of trip-meter
//     distances of every fill in the segment, if all of them have one.
//     If neither is available the segment has no economy.
//
// Records are processed in the order given; callers sort by fill time.
package economy

import "github.com/Drivestead/drivestead/internal/units"

// Fill is one fill-up, already in the vehicle's odometer unit.
type Fill struct {
	ID             int64
	Odometer       *int64   // vehicle odometer unit
	TripDistance   *float64 // vehicle odometer unit
	Liters         float64
	IsFull         bool
	MissedPrevious bool
	CostCents      int64
	At             int64 // Unix seconds; used by the drop check
	Unusual        bool  // left out of the drop check only
}

// Segment is a measured stretch between two full fills.
type Segment struct {
	EndFillID int64
	Distance  float64 // vehicle odometer unit
	Liters    float64
	CostCents int64
	EndAt     int64
	Unusual   bool // any fill in the segment is marked unusual
}

// Segments returns one Segment per full fill that closes a valid segment.
func Segments(fills []Fill) []Segment {
	var out []Segment
	var (
		anchored  bool
		anchorOdo *int64
		liters    float64
		cost      int64
		trip      float64
		tripOK    bool
		unusual   bool
	)
	reset := func(f Fill) {
		anchored = f.IsFull
		anchorOdo = f.Odometer
		liters, cost, trip, tripOK, unusual = 0, 0, 0, true, false
	}
	for _, f := range fills {
		if f.MissedPrevious || !anchored {
			reset(f)
			continue
		}
		liters += f.Liters
		cost += f.CostCents
		unusual = unusual || f.Unusual
		if f.TripDistance != nil && *f.TripDistance > 0 {
			trip += *f.TripDistance
		} else {
			tripOK = false
		}
		if !f.IsFull {
			continue
		}
		var dist float64
		switch {
		case anchorOdo != nil && f.Odometer != nil:
			dist = float64(*f.Odometer - *anchorOdo)
		case tripOK:
			dist = trip
		}
		if dist > 0 && liters > 0 {
			out = append(out, Segment{EndFillID: f.ID, Distance: dist, Liters: liters, CostCents: cost,
				EndAt: f.At, Unusual: unusual})
		}
		reset(f)
	}
	return out
}

// Summary aggregates segments for display.
type Summary struct {
	Segments    int      `json:"segments"`
	Distance    float64  `json:"distance"` // vehicle odometer unit
	Liters      float64  `json:"liters"`
	Last        *float64 `json:"last"`    // economy of the most recent segment, in the requested unit
	Average     *float64 `json:"average"` // distance-weighted average, in the requested unit
	Best        *float64 `json:"best"`
	Worst       *float64 `json:"worst"`
	CostPerDist *float64 `json:"cost_per_distance"` // fuel cost (currency units) per vehicle odometer unit, over measured segments
}

// Summarize computes summary figures in the requested economy unit.
// odoUnit is the vehicle's odometer unit.
func Summarize(segs []Segment, odoUnit, economyUnit string) Summary {
	s := Summary{Segments: len(segs)}
	var cost int64
	for i, seg := range segs {
		s.Distance += seg.Distance
		s.Liters += seg.Liters
		cost += seg.CostCents
		if e, ok := units.Economy(units.ToKm(seg.Distance, odoUnit), seg.Liters, economyUnit); ok {
			if i == len(segs)-1 {
				s.Last = &e
			}
			if s.Best == nil || better(e, *s.Best, economyUnit) {
				s.Best = ptr(e)
			}
			if s.Worst == nil || better(*s.Worst, e, economyUnit) {
				s.Worst = ptr(e)
			}
		}
	}
	if e, ok := units.Economy(units.ToKm(s.Distance, odoUnit), s.Liters, economyUnit); ok {
		s.Average = &e
	}
	if s.Distance > 0 {
		v := float64(cost) / 100 / s.Distance
		s.CostPerDist = &v
	}
	return s
}

// better reports whether a is better economy than b in the given unit.
func better(a, b float64, unit string) bool {
	if unit == units.LPer100Km {
		return a < b
	}
	return a > b
}

func ptr(f float64) *float64 { return &f }
