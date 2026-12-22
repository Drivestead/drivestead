package importer

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/economy"
	"github.com/Drivestead/drivestead/internal/units"
)

var usDefaults = Defaults{VolumeUnit: VolUSGal}

func target(odoUnit string) Target {
	return Target{OdometerUnit: odoUnit, Loc: time.UTC, Now: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)}
}

func load(t *testing.T, names ...string) []File {
	t.Helper()
	var out []File
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join("testdata", n))
		if err != nil {
			t.Fatal(err)
		}
		fs, err := Open(n, b)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, fs...)
	}
	return out
}

func TestFuellyUS(t *testing.T) {
	p, err := Parse(load(t, "fuelly_us.csv"), Options{}, usDefaults)
	if err != nil {
		t.Fatal(err)
	}
	if p.Detected.Source != SourceFuelly || p.Detected.VolumeUnit != VolUSGal || p.Detected.DistanceUnit != DistMi {
		t.Fatalf("detected %+v", p.Detected)
	}
	if len(p.Errors) != 0 || len(p.Fuel) != 5 {
		t.Fatalf("errors %v, fuel %d", p.Errors, len(p.Fuel))
	}
	if len(p.Vehicles) != 1 || p.Vehicles[0] != "Daily Driver" {
		t.Fatalf("vehicles %v", p.Vehicles)
	}
	plan, errs := PlanFuel(p.Fuel, target(units.Miles))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	first := plan[0]
	if *first.Odometer != 45012 || first.VolumeMilli != 15201 || first.PriceMills != 3459 || first.Cents != 5258 {
		t.Fatalf("first %+v", first)
	}
	if first.Station == nil || *first.Station != "Shell" || first.Day != "2024-01-03" {
		t.Fatalf("first %+v", first)
	}
	if plan[2].IsFull || !plan[4].Missed {
		t.Fatal("partial / missed flags lost")
	}
	if plan[1].Notes == nil || !strings.Contains(*plan[1].Notes, "Tags: commute") {
		t.Fatalf("tags not kept: %v", plan[1].Notes)
	}
	// The formula-looking station is stored as text; export neutralises it.
	if plan[4].Station == nil || !strings.HasPrefix(*plan[4].Station, "=HYPERLINK") {
		t.Fatalf("station %v", plan[4].Station)
	}

	// MPG chain: 1->2 full (318 mi / 14.862), 2->4 with a partial in between
	// (310 mi / 13.6), and 5 is "missed previous" so no segment closes there.
	var fills []economy.Fill
	for i, f := range plan {
		fills = append(fills, economy.Fill{ID: int64(i), Odometer: f.Odometer, IsFull: f.IsFull, MissedPrevious: f.Missed,
			Liters: units.MilliToLiters(f.VolumeMilli, f.VolumeUnit), CostCents: f.Cents})
	}
	segs := economy.Segments(fills)
	if len(segs) != 2 || segs[0].Distance != 318 || segs[1].Distance != 310 {
		t.Fatalf("segments %+v", segs)
	}
}

func TestFuellyMetricIntoMilesVehicle(t *testing.T) {
	p, err := Parse(load(t, "fuelly_metric.csv"), Options{}, usDefaults)
	if err != nil {
		t.Fatal(err)
	}
	if p.Detected.VolumeUnit != VolL || p.Detected.DistanceUnit != DistKm {
		t.Fatalf("detected %+v", p.Detected)
	}
	if len(p.Errors) != 0 {
		t.Fatal(p.Errors)
	}
	// Mixed date formats in one file: ISO and Fuelly's M/D/YY.
	if p.Fuel[1].Date.String() != "2024-01-20" {
		t.Fatal(p.Fuel[1].Date)
	}
	plan, errs := PlanFuel(p.Fuel, target(units.Miles))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if *plan[0].Odometer != 138565 { // 222998 km = 138564.75 mi
		t.Fatalf("odometer %d", *plan[0].Odometer)
	}
	if plan[0].VolumeUnit != units.Liters || plan[0].VolumeMilli != 31139 || plan[0].Cents != 3547 {
		t.Fatalf("plan %+v", plan[0])
	}
}

