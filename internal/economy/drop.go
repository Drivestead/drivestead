package economy

import (
	"slices"

	"github.com/Drivestead/drivestead/internal/units"
)

// The drop check compares a vehicle's last few tanks with what is usual for it.
const (
	recentTanks = 3  // tanks averaged as "recent"
	usualTanks  = 10 // at most this many tanks before them make "usual"
	minUsual    = 5  // fewer than this and there is no usual to speak of
	// recentSpan is the longest stretch the recent tanks may cover. Tanks
	// further apart than this don't describe how the vehicle runs now.
	recentSpan = 180 * 24 * 60 * 60
)

// Drop compares recent economy with the usual for one vehicle.
type Drop struct {
	Usual  float64 // median of the tanks before the recent ones
	Recent float64 // the recent tanks taken together
	// Percent is how much worse Recent is than Usual, as the figures read in
	// the chosen unit: lower for distance per volume, higher for L/100 km.
	// Zero or negative means no worse.
	Percent float64
	Tanks   []int64 // fill IDs that close the recent tanks, oldest first
	LastAt  int64   // when the newest of them was filled
}

// CheckDrop reports how the newest tanks compare with earlier ones. Segments
// marked unusual are left out. ok is false when there isn't enough history.
func CheckDrop(segs []Segment, odoUnit, economyUnit string) (Drop, bool) {
	var use []Segment
	var values []float64
	for _, s := range segs {
		if s.Unusual {
			continue
		}
		if e, ok := units.Economy(units.ToKm(s.Distance, odoUnit), s.Liters, economyUnit); ok {
			use, values = append(use, s), append(values, e)
		}
	}
	first := len(use) - recentTanks // index of the oldest recent tank
	if first < minUsual {
		return Drop{}, false
	}
	recent := use[first:]
	if recent[len(recent)-1].EndAt-recent[0].EndAt > recentSpan {
		return Drop{}, false
	}
	d := Drop{LastAt: recent[len(recent)-1].EndAt}
	var dist, liters float64
	for _, s := range recent {
		dist += s.Distance
		liters += s.Liters
		d.Tanks = append(d.Tanks, s.EndFillID)
	}
	var ok bool
	if d.Recent, ok = units.Economy(units.ToKm(dist, odoUnit), liters, economyUnit); !ok {
		return Drop{}, false
	}
	d.Usual = median(values[max(0, first-usualTanks):first])
	if d.Usual <= 0 {
		return Drop{}, false
	}
	d.Percent = (d.Usual - d.Recent) / d.Usual * 100
	if economyUnit == units.LPer100Km {
		d.Percent = -d.Percent
	}
	return d, true
}

func median(v []float64) float64 {
	s := slices.Sorted(slices.Values(v))
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}
