package tires

import (
	"slices"
	"testing"
)

func p(n int64) *int64 { return &n }

func TestDistanceLeavesOutTheSpareAndTimeOff(t *testing.T) {
	x := Tire{Fits: []Fit{
		{Position: FrontLeft, OnOdometer: 1000, OffOdometer: p(3000)},
		{Position: Spare, OnOdometer: 3000, OffOdometer: p(9000)},
		{Position: RearLeft, OnOdometer: 10_000},
	}}
	for odo, want := range map[int64]int64{500: 0, 2000: 1000, 5000: 2000, 9500: 2000, 12_000: 4000} {
		if got := x.Distance(odo); got != want {
			t.Errorf("at %d: %d, want %d", odo, got, want)
		}
	}
	if x.Position() != RearLeft {
		t.Error("position", x.Position())
	}
}

func TestWear(t *testing.T) {
	x := Tire{New: 8000, ReplaceAt: 3000, Fits: []Fit{{Position: FrontLeft, OnOdometer: 0}},
		Readings: []Reading{{Odometer: 10_000, Depth: 7000}, {Odometer: 20_000, Depth: 6000}}}
	if _, at := x.Wear(); at != nil {
		t.Error("estimate from two readings")
	}
	x.Readings = append(x.Readings, Reading{Odometer: 30_000, Depth: 5000})
	if _, at := x.Wear(); at == nil || *at != 50_000 {
		t.Errorf("replace at %v, want 50000", at)
	}
	// No wear, and three readings at one distance, give nothing to go on.
	flat := x
	flat.New = 0
	flat.Readings = []Reading{{Odometer: 1, Depth: 5000}, {Odometer: 2, Depth: 5000}, {Odometer: 3, Depth: 5000}}
	if _, at := flat.Wear(); at != nil {
		t.Error("estimate without wear")
	}
	flat.Readings = []Reading{{Odometer: 5, Depth: 5000}, {Odometer: 5, Depth: 4000}, {Odometer: 5, Depth: 3000}}
	if _, at := flat.Wear(); at != nil {
		t.Error("estimate at one distance")
	}
}

func on(id int64, pos, size, since string) Tire {
	return Tire{ID: id, Brand: "B", Size: size, ReplaceAt: 3000, CheckAt: 6, Fits: []Fit{{Position: pos, OnDate: since}}}
}

func TestGroups(t *testing.T) {
	keys := func(ts ...Tire) []string {
		var out []string
		for _, g := range Groups(ts) {
			out = append(out, g.Key)
		}
		return out
	}
	four := []Tire{on(1, FrontLeft, "a", "2025-01-01"), on(2, FrontRight, "a", "2025-01-01"), on(3, RearLeft, "a", "2025-01-01"), on(4, RearRight, "a", "2025-01-01")}
	if got := keys(four...); !slices.Equal(got, []string{"all"}) {
		t.Error(got)
	}
	staggered := slices.Clone(four)
	staggered[2].Size, staggered[3].Size = "b", "b"
	if got := keys(append(staggered, on(5, Spare, "s", "2025-01-01"))...); !slices.Equal(got, []string{"front", "rear", "spare"}) {
		t.Error(got)
	}
	one := slices.Clone(four)
	one[1].Fits = []Fit{{Position: FrontRight, OnDate: "2026-01-01"}} // the same tire, bought later
	if got := keys(one...); !slices.Equal(got, []string{"front_left", "front_right", "rear"}) {
		t.Error(got)
	}
	if got := keys(four[0]); !slices.Equal(got, []string{"front_left"}) {
		t.Error(got)
	}
}

func TestLookFollowsTheTireThatWearsOutFirst(t *testing.T) {
	a, b := on(1, FrontLeft, "a", "x"), on(2, FrontRight, "a", "x")
	a.Readings = []Reading{{Odometer: 1000, Depth: 8000}, {Odometer: 2000, Depth: 7500}, {Odometer: 3000, Depth: 7000}}
	b.Readings = []Reading{{Odometer: 1000, Depth: 8000}, {Odometer: 2000, Depth: 7000}, {Odometer: 3000, Depth: 6000}}
	a.DateCode, b.DateCode = "0120", "0126"
	o := Group{Key: "front", Tires: []Tire{a, b}}.Look(4000)
	if o.Lead.ID != 2 || o.DueOdo == nil || *o.DueOdo != 6000 {
		t.Errorf("lead %d due %v", o.Lead.ID, o.DueOdo)
	}
	if o.CheckOn == nil || o.CheckOn.Format("2006-01-02") != "2026-01-01" || o.CheckFirst != 1 {
		t.Errorf("check %v %d", o.CheckOn, o.CheckFirst)
	}
}

func TestMade(t *testing.T) {
	if d, ok := Made("4826"); !ok || d.Format("2006-01-02") != "2026-11-26" {
		t.Error(d, ok)
	}
	for _, bad := range []string{"", "0026", "5426", "48", "ab26"} {
		if _, ok := Made(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestSplitCentsAddsUp(t *testing.T) {
	for _, c := range []struct {
		total  int64
		prices []*int64
		want   []int64
	}{
		{100_001, []*int64{nil, nil, nil, nil}, []int64{25_001, 25_000, 25_000, 25_000}},
		{1000, []*int64{p(300), nil, nil}, []int64{300, 350, 350}},
		{100, []*int64{p(300), nil}, []int64{300, 0}},
		{0, []*int64{nil}, []int64{0}},
	} {
		if got := SplitCents(c.total, c.prices); !slices.Equal(got, c.want) {
			t.Errorf("%d: %v, want %v", c.total, got, c.want)
		}
	}
}