func TestFuellyUKGallons(t *testing.T) {
	csv := "fuelup_date,odometer,gallons,price\n2024-03-01,1000,10,6.50\n"
	p, err := Parse([]File{{Name: "uk.csv", Data: []byte(csv)}}, Options{Source: SourceFuelly, VolumeUnit: VolUKGal}, usDefaults)
	if err != nil {
		t.Fatal(err)
	}
	plan, errs := PlanFuel(p.Fuel, target(units.Miles))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if plan[0].VolumeUnit != units.Liters || plan[0].VolumeMilli != 45461 || plan[0].Cents != 6500 {
		t.Fatalf("plan %+v", plan[0])
	}
}

func TestLubeLoggerFuel(t *testing.T) {
	p, err := Parse(load(t, "LubeLogger_GasRecords.csv"), Options{}, usDefaults)
	if err != nil {
		t.Fatal(err)
	}
	if p.Detected.Source != SourceLubeLogger || p.Files[0].Kind != KindFuel || len(p.Errors) != 0 {
		t.Fatalf("%+v %v", p.Files, p.Errors)
	}
	plan, errs := PlanFuel(p.Fuel, target(units.Miles))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if plan[0].Cents != 3920 || plan[0].PriceMills != 3500 || plan[0].VolumeUnit != units.USGallons {
		t.Fatalf("plan %+v", plan[0])
	}
	if plan[2].IsFull || !plan[4].Missed || !plan[3].IsFull {
		t.Fatal("flags")
	}
	if plan[1].Notes == nil || *plan[1].Notes != "Highway trip\nTags: roadtrip" {
		t.Fatalf("notes %q", *plan[1].Notes)
	}
}

func TestLubeLoggerGermanLocale(t *testing.T) {
	p, err := Parse(load(t, "lubelogger_de_fuel.csv"), Options{}, Defaults{VolumeUnit: VolL})
	if err != nil {
		t.Fatal(err)
	}
	if p.Detected.Decimal != DecimalComma || p.Detected.DateOrder != OrderDMY || len(p.Errors) != 0 {
		t.Fatalf("%+v %v", p.Detected, p.Errors)
	}
	plan, _ := PlanFuel(p.Fuel, target(units.Kilometers))
	if *plan[0].Odometer != 45120 || plan[0].VolumeMilli != 42500 || plan[0].Cents != 7608 || plan[0].Day != "2024-01-13" {
		t.Fatalf("plan %+v", plan[0])
	}
}

func TestLubeLoggerZipOfRecords(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range []string{"LubeLogger_GasRecords.csv", "LubeLogger_ServiceRecords.csv", "LubeLogger_UpgradeRecords.csv"} {
		b, _ := os.ReadFile(filepath.Join("testdata", n))
		w, _ := zw.Create("export/" + n)
		w.Write(b)
	}
	w, _ := zw.Create("images/car.jpg")
	w.Write([]byte("not read"))
	zw.Close()

	files, err := Open("lube.zip", buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 || files[1].Name != "LubeLogger_ServiceRecords.csv" {
		t.Fatalf("files %+v", files)
	}
	p, err := Parse(files, Options{}, usDefaults)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Fuel) != 5 || len(p.Records) != 3 || len(p.Errors) != 0 {
		t.Fatalf("fuel %d records %d errors %v", len(p.Fuel), len(p.Records), p.Errors)
	}
	recs, errs := PlanRecords(p.Records, target(units.Miles))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	kinds := map[Kind]int{}
	for _, r := range recs {
		kinds[r.Kind]++
	}
	if kinds[KindService] != 2 || kinds[KindUpgrade] != 1 {
		t.Fatalf("kinds %v", kinds)
	}
	if recs[0].Name != "Oil Change" || recs[0].CostCents != 6499 || *recs[0].Odometer != 12200 {
		t.Fatalf("rec %+v", recs[0])
	}
}

