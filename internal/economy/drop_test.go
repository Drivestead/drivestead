package economy

import (
	"math"
	"testing"

	"github.com/Drivestead/drivestead/internal/units"
)

// tanks builds one 10-gallon segment per MPG figure, a week apart.
func tanks(mpg ...float64) []Segment {
	out := make([]Segment, len(mpg))
	for i, m := range mpg {
		out[i] = Segment{EndFillID: int64(i + 1), Distance: m * 10, Liters: 10 * 3.785411784, EndAt: int64(i+1) * 7 * 86400}
	}
	return out
}

func TestCheckDrop(t *testing.T) {
	d, ok := CheckDrop(tanks(28, 28, 28, 28, 28, 24, 23, 23.5), "mi", units.MPGUS)
	if !ok || math.Abs(d.Usual-28) > 1e-6 || math.Abs(d.Recent-23.5) > 1e-6 || math.Abs(d.Percent-16.07) > 0.01 {
		t.Fatalf("drop = %+v %v", d, ok)
	}
	if len(d.Tanks) != 3 || d.Tanks[0] != 6 || d.Tanks[2] != 8 {
		t.Fatalf("tanks = %v", d.Tanks)
	}
	// In L/100 km a drop in economy is a higher figure, and the percentage
	// is the rise of that figure.
	l, ok := CheckDrop(tanks(28, 28, 28, 28, 28, 23.5, 23.5, 23.5), "mi", units.LPer100Km)
	if !ok || l.Recent <= l.Usual || math.Abs(l.Percent-(28/23.5-1)*100) > 0.01 {
		t.Fatalf("l/100km = %+v %v", l, ok)
	}
	// Better than usual is not a drop.
	if d, _ := CheckDrop(tanks(20, 20, 20, 20, 20, 25, 25, 25), "mi", units.MPGUS); d.Percent >= 0 {
		t.Fatalf("improvement = %+v", d)
	}
	// Seven tanks are too few.
	if _, ok := CheckDrop(tanks(28, 28, 28, 28, 20, 20, 20), "mi", units.MPGUS); ok {
		t.Fatal("seven tanks judged")
	}
	// Only the ten before the recent ones make "usual", and one odd tank
	// doesn't move the median.
	d, _ = CheckDrop(tanks(50, 50, 50, 30, 30, 30, 30, 30, 9, 30, 30, 30, 30, 30, 30, 30), "mi", units.MPGUS)
	if math.Abs(d.Usual-30) > 1e-6 {
		t.Fatalf("usual = %v", d.Usual)
	}
	// Unusual tanks are left out.
	s := tanks(28, 28, 28, 28, 28, 28, 28, 28, 15)
	s[8].Unusual = true
	if d, ok := CheckDrop(s, "mi", units.MPGUS); !ok || math.Abs(d.Percent) > 1e-6 || d.Tanks[2] != 8 {
		t.Fatalf("unusual = %+v %v", d, ok)
	}
	// Recent tanks spread over more than half a year don't count.
	s = tanks(28, 28, 28, 28, 28, 20, 20, 20)
	s[7].EndAt = s[5].EndAt + 181*86400
	if _, ok := CheckDrop(s, "mi", units.MPGUS); ok {
		t.Fatal("stale recent tanks judged")
	}
}

func TestUnusualCoversWholeSegment(t *testing.T) {
	odo := func(n int64) *int64 { return &n }
	segs := Segments([]Fill{
		{ID: 1, Odometer: odo(0), Liters: 40, IsFull: true},
		{ID: 2, Odometer: odo(100), Liters: 10, Unusual: true}, // partial
		{ID: 3, Odometer: odo(400), Liters: 30, IsFull: true, At: 5},
		{ID: 4, Odometer: odo(800), Liters: 40, IsFull: true},
	})
	if len(segs) != 2 || !segs[0].Unusual || segs[0].EndAt != 5 || segs[1].Unusual {
		t.Fatalf("segments = %+v", segs)
	}
}
