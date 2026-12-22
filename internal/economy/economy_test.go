package economy

import (
	"math"
	"testing"

	"github.com/Drivestead/drivestead/internal/units"
)

func odo(v int64) *int64      { return &v }
func trip(v float64) *float64 { return &v }

const gal = units.LitersPerUSGallon

func near(t *testing.T, got, want float64, msg string) {
	t.Helper()
	if math.Abs(got-want) > 0.01 {
		t.Fatalf("%s: got %.4f, want %.4f", msg, got, want)
	}
}

func TestSegments(t *testing.T) {
	tests := []struct {
		name  string
		fills []Fill
		want  []Segment // only EndFillID, Distance, Liters are compared
	}{
		{"empty", nil, nil},
		{"single full fill has no economy", []Fill{{ID: 1, Odometer: odo(1000), Liters: 40, IsFull: true}}, nil},
		{
			"two full fills",
			[]Fill{{ID: 1, Odometer: odo(1000), Liters: 40, IsFull: true}, {ID: 2, Odometer: odo(1300), Liters: 10 * gal, IsFull: true}},
			[]Segment{{EndFillID: 2, Distance: 300, Liters: 10 * gal}},
		},
		{
			"first fill partial is not an anchor",
			[]Fill{{ID: 1, Odometer: odo(1000), Liters: 20}, {ID: 2, Odometer: odo(1300), Liters: 40, IsFull: true}},
			nil,
		},
		{
			"partial fills roll into the next full fill",
			[]Fill{
				{ID: 1, Odometer: odo(1000), Liters: 40, IsFull: true},
				{ID: 2, Odometer: odo(1200), Liters: 5},
				{ID: 3, Odometer: odo(1400), Liters: 6},
				{ID: 4, Odometer: odo(1600), Liters: 9, IsFull: true},
			},
			[]Segment{{EndFillID: 4, Distance: 600, Liters: 20}},
		},
		{
			"missed fill breaks the chain; flagged full fill becomes the anchor",
			[]Fill{
				{ID: 1, Odometer: odo(1000), Liters: 40, IsFull: true},
				{ID: 2, Odometer: odo(1500), Liters: 30, IsFull: true, MissedPrevious: true},
				{ID: 3, Odometer: odo(1800), Liters: 10, IsFull: true},
			},
			[]Segment{{EndFillID: 3, Distance: 300, Liters: 10}},
		},
		{
			"missed fill on a partial leaves no anchor until the next full fill",
			[]Fill{
				{ID: 1, Odometer: odo(1000), Liters: 40, IsFull: true},
				{ID: 2, Odometer: odo(1500), Liters: 10, MissedPrevious: true},
				{ID: 3, Odometer: odo(1800), Liters: 10, IsFull: true},
				{ID: 4, Odometer: odo(2000), Liters: 8, IsFull: true},
			},
			[]Segment{{EndFillID: 4, Distance: 200, Liters: 8}},
		},
		{
			"trip mode sums trip distances",
			[]Fill{
				{ID: 1, TripDistance: trip(250), Liters: 30, IsFull: true},
				{ID: 2, TripDistance: trip(100), Liters: 5},
				{ID: 3, TripDistance: trip(220.5), Liters: 20, IsFull: true},
			},
			[]Segment{{EndFillID: 3, Distance: 320.5, Liters: 25}},
		},
		{
			"trip mode with a missing trip distance gives no economy",
			[]Fill{
				{ID: 1, TripDistance: trip(250), Liters: 30, IsFull: true},
				{ID: 2, Liters: 5},
				{ID: 3, TripDistance: trip(220), Liters: 20, IsFull: true},
			},
			nil,
		},
		{
			"odometer preferred over trip when both present",
			[]Fill{
				{ID: 1, Odometer: odo(1000), TripDistance: trip(999), Liters: 30, IsFull: true},
				{ID: 2, Odometer: odo(1310), TripDistance: trip(300), Liters: 20, IsFull: true},
			},
			[]Segment{{EndFillID: 2, Distance: 310, Liters: 20}},
		},
		{
			"mixed: anchor has no odometer, closing fill has trip",
			[]Fill{
				{ID: 1, TripDistance: trip(100), Liters: 30, IsFull: true},
				{ID: 2, Odometer: odo(5000), TripDistance: trip(280), Liters: 20, IsFull: true},
			},
			[]Segment{{EndFillID: 2, Distance: 280, Liters: 20}},
		},
		{
			"odometer going backwards gives no segment",
			[]Fill{{ID: 1, Odometer: odo(2000), Liters: 30, IsFull: true}, {ID: 2, Odometer: odo(1900), Liters: 20, IsFull: true}},
			nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Segments(tc.fills)
			if len(got) != len(tc.want) {
				t.Fatalf("got %d segments %+v, want %d", len(got), got, len(tc.want))
			}
			for i := range got {
				if got[i].EndFillID != tc.want[i].EndFillID {
					t.Errorf("segment %d end = %d, want %d", i, got[i].EndFillID, tc.want[i].EndFillID)
				}
				near(t, got[i].Distance, tc.want[i].Distance, "distance")
				near(t, got[i].Liters, tc.want[i].Liters, "liters")
			}
		})
	}
}

func TestSegmentCostIncludesPartials(t *testing.T) {
	segs := Segments([]Fill{
		{ID: 1, Odometer: odo(0), Liters: 40, IsFull: true, CostCents: 5000},
		{ID: 2, Odometer: odo(100), Liters: 5, CostCents: 700},
		{ID: 3, Odometer: odo(300), Liters: 10, IsFull: true, CostCents: 1400},
	})
	if len(segs) != 1 || segs[0].CostCents != 2100 {
		t.Fatalf("cost = %+v, want 2100 (anchor fill excluded)", segs)
	}
}

func TestSummarize(t *testing.T) {
	segs := []Segment{
		{EndFillID: 2, Distance: 300, Liters: 10 * gal, CostCents: 3500}, // 30 mpg
		{EndFillID: 3, Distance: 200, Liters: 10 * gal, CostCents: 3500}, // 20 mpg
	}
	s := Summarize(segs, units.Miles, units.MPGUS)
	near(t, *s.Last, 20, "last")
	near(t, *s.Best, 30, "best")
	near(t, *s.Worst, 20, "worst")
	near(t, *s.Average, 25, "distance-weighted average") // 500 mi / 20 gal
	near(t, *s.CostPerDist, 0.14, "cost per mile")

	l := Summarize(segs, units.Miles, units.LPer100Km)
	if !(*l.Best < *l.Worst) {
		t.Fatalf("L/100km: best %.2f should be lower than worst %.2f", *l.Best, *l.Worst)
	}
	near(t, *l.Best, 235.214583/30, "best L/100km")

	empty := Summarize(nil, units.Miles, units.MPGUS)
	if empty.Average != nil || empty.Last != nil || empty.CostPerDist != nil {
		t.Fatalf("empty summary should have nil figures: %+v", empty)
	}
}

func TestSummarizeKmOdometer(t *testing.T) {
	// 500 km on 40 L = 12.5 km/L = 8 L/100km
	s := Summarize([]Segment{{Distance: 500, Liters: 40}}, units.Kilometers, units.LPer100Km)
	near(t, *s.Average, 8, "L/100km")
	k := Summarize([]Segment{{Distance: 500, Liters: 40}}, units.Kilometers, units.KmPerL)
	near(t, *k.Average, 12.5, "km/L")
}
