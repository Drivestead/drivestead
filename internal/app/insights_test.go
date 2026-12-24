package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestStationStats(t *testing.T) {
	day := func(n int) time.Time { return time.Date(2026, 1, n, 12, 0, 0, 0, time.UTC) }
	f := func(n int, station string, price float64) priced {
		return priced{at: day(n), station: strings.ToLower(station), name: station, price: price}
	}
	st := stationStats([]priced{f(1, "Cheap", 3.00), f(2, "Dear", 3.40), f(3, "cheap", 3.10), f(4, "Dear", 3.50), f(5, "", 3.30)})
	if len(st) != 2 || cheapestStation(st) != "cheap" {
		t.Fatalf("got %+v cheapest %q", st, cheapestStation(st))
	}
	for _, s := range st {
		if s.VsUsual == nil || (strings.EqualFold(s.Name, "cheap")) != (*s.VsUsual < 0) {
			t.Errorf("%s: vs usual %v", s.Name, s.VsUsual)
		}
	}
	// One station alone can't be "the cheapest".
	if got := cheapestStation(stationStats([]priced{f(1, "Only", 3), f(2, "Only", 3)})); got != "" {
		t.Errorf("cheapest = %q", got)
	}
}

func TestInsightsSharing(t *testing.T) {
	fx := newShareFixture(t)
	year := time.Now().Year()
	for _, try := range []struct {
		who     string
		private bool
	}{{"owner", true}, {"viewer", false}, {"stranger", false}, {"revoked", false}} {
		for _, path := range []string{
			"/api/insights/year", fmt.Sprintf("/api/insights/year?year=%d", year-1), "/api/insights/fuel-prices",
		} {
			st, b := fx.c[try.who].do("GET", path, nil)
			if st != 200 {
				t.Fatalf("%s %s: %d %s", try.who, path, st, b)
			}
			if !try.private && strings.Contains(string(b), "PrivateCar") {
				t.Errorf("%s sees the private car in %s: %s", try.who, path, b)
			}
		}
	}
	_, b := fx.c["stranger"].do("GET", "/api/insights/year", nil)
	if strings.Contains(string(b), "SharedCivic") {
		t.Errorf("stranger sees the shared car: %s", b)
	}
	var out struct {
		Report struct {
			VehicleCount int `json:"vehicle_count"`
		} `json:"report"`
		Years []int `json:"years"`
	}
	_, b = fx.c["viewer"].do("GET", "/api/insights/year", nil)
	if err := json.Unmarshal(b, &out); err != nil || out.Report.VehicleCount != 1 {
		t.Errorf("viewer: %s", b)
	}
	if st, _ := fx.c["owner"].do("GET", "/api/insights/year?year=3000", nil); st != 400 {
		t.Error("future year accepted")
	}
}

func TestHistoryPDFLeavesPeopleOut(t *testing.T) {
	h := newHarness(t)
	amy := h.user("amy-owner", RoleUser)
	car := amy.mustID("POST", "/api/vehicles", map[string]any{"make": "Honda", "model": "Civic", "year": 2019, "odometer_unit": "mi",
		"vin": "VINSECRET123", "plate": "PLATE99", "purchase_price_cents": 2345678, "notes": "vehicle private note"})
	var types []struct {
		ID int64 `json:"id"`
	}
	_, b := amy.do("GET", "/api/service-types", nil)
	if err := json.Unmarshal(b, &types); err != nil {
		t.Fatal(err)
	}
	amy.mustID("POST", fmt.Sprintf("/api/vehicles/%d/service", car), map[string]any{
		"service_type_id": types[0].ID, "service_date": "2026-03-04", "performed_by": "shop", "shop_name": "Corner Garage",
		"cost_cents": 12345, "odometer": 41000, "notes": "call Sam on 555-0100"})
	get := func(query string) string {
		st, b := amy.do("GET", fmt.Sprintf("/api/vehicles/%d/history.pdf%s", car, query), nil)
		if st != 200 || !strings.HasPrefix(string(b), "%PDF-1.4") || !strings.HasSuffix(string(b), "%%EOF\n") {
			t.Fatalf("%s: %d %.80s", query, st, b)
		}
		return string(b)
	}
	plain := get("")
	for _, want := range []string{"2019 Honda Civic", "Corner Garage", "41,000 mi", "Mar 4, 2026"} {
		if !strings.Contains(plain, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, bad := range []string{"123.45", "VINSECRET", "PLATE99", "23456", "private note", "555-0100", "amy-owner"} {
		if strings.Contains(plain, bad) {
			t.Errorf("default PDF contains %q", bad)
		}
	}
	full := get("?costs=1&vin=1&notes=1")
	for _, want := range []string{"123.45", "VINSECRET123", "555-0100", "Total"} {
		if !strings.Contains(full, want) {
			t.Errorf("full PDF missing %q", want)
		}
	}
	for _, bad := range []string{"PLATE99", "23456", "private note", "amy-owner"} {
		if strings.Contains(full, bad) {
			t.Errorf("full PDF contains %q", bad)
		}
	}
}

func TestMonthlyPrices(t *testing.T) {
	at := func(m time.Month, y int) time.Time { return time.Date(y, m, 15, 12, 0, 0, 0, time.UTC) }
	got := monthlyPrices([]priced{{at: at(1, 2025), price: 9}, {at: at(12, 2026), price: 3}, {at: at(12, 2026), price: 4}}, at(12, 2026))
	if len(got) != 12 || got[0].Month != "2026-01" || got[0].Price != nil || got[11].Month != "2026-12" || *got[11].Price != 3.5 {
		t.Errorf("monthly = %+v", got)
	}
}
