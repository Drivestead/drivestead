package importer

import (
	"strings"
	"testing"
)

func TestFuellyServices(t *testing.T) {
	p, err := Parse(load(t, "fuelly_services.csv"), Options{Source: SourceAuto}, usDefaults)
	if err != nil {
		t.Fatal(err)
	}
	if p.Detected.Source != SourceFuelly || p.Files[0].Kind != KindService || len(p.Errors) != 0 || len(p.Fuel) != 0 {
		t.Fatalf("source %s, files %+v, errors %+v", p.Detected.Source, p.Files, p.Errors)
	}
	want := []string{
		"Oil & filter change", "Oil & filter change, Air filter, Cabin air filter", "Front Tires Replaced",
		"Water Pump, Belts", "Engine oil", "Spark plugs", "Inspection, Coolant flush",
	}
	if len(p.Records) != len(want) {
		t.Fatalf("%d records", len(p.Records))
	}
	for i, r := range p.Records {
		if r.Description != want[i] {
			t.Errorf("row %d: %q, want %q", i, r.Description, want[i])
		}
	}
	// The service date is used, never the date the row was typed in.
	if d := p.Records[4].Date.String(); d != "2022-01-15" {
		t.Errorf("date %s", d)
	}
	if len(p.Vehicles) != 1 || p.Vehicles[0] != "Daily Driver" || p.Records[3].Notes != "Example Garage" {
		t.Errorf("vehicles %v, notes %q", p.Vehicles, p.Records[3].Notes)
	}
	// Two readings on one day, and an older row above both of them.
	if len(p.Warnings) != 1 || !strings.HasPrefix(p.Warnings[0], "3 service rows") || !strings.Contains(p.Warnings[0], "2022-01-15") {
		t.Errorf("warnings %v", p.Warnings)
	}
}