// Service, repair and upgrade exports share one layout (this column order is
// what real LubeLogger exports use), so a file whose name doesn't say must
// not be guessed.
func TestLubeLoggerUnnamedRecordsNeedChoice(t *testing.T) {
	data := []byte("Date,Description,Cost,Notes,Odometer,Tags\r\n" +
		"7/13/2026,Traffic cones,$50.00,five,0,\r\n" +
		"8/13/2026,\"Water Pump, Timing\",\"$4,081.00\",parts,134575,\r\n")
	const name = "3f2a9c1e-5b7d-4e8a-9c21-7d4e5f6a8b90.csv"
	files := []File{{Name: name, Data: data}}

	p, err := Parse(files, Options{Source: SourceAuto}, usDefaults)
	if err != nil {
		t.Fatal(err)
	}
	if p.Files[0].Kind != KindUnknown || !p.Files[0].Choosable || len(p.Records) != 0 || len(p.NeedsKind()) != 1 {
		t.Fatalf("%+v records %d", p.Files[0], len(p.Records))
	}

	for _, k := range []Kind{KindService, KindRepair, KindUpgrade} {
		p, _ = Parse(files, Options{Source: SourceLubeLogger, FileKinds: map[string]Kind{name: k}}, usDefaults)
		if p.Files[0].Kind != k || len(p.Records) != 2 || p.Records[0].Kind != k || len(p.NeedsKind()) != 0 {
			t.Fatalf("%s: %+v", k, p.Files[0])
		}
	}
	recs, errs := PlanRecords(p.Records, target(units.Miles))
	if len(errs) != 0 || recs[0].Odometer != nil || recs[1].CostCents != 408100 {
		t.Fatalf("%+v %v", recs, errs)
	}

	p, _ = Parse(files, Options{Source: SourceLubeLogger, FileKinds: map[string]Kind{name: KindSkip}}, usDefaults)
	if len(p.Records) != 0 || len(p.NeedsKind()) != 0 {
		t.Fatalf("skip: %+v", p.Files[0])
	}
}

// The user's choice beats the file name.
func TestFileKindOverridesName(t *testing.T) {
	p, err := Parse(load(t, "LubeLogger_ServiceRecords.csv"),
		Options{FileKinds: map[string]Kind{"LubeLogger_ServiceRecords.csv": KindUpgrade}}, usDefaults)
	if err != nil || p.Files[0].Kind != KindUpgrade || p.Records[0].Kind != KindUpgrade {
		t.Fatalf("%v %+v", err, p.Files)
	}
}

func TestRowErrors(t *testing.T) {
	csv := "fuelup_date,odometer,gallons,price\n" +
		"2024-13-45,1000,10,3\n" + // bad date
		"2024-01-02,1100,,3\n" + // no volume
		"2024-01-03,1200,10,\n" + // no price
		"2099-01-01,1300,10,3\n" + // future
		"2024-01-04,abc,10,3\n" + // bad number
		"2024-01-05,1400,10,3\n"
	p, err := Parse([]File{{Name: "f.csv", Data: []byte(csv)}}, Options{Source: SourceFuelly}, usDefaults)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Errors) != 4 || len(p.Fuel) != 2 {
		t.Fatalf("errors %v fuel %d", p.Errors, len(p.Fuel))
	}
	plan, errs := PlanFuel(p.Fuel, target(units.Miles))
	if len(errs) != 1 || errs[0].Line != 5 || len(plan) != 1 {
		t.Fatalf("plan errs %v", errs)
	}
}

