// Package tires works out what a tire has done and has left: distance, wear
// and which of the tires on a vehicle need attention first. It knows nothing
// about the database or the caller.
package tires

import (
	"math"
	"slices"
	"strconv"
	"time"
)

// Positions on a car, in the order they are listed.
const (
	FrontLeft  = "front_left"
	FrontRight = "front_right"
	RearLeft   = "rear_left"
	RearRight  = "rear_right"
	Spare      = "spare"
)

// Positions are the ones the app accepts.
var Positions = []string{FrontLeft, FrontRight, RearLeft, RearRight, Spare}

// Fit is one stay in a position.
type Fit struct {
	Position    string
	OnDate      string
	OnOdometer  int64
	OffOdometer *int64 // nil while it is on
}

// Reading is one tread measurement; Depth is the lowest across the tire.
type Reading struct {
	Date     string
	Odometer int64
	Depth    int64 // thousandths of a mm
}

// Tire is what the estimates need to know.
type Tire struct {
	ID        int64
	Brand     string
	Model     string
	Size      string
	DateCode  string
	New       int64 // 0 = unknown
	ReplaceAt int64
	CheckAt   int // years
	Fits      []Fit
	Readings  []Reading // oldest first
}

// Distance is how far the tire had rolled when the vehicle's odometer read
// odo. Time as the spare doesn't count.
func (t Tire) Distance(odo int64) int64 {
	var d int64
	for _, f := range t.Fits {
		end := odo
		if f.OffOdometer != nil {
			end = min(end, *f.OffOdometer)
		}
		if f.Position != Spare && end > f.OnOdometer {
			d += end - f.OnOdometer
		}
	}
	return d
}

// Position is where the tire is now, or "".
func (t Tire) Position() string {
	for _, f := range t.Fits {
		if f.OffOdometer == nil {
			return f.Position
		}
	}
	return ""
}

// FirstOn is the day the tire was first fitted, or "".
func (t Tire) FirstOn() string {
	first := ""
	for _, f := range t.Fits {
		if first == "" || f.OnDate < first {
			first = f.OnDate
		}
	}
	return first
}

// Point is the tread at a distance on the tire.
type Point struct {
	Distance int64 `json:"distance"`
	Depth    int64 `json:"depth_um"`
}

// minReadings is how many measurements a wear estimate needs.
const minReadings = 3

// Wear puts a straight line through the tire's readings. replaceAt is the
// distance on the tire at which it reaches its limit, nil without an
// estimate: fewer than three readings, or no wear between them.
func (t Tire) Wear() (points []Point, replaceAt *int64) {
	points = []Point{}
	if t.New > 0 {
		points = append(points, Point{0, t.New})
	}
	for _, r := range t.Readings {
		points = append(points, Point{t.Distance(r.Odometer), r.Depth})
	}
	if len(t.Readings) < minReadings {
		return points, nil
	}
	n := float64(len(points))
	var mx, my, sxy, sxx float64
	for _, p := range points {
		mx += float64(p.Distance) / n
		my += float64(p.Depth) / n
	}
	for _, p := range points {
		dx := float64(p.Distance) - mx
		sxy += dx * (float64(p.Depth) - my)
		sxx += dx * dx
	}
	if sxx == 0 || sxy >= 0 {
		return points, nil
	}
	last := points[len(points)-1]
	left := float64(last.Depth-t.ReplaceAt) / (-sxy / sxx)
	if math.Abs(left) > 1_000_000 {
		return points, nil // hardly any wear measured: no useful date
	}
	at := last.Distance + int64(math.Round(left))
	return points, &at
}

// Made is the first day of the week in a sidewall code such as 4826.
func Made(code string) (time.Time, bool) {
	if len(code) != 4 {
		return time.Time{}, false
	}
	week, err1 := strconv.Atoi(code[:2])
	year, err2 := strconv.Atoi(code[2:])
	if err1 != nil || err2 != nil || week < 1 || week > 53 {
		return time.Time{}, false
	}
	return time.Date(2000+year, 1, 1+(week-1)*7, 0, 0, 0, 0, time.UTC), true
}

