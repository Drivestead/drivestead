package report

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestDriven(t *testing.T) {
	day := func(s string) time.Time { d, _ := time.Parse(time.DateOnly, s); return d }
	start := day("2026-01-01")
	in := func(d time.Time) bool { return d.Year() == 2026 }
	for _, tc := range []struct {
		name      string
		readings  []Reading
		want      float64
		estimated bool
	}{
		// 200 days between the readings, 50 of them before January.
		{"old earlier reading", []Reading{{day("2025-11-12"), 10_000}, {day("2026-05-31"), 14_000}}, 3000, true},
		// Only the gap is split; miles between readings in the year count whole.
		{"later readings count whole", []Reading{{day("2025-11-12"), 10_000}, {day("2026-05-31"), 14_000}, {day("2026-09-01"), 15_000}}, 4000, true},
		{"recent earlier reading", []Reading{{day("2025-12-20"), 10_000}, {day("2026-03-01"), 11_000}}, 1000, false},
		{"no earlier reading", []Reading{{day("2026-02-01"), 10_000}, {day("2026-03-01"), 10_400}}, 400, false},
		{"not moved", []Reading{{day("2025-03-01"), 10_000}, {day("2026-03-01"), 10_000}}, 0, false},
	} {
		got, estimated, ok := Driven(tc.readings, start, in)
		if !ok || math.Abs(got-tc.want) > 1e-9 || estimated != tc.estimated {
			t.Errorf("%s: got %v estimated=%v ok=%v, want %v %v", tc.name, got, estimated, ok, tc.want, tc.estimated)
		}
	}
}

func TestCostPerDistanceNeedsFuel(t *testing.T) {
	odo := func(v int64) *int64 { return &v }
	day := func(s string) time.Time { d, _ := time.Parse(time.DateOnly, s); return d }
	in := Input{
		Units:     Units{Distance: "mi", Volume: "gal_us", Economy: "mpg_us", Currency: "USD"},
		Vehicles:  []Vehicle{{ID: 1, Name: "Fuelled", OdometerUnit: "mi"}, {ID: 2, Name: "Parked", OdometerUnit: "mi"}},
		Catalogue: Catalogue(nil),
		Fills: []Fill{
			{ID: 1, VehicleID: 1, At: day("2026-11-05"), Odometer: odo(1000), Liters: 30, CostCents: 3000, IsFull: true},
			{ID: 2, VehicleID: 1, At: day("2026-11-25"), Odometer: odo(1600), Liters: 30, CostCents: 3000, IsFull: true},
		},
		Services: []Service{
			{VehicleID: 2, Date: "2026-10-30", Odometer: odo(5000)},
			{VehicleID: 2, Date: "2026-11-20", Odometer: odo(7000), CostCents: 4000},
		},
	}
	res, err := Compute(Definition{Name: "x", PeriodKind: PeriodPrevMonth, PerVehicle: true,
		Metrics: []string{MDistance, MCostPerDistance}}, in, day("2026-12-02"))
	if err != nil {
		t.Fatal(err)
	}
	// The second vehicle's miles and service cost stay out of the ratio.
	if v := res.Total.Values[MCostPerDistance]; v == nil || *v != 0.1 || res.Total.NoFuel {
		t.Errorf("total cost per distance = %v, want 0.1", v)
	}
	parked := res.Vehicles[1]
	if parked.Values[MCostPerDistance] != nil || !parked.NoFuel {
		t.Errorf("vehicle without fuel: %+v", parked)
	}
	if text := res.Text(""); !strings.Contains(text, "n/a (no fuel logged)") {
		t.Errorf("text lacks the reason:\n%s", text)
	}
}