func TestDetectDateOrder(t *testing.T) {
	cases := []struct {
		in        []string
		order     string
		ambiguous bool
	}{
		{[]string{"1/5/2024", "1/19/2024"}, OrderMDY, false},
		{[]string{"5/1/2024", "19/1/2024"}, OrderDMY, false},
		{[]string{"01.02.2024"}, OrderDMY, false},
		{[]string{"1/2/2024", "3/4/2024"}, OrderMDY, true},
		{[]string{"2024-01-02"}, OrderMDY, false},
	}
	for _, c := range cases {
		o, a := DetectDateOrder(c.in)
		if o != c.order || a != c.ambiguous {
			t.Errorf("%v: got %s %v", c.in, o, a)
		}
	}
}

func TestParseDate(t *testing.T) {
	cases := map[string]string{
		"2024-01-03":             "2024-01-03",
		"2024-01-03 23:53:49":    "2024-01-03",
		"2024-01-03T23:53:49Z":   "2024-01-03",
		"1/20/24":                "2024-01-20",
		"12/31/1999 11:59:00 PM": "1999-12-31",
	}
	for in, want := range cases {
		d, err := ParseDate(in, OrderMDY)
		if err != nil || d.String() != want {
			t.Errorf("%q: %v %v", in, d, err)
		}
	}
	d, _ := ParseDate("1/2/2024 12:30 AM", OrderMDY)
	if d.Hour != 0 || d.Min != 30 {
		t.Errorf("12 AM: %+v", d)
	}
	for _, bad := range []string{"", "2/30/2024", "yesterday", "13/13/2024", "2024-01-02 25:00"} {
		if _, err := ParseDate(bad, OrderMDY); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestParseNumber(t *testing.T) {
	cases := []struct {
		in, dec string
		want    float64
	}{
		{"$1,234.56", DecimalDot, 1234.56},
		{"1.234,56 €", DecimalComma, 1234.56},
		{"42,5", DecimalComma, 42.5},
		{"3.459", DecimalDot, 3.459},
		{" 15.201 gal", DecimalDot, 15.201},
	}
	for _, c := range cases {
		got, ok, err := ParseNumber(c.in, c.dec)
		if err != nil || !ok || got != c.want {
			t.Errorf("%q: %v %v %v", c.in, got, ok, err)
		}
	}
	if _, _, err := ParseNumber("abc", DecimalDot); err == nil {
		t.Error("abc accepted")
	}
	if _, _, err := ParseNumber("1-2", DecimalDot); err == nil {
		t.Error("1-2 accepted")
	}
}

func TestSanitizeText(t *testing.T) {
	in := "ok\x00\x07 text\u202Egnp.exe\r\nline2"
	if got := sanitizeText(in); got != "ok text gnp.exe\nline2" && got != "ok textgnp.exe\nline2" {
		t.Fatalf("%q", got)
	}
}

func TestLongDescriptionKeptInNotes(t *testing.T) {
	long := strings.Repeat("Replaced front brake pads and rotors ", 5)
	rows := []RecordRow{{Kind: KindService, Date: Date{Y: 2024, M: 1, D: 1}, Description: long}}
	recs, _ := PlanRecords(rows, target(units.Miles))
	if n := len([]rune(recs[0].Name)); n != maxServiceType {
		t.Fatalf("name length %d", n)
	}
	if recs[0].Notes == nil || !strings.Contains(*recs[0].Notes, strings.TrimSpace(long)) {
		t.Fatal("full description not kept in notes")
	}
}

func TestDedupeKeysStable(t *testing.T) {
	p1, _ := Parse(load(t, "fuelly_us.csv"), Options{}, usDefaults)
	p2, _ := Parse(load(t, "fuelly_us.csv"), Options{}, usDefaults)
	a, _ := PlanFuel(p1.Fuel, target(units.Miles))
	b, _ := PlanFuel(p2.Fuel, target(units.Miles))
	seen := map[string]bool{}
	for i := range a {
		if a[i].Key() != b[i].Key() {
			t.Fatal("keys differ between identical imports")
		}
		if seen[a[i].Key()] {
			t.Fatal("two different rows share a key")
		}
		seen[a[i].Key()] = true
	}
}
