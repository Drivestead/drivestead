package app

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// Early in a year, Home counts the last twelve months and the year in review
// says which year has something to show. ytd keeps meaning the calendar year.
func TestNewYearFigures(t *testing.T) {
	h := newHarness(t)
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	h.srv.now = func() time.Time { return now }
	c := h.user("alice", RoleUser)
	veh := c.mustID("POST", "/api/vehicles", map[string]any{"make": "Testmake", "model": "Alpha", "odometer_unit": "mi"})
	typ := c.mustID("POST", "/api/service-types", map[string]any{"name": "Test oil"})
	for date, cents := range map[string]int{"2026-01-31": 100, "2026-02-01": 200, "2026-12-31": 400} {
		mustNested(t, c, "POST", fmt.Sprintf("/api/vehicles/%d/service", veh),
			map[string]any{"service_type_id": typ, "service_date": date, "performed_by": "diy", "cost_cents": cents}, "record")
	}

	var d struct {
		YTD struct {
			Total int64 `json:"total_cents"`
		} `json:"ytd"`
		Last struct {
			Total int64  `json:"total_cents"`
			From  string `json:"from"`
		} `json:"last_12_months"`
	}
	st, b := c.do("GET", "/api/dashboard", nil)
	if st != 200 || json.Unmarshal(b, &d) != nil {
		t.Fatalf("dashboard: %d %s", st, b)
	}
	if d.YTD.Total != 0 || d.Last.Total != 600 || d.Last.From != "2026-02-01" {
		t.Fatalf("ytd %d, last 12 months %d from %s", d.YTD.Total, d.Last.Total, d.Last.From)
	}

	var y struct {
		Year    int   `json:"year"`
		Default int   `json:"default_year"`
		Years   []int `json:"years"`
	}
	st, b = c.do("GET", "/api/insights/year", nil)
	if st != 200 || json.Unmarshal(b, &y) != nil {
		t.Fatalf("year: %d %s", st, b)
	}
	if y.Year != 2027 || y.Default != 2026 || len(y.Years) != 2 {
		t.Fatalf("year %d, opens on %d, years %v", y.Year, y.Default, y.Years)
	}
}
