package importer

import (
	"strings"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/units"
)

func parseFuelly(t *testing.T, csv string, opt Options) *Parsed {
	t.Helper()
	opt.Source = SourceFuelly
	p, err := Parse([]File{{Name: "fuelly.csv", Data: []byte(csv)}}, opt, usDefaults)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Fuelly "tripometer" trackers export distance per fill-up and no odometer.
func TestFuellyTripOnly(t *testing.T) {
	csv := "car_name,model,mpg,odometer,miles,gallons,price,city_percentage,fuelup_date,date_added,tags,notes,missed_fuelup,partial_fuelup,latitude,longitude,brand\n" +
		"Bike,CB500,0,0,120.5,2.1,3.899,50,2024-04-01,,,,0,0,,,\n" +
		"Bike,CB500,57.4,,130.2,2.25,3.899,50,2024-04-08,,,,0,0,,,\n"
	p := parseFuelly(t, csv, Options{})
	plan, errs := PlanFuel(p.Fuel, target(units.Miles))
	if len(errs) != 0 || len(p.Errors) != 0 {
		t.Fatal(errs, p.Errors)
	}
	if plan[0].Odometer != nil || *plan[0].TripTenths != 1205 || *plan[1].TripTenths != 1302 {
		t.Fatalf("%+v", plan)
	}
	// Distinct dedupe keys even with no odometer.
	if plan[0].Key() == plan[1].Key() {
		t.Fatal("trip-only rows share a key")
	}
}

func TestFuellyTripKmIntoKmVehicle(t *testing.T) {
	csv := "fuelup_date,km,litres,price\n2024-04-01,512.3,40.5,1.799\n"
	p := parseFuelly(t, csv, Options{})
	plan, _ := PlanFuel(p.Fuel, target(units.Kilometers))
	if p.Detected.DistanceUnit != DistKm || *plan[0].TripTenths != 5123 || plan[0].VolumeUnit != units.Liters {
		t.Fatalf("%+v %+v", p.Detected, plan[0])
	}
}

func TestFuellySeveralVehicles(t *testing.T) {
	csv := "car_name,odometer,gallons,price,fuelup_date\n" +
		"Truck,1000,10,3,2024-01-01\nBuggy,500,8,3.5,2024-01-02\nTruck,1300,11,3,2024-01-08\n"
	p := parseFuelly(t, csv, Options{})
	if strings.Join(p.Vehicles, ",") != "Buggy,Truck" {
		t.Fatal(p.Vehicles)
	}
	n := map[string]int{}
	for _, f := range p.Fuel {
		n[f.Vehicle]++
	}
	if n["Truck"] != 2 || n["Buggy"] != 1 {
		t.Fatal(n)
	}
}

// Notes with commas, quotes and line breaks, Windows line endings, and
// trailing empty columns.
func TestFuellyQuotingAndCRLF(t *testing.T) {
	csv := "fuelup_date,odometer,gallons,price,notes,brand,,\r\n" +
		"2024-02-01,2000,10,3,\"Road trip, day 1 \"\"fast\"\"\r\nsecond line\",Shell,,\r\n" +
		"2024-02-05,2300,10,3,,,,\r\n"
	p := parseFuelly(t, csv, Options{})
	if len(p.Errors) != 0 || len(p.Fuel) != 2 {
		t.Fatal(p.Errors, len(p.Fuel))
	}
	plan, _ := PlanFuel(p.Fuel, target(units.Miles))
	if plan[0].Notes == nil || *plan[0].Notes != "Road trip, day 1 \"fast\"\nsecond line" {
		t.Fatalf("%q", *plan[0].Notes)
	}
	if plan[1].Line != 4 {
		t.Fatalf("line numbers off after a multi-line field: %d", plan[1].Line)
	}
}

// A Fuelly CSV opened and re-saved in European Excel: semicolons, decimal
// commas, day/month dates and Windows-1252 text.
func TestFuellyExcelEuropeanResave(t *testing.T) {
	csv := "car_name;odometer;litres;price;fuelup_date;notes;brand\n" +
		"Golf;45.012,0;41,23;1,799;03.01.2024;Caf\xe9 stop;Aral\n" +
		"Golf;45.640,0;38,90;1,759;18.01.2024;;Aral\n"
	p := parseFuelly(t, csv, Options{})
	if p.Detected.Decimal != DecimalComma || p.Detected.DateOrder != OrderDMY || len(p.Errors) != 0 {
		t.Fatalf("%+v %v", p.Detected, p.Errors)
	}
	plan, _ := PlanFuel(p.Fuel, target(units.Kilometers))
	if *plan[0].Odometer != 45012 || plan[0].VolumeMilli != 41230 || plan[0].PriceMills != 1799 || plan[0].Day != "2024-01-03" {
		t.Fatalf("%+v", plan[0])
	}
	if *plan[0].Notes != "Café stop" {
		t.Fatalf("%q", *plan[0].Notes)
	}
}

func TestFuellyNumberFormats(t *testing.T) {
	csv := "fuelup_date,odometer,gallons,price\n" +
		"1/5/24 6:30 PM,\"45,012.0\",15.201,$3.459\n" +
		"1/19/24,45330.4,14.862,3.399\n"
	p := parseFuelly(t, csv, Options{})
	plan, errs := PlanFuel(p.Fuel, target(units.Miles))
	if len(errs) != 0 || len(p.Errors) != 0 {
		t.Fatal(errs, p.Errors)
	}
	if *plan[0].Odometer != 45012 || plan[0].PriceMills != 3459 || *plan[1].Odometer != 45330 {
		t.Fatalf("%+v %+v", plan[0], plan[1])
	}
	if p.Fuel[0].Date.Hour != 18 || p.Fuel[0].Date.Min != 30 {
		t.Fatalf("%+v", p.Fuel[0].Date)
	}
}

// The minimal file Fuelly's own import page describes: only required columns.
func TestFuellyMinimalColumns(t *testing.T) {
	p := parseFuelly(t, "fuelup_date,odometer,gallons,price\n2024-05-01,9000,12,3.2\n", Options{})
	plan, _ := PlanFuel(p.Fuel, target(units.Miles))
	if len(plan) != 1 || !plan[0].IsFull || plan[0].Missed || plan[0].Station != nil {
		t.Fatalf("%+v", plan)
	}
}

// Fuelly allows price to be left out; such rows can't be costed and are
// reported, not imported with a made-up price.
func TestFuellyMissingPriceReported(t *testing.T) {
	p := parseFuelly(t, "fuelup_date,odometer,gallons,price\n2024-05-01,9000,12,\n2024-05-09,9300,12,3.1\n", Options{})
	if len(p.Errors) != 1 || p.Errors[0].Line != 2 || !strings.Contains(p.Errors[0].Msg, "price") || len(p.Fuel) != 1 {
		t.Fatalf("%+v", p.Errors)
	}
}

// Header-only export (a vehicle with no fill-ups yet).
func TestFuellyHeaderOnly(t *testing.T) {
	p := parseFuelly(t, "car_name,model,mpg,odometer,miles,gallons,price,fuelup_date\n", Options{})
	if len(p.Fuel) != 0 || len(p.Warnings) == 0 {
		t.Fatalf("%+v", p)
	}
}

// Columns in a different order and with different capitalisation.
func TestFuellyReorderedHeaders(t *testing.T) {
	p := parseFuelly(t, "Price,Fuelup Date,Gallons,Odometer,Partial_Fuelup\n3.5,2024-06-01,9.5,12000,1\n", Options{})
	if len(p.Fuel) != 1 || !p.Fuel[0].Partial || *p.Fuel[0].Odometer != 12000 {
		t.Fatalf("%+v %v", p.Fuel, p.Errors)
	}
}

// Auto-detect picks Fuelly from its headers when the source is left on auto.
func TestFuellyAutoDetect(t *testing.T) {
	p, err := Parse(load(t, "fuelly_metric.csv"), Options{Source: SourceAuto}, usDefaults)
	if err != nil || p.Detected.Source != SourceFuelly {
		t.Fatal(err, p.Detected)
	}
}

// Leading-zero and impossible values.
func TestFuellyBadValues(t *testing.T) {
	csv := "fuelup_date,odometer,gallons,price\n" +
		"2024-01-01,-5,10,3\n" + // negative odometer
		"2024-01-02,100,3000,3\n" + // 3000 gallons
		"2024-01-03,200,10,250\n" + // $250 a gallon
		"2024-01-04,99999999,10,3\n" // odometer past 10 million
	p := parseFuelly(t, csv, Options{})
	plan, errs := PlanFuel(p.Fuel, target(units.Miles))
	if len(plan) != 0 || len(p.Errors)+len(errs) != 4 {
		t.Fatalf("plan %d, parse errs %v, plan errs %v", len(plan), p.Errors, errs)
	}
}

// When the file doesn't state its distance unit, odometer readings are taken
// as the vehicle's own unit, whatever the user's display preference.
func TestUnknownDistanceUnitUsesVehicleUnit(t *testing.T) {
	p, err := Parse(load(t, "LubeLogger_GasRecords.csv"), Options{}, usDefaults)
	if err != nil {
		t.Fatal(err)
	}
	if p.Detected.DistanceUnit != "" {
		t.Fatalf("detected %q", p.Detected.DistanceUnit)
	}
	plan, _ := PlanFuel(p.Fuel, target(units.Kilometers))
	if *plan[0].Odometer != 12010 {
		t.Fatalf("odometer converted: %d", *plan[0].Odometer)
	}
	// An explicit choice still converts.
	p, _ = Parse(load(t, "LubeLogger_GasRecords.csv"), Options{DistanceUnit: DistMi}, usDefaults)
	plan, _ = PlanFuel(p.Fuel, target(units.Kilometers))
	if *plan[0].Odometer != 19328 {
		t.Fatalf("explicit miles: %d", *plan[0].Odometer)
	}
}

// A newest-first export: a partial fill and the full one after it share a date.
func TestFuellySameDayOrder(t *testing.T) {
	csv := "car_name,miles,gallons,price,fuelup_date,partial_fuelup\n" +
		"Car,150,10,3,2024-03-09,0\n" +
		"Car,7,11,3,2024-03-02,0\n" +
		"Car,240,4,3,2024-03-02,1\n" +
		"Car,220,12,3,2024-02-20,0\n"
	p := parseFuelly(t, csv, Options{})
	got, errs := PlanFuel(p.Fuel, Target{OdometerUnit: DistMi, Loc: time.UTC, Now: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)})
	if len(errs) != 0 || len(got) != 4 {
		t.Fatalf("%d rows, errors %v", len(got), errs)
	}
	for i, want := range []int64{2200, 2400, 70, 1500} {
		if *got[i].TripTenths != want {
			t.Errorf("row %d: trip %d, want %d", i, *got[i].TripTenths, want)
		}
	}
}