// CheckOn is the day the tire is old enough to be looked at.
func (t Tire) CheckOn() (time.Time, bool) {
	made, ok := Made(t.DateCode)
	if !ok {
		return time.Time{}, false
	}
	return made.AddDate(t.CheckAt, 0, 0), true
}

// Group is one or more tires that wear, and get replaced, together: all four
// when they match, else a pair on one axle, else a tire on its own.
type Group struct {
	Key   string // all, front, rear, or a position
	Tires []Tire
}

type kind struct {
	brand, model, size, on string
	replaceAt              int64
	checkAt                int
}

func (t Tire) kind() kind {
	return kind{t.Brand, t.Model, t.Size, t.FirstOn(), t.ReplaceAt, t.CheckAt}
}

// Groups sorts the tires that are on the vehicle into groups, front first and
// the spare last.
func Groups(on []Tire) []Group {
	at := map[string]Tire{}
	for _, t := range on {
		if p := t.Position(); p != "" {
			at[p] = t
		}
	}
	var out []Group
	alike := func(ps ...string) bool {
		first, ok := at[ps[0]]
		return ok && !slices.ContainsFunc(ps[1:], func(p string) bool {
			t, ok := at[p]
			return !ok || t.kind() != first.kind()
		})
	}
	pick := func(key string, ps ...string) {
		g := Group{Key: key}
		for _, p := range ps {
			g.Tires = append(g.Tires, at[p])
		}
		out = append(out, g)
	}
	if alike(FrontLeft, FrontRight, RearLeft, RearRight) {
		pick("all", FrontLeft, FrontRight, RearLeft, RearRight)
	} else {
		for _, axle := range []struct{ key, l, r string }{{"front", FrontLeft, FrontRight}, {"rear", RearLeft, RearRight}} {
			if alike(axle.l, axle.r) {
				pick(axle.key, axle.l, axle.r)
				continue
			}
			for _, p := range []string{axle.l, axle.r} {
				if _, ok := at[p]; ok {
					pick(p, p)
				}
			}
		}
	}
	if _, ok := at[Spare]; ok {
		pick(Spare, Spare)
	}
	return out
}

// Outlook is when a group needs attention.
type Outlook struct {
	Lead       Tire // the tire that decides
	Points     []Point
	ReplaceAt  *int64     // distance on Lead at which it is worn
	DueOdo     *int64     // the same as an odometer reading, to the nearest 100
	CheckOn    *time.Time // the oldest tire's age check
	CheckFirst int64      // the tire that date belongs to
}

// Look works out a group at the vehicle's current odometer.
func (g Group) Look(odo int64) Outlook {
	var o Outlook
	lowest := int64(math.MaxInt64)
	for i, t := range g.Tires {
		if on, ok := t.CheckOn(); ok && (o.CheckOn == nil || on.Before(*o.CheckOn)) {
			o.CheckOn, o.CheckFirst = &on, t.ID
		}
		if g.Key == Spare {
			if i == 0 {
				o.Lead, o.Points = t, []Point{}
			}
			continue // a spare doesn't wear
		}
		points, at := t.Wear()
		var due *int64
		if at != nil {
			d := max(0, (odo+*at-t.Distance(odo)+50)/100*100)
			due = &d
		}
		last := int64(math.MaxInt64 - 1)
		if n := len(t.Readings); n > 0 {
			last = t.Readings[n-1].Depth
		}
		sooner := due != nil && (o.DueOdo == nil || *due < *o.DueOdo)
		if i == 0 || sooner || (due == nil && o.DueOdo == nil && last < lowest) {
			o.Lead, o.Points, o.ReplaceAt, o.DueOdo, lowest = t, points, at, due, last
		}
	}
	return o
}

// SplitCents shares a record's cost between the tires bought with it. A tire
// with its own price keeps it; the others share what is left evenly, and the
// odd cents go to the first ones, so that the parts add up to the record.
func SplitCents(total int64, prices []*int64) []int64 {
	out := make([]int64, len(prices))
	left, open := total, int64(0)
	for i, p := range prices {
		if p != nil {
			out[i], left = *p, left-*p
		} else {
			open++
		}
	}
	left = max(0, left)
	n := int64(0)
	for i, p := range prices {
		if p == nil {
			out[i] = left / open
			if n < left%open {
				out[i]++
			}
			n++
		}
	}
	return out
}
