package app

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/importer"
)

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, content := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, content)
	}
	z.Close()
	return b.Bytes()
}

type sheetPreview struct {
	Counts struct {
		Fuel, Service, Upgrades, Vehicles, Expenses, Reminders, Warranties, Duplicates, Skipped, Errors int
	} `json:"counts"`
	Rows []struct {
		File, Kind, Status, Message string
		Line                        int
	} `json:"rows"`
	Needs    []string `json:"needs"`
	Vehicles []string `json:"vehicles"`
}

func (c *client) sheets(path, name string, data []byte, opts map[string]any) sheetPreview {
	c.h.t.Helper()
	st, b := c.importReq("/api/import/"+path, name, data, opts)
	if want := map[string]int{"preview": 200, "commit": 201}[path]; st != want {
		c.h.t.Fatalf("%s %s: %d %s", path, name, st, b)
	}
	var p sheetPreview
	if err := json.Unmarshal(b, &p); err != nil {
		c.h.t.Fatalf("%v: %s", err, b)
	}
	return p
}

var drivesteadOpts = map[string]any{"source": "drivestead"}

// A made-up garage that uses every file of the template.
func sampleGarage() map[string]string {
	return map[string]string{
		"vehicles.csv": "year,make,model,plate,odometer_unit,archived\n2019,Sample,Pickup,ABC123,mi,no\n2001,Sample,Wagon,,km,yes\n",
		"fuel.csv": "vehicle,date,odometer,volume,volume_unit,price_per_unit,total_cost,full,station\n" +
			"2019 Sample Pickup,2026-01-01 08:30,1000,10.000,gal_us,3.000,,yes,'=Corner()\n" +
			"ABC123,2026-01-15,1300,11.000,gal_us,,33.00,yes,Main\n" +
			"2001 Sample Wagon,2025-06-01,5000,40,l,1.500,,yes,\n",
		"services.csv": "vehicle,date,type,odometer,performed_by,shop,cost,parts,notes\n" +
			"2019 Sample Pickup,2026-02-01,Cabin air swap,1500,shop,'@Garage,89.95,2x Filter (Acme) #F-1; Washer,'-check again\n",
		"upgrades.csv": "vehicle,name,cost,status,install_date\n2019 Sample Pickup,Bed liner,199.00,,2025-11-20\n",
		"expenses.csv": "vehicle,date,category,amount,vendor\n2019 Sample Pickup,2026-01-05,Glovebox dues,612.00,Sample Mutual\n",
		"scheduled_services.csv": "vehicle,title,due_mode,due_odometer,due_date,completed\n" +
			"2019 Sample Pickup,Tire rotation,,7000,2027-01-01,no\n2019 Sample Pickup,Old task,,900,,yes\n",
		"warranties.csv": "vehicle,name,covers,end_date,end_odometer\n" +
			"2019 Sample Pickup,Powertrain,Whole vehicle,2035-01-01,60000\n2019 Sample Pickup,Bumper,,2020-01-01,\n",
	}
}

func exportRows(t *testing.T, c *client, kind string) []string {
	t.Helper()
	st, b := c.do("GET", "/api/export/"+kind, nil)
	if st != 200 {
		t.Fatalf("export %s: %d", kind, st)
	}
	rows, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	// Ids and the account name differ between users; nothing else may.
	var out []string
	for _, r := range rows[1:] {
		var keep []string
		for i, h := range rows[0] {
			if h != "id" && h != "vehicle_id" && h != "owner" {
				keep = append(keep, h+"="+r[i])
			}
		}
		out = append(out, strings.Join(keep, "|"))
	}
	slices.Sort(out)
	return out
}

var exportKinds = []string{"vehicles", "fuel", "service", "upgrades", "expenses", "reminders", "warranties"}

var exportFiles = map[string]string{"service": "services.csv", "reminders": "scheduled_services.csv"}

func TestImportTemplateLayoutRoundTripAndUndo(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	data := zipOf(t, sampleGarage())

	p := alice.sheets("preview", "garage.zip", data, drivesteadOpts)
	c := p.Counts
	if c.Errors != 0 || c.Vehicles != 2 || c.Fuel != 3 || c.Service != 1 || c.Upgrades != 1 || c.Expenses != 1 ||
		c.Reminders != 2 || c.Warranties != 2 || len(p.Needs) != 0 {
		t.Fatalf("preview %+v needs %v rows %+v", c, p.Needs, p.Rows)
	}
	if _, b := alice.do("GET", "/api/vehicles", nil); strings.Contains(string(b), "Pickup") {
		t.Fatal("preview wrote data")
	}
	alice.sheets("commit", "garage.zip", data, drivesteadOpts)

	// Importing the same files again adds nothing.
	if c := alice.sheets("preview", "garage.zip", data, drivesteadOpts).Counts; c.Fuel+c.Service+c.Upgrades+c.Vehicles+c.Expenses+c.Reminders+c.Warranties != 0 || c.Errors != 0 || c.Duplicates != 12 {
		t.Fatalf("re-preview %+v", c)
	}

	// Export everything and import it into an empty account: it comes out the same.
	files := map[string]string{}
	for _, k := range exportKinds {
		_, b := alice.do("GET", "/api/export/"+k, nil)
		name := exportFiles[k]
		if name == "" {
			name = k + ".csv"
		}
		files[name] = string(b)
	}
	if !strings.Contains(files["fuel.csv"], "'=Corner()") || !strings.Contains(files["services.csv"], "'@Garage") {
		t.Fatalf("export does not neutralise formulas: %s %s", files["fuel.csv"], files["services.csv"])
	}
	bob := h.user("bob", RoleUser)
	p = bob.sheets("preview", "export.zip", zipOf(t, files), drivesteadOpts)
	if p.Counts.Errors != 0 || len(p.Needs) != 0 {
		t.Fatalf("bob preview %+v needs %v rows %+v", p.Counts, p.Needs, p.Rows)
	}
	bob.sheets("commit", "export.zip", zipOf(t, files), drivesteadOpts)
	for _, k := range exportKinds {
		if a, b := exportRows(t, alice, k), exportRows(t, bob, k); !slices.Equal(a, b) {
			t.Errorf("%s differs after a round trip:\nwas  %q\nnow  %q", k, a, b)
		}
	}

	// Undo removes everything, the new vehicles included, unless something
	// was added to one since.
	var list struct {
		Imports []struct {
			ID, Remaining, Vehicles int64
		} `json:"imports"`
	}
	_, lb := bob.do("GET", "/api/imports", nil)
	json.Unmarshal(lb, &list)
	if len(list.Imports) != 1 || list.Imports[0].Vehicles != 2 || list.Imports[0].Remaining != 12 {
		t.Fatalf("imports %s", lb)
	}
	var vs []struct {
		ID    int64
		Model string
	}
	_, lb = bob.do("GET", "/api/vehicles", nil)
	json.Unmarshal(lb, &vs)
	for _, v := range vs {
		if v.Model == "Pickup" {
			bob.mustID("POST", fmt.Sprintf("/api/vehicles/%d/fuel", v.ID), map[string]any{
				"filled_at": 1774000000, "odometer": 2000, "volume": 10.0, "price_per_unit": 3.0, "is_full": true})
		}
	}
	st, b := bob.do("DELETE", fmt.Sprintf("/api/imports/%d", list.Imports[0].ID), nil)
	if st != 200 || !strings.Contains(string(b), `"vehicles":1`) || !strings.Contains(string(b), `"fuel":3`) {
		t.Fatalf("undo %d %s", st, b)
	}
	if got := exportRows(t, bob, "vehicles"); len(got) != 1 || !strings.Contains(got[0], "model=Pickup") {
		t.Fatalf("vehicles after undo: %q", got)
	}
	if got := exportRows(t, bob, "fuel"); len(got) != 1 {
		t.Fatalf("the fill-up added by hand must stay: %q", got)
	}
	// Alice's records are untouched.
	if got := exportRows(t, alice, "fuel"); len(got) != 3 {
		t.Fatalf("alice fuel: %q", got)
	}
}

func TestImportTemplateDownload(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	st, b := alice.do("GET", "/api/import/template", nil)
	if st != 200 {
		t.Fatalf("template %d", st)
	}
	// Uploading the untouched template adds nothing and reports no errors.
	p := alice.sheets("preview", "t.zip", b, drivesteadOpts)
	if len(p.Rows) != 0 || len(p.Needs) != 0 {
		t.Fatalf("untouched template: %+v %v", p.Rows, p.Needs)
	}
	// Every column of every file is recognised.
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	var files []importer.File
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, ".csv") {
			r, _ := f.Open()
			data, _ := io.ReadAll(r)
			files = append(files, importer.File{Name: f.Name, Data: data})
		}
	}
	up, err := importer.ParseSheets(files, importer.SourceDrivestead, nil, nil)
	if err != nil || len(up.Files) != len(importer.Sheets) {
		t.Fatalf("%v %+v", err, up)
	}
	for i, f := range up.Files {
		s := importer.SheetFor(f.Kind)
		if s == nil || len(f.Columns) != len(s.Fields) {
			t.Errorf("file %d (%s): kind %q columns %v", i, f.Name, f.Kind, f.Columns)
			continue
		}
		for name, header := range f.Columns {
			if name != header {
				t.Errorf("%s: %s read from %s", f.Name, name, header)
			}
		}
	}
}

func TestImportRowErrorsAndChoices(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	bob := h.user("bob", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Sample", "model": "Pickup", "odometer_unit": "mi"})

	// Problems are reported by row, and good rows still count.
	bad := "vehicle,date,category,amount\n,,Parking,4\n,2026-01-02,Parking,abc\n," + time.Now().AddDate(0, 1, 0).Format(time.DateOnly) + ",Parking,4\nNo such car,2026-01-02,Parking,4\n,2026-01-02,Parking,4\n"
	p := alice.sheets("preview", "expenses.csv", []byte(bad), map[string]any{"source": "drivestead", "vehicle_id": veh})
	if p.Counts.Errors != 4 || p.Counts.Expenses != 1 || !slices.Equal(p.Vehicles, []string{"No such car"}) {
		t.Fatalf("%+v %v %+v", p.Counts, p.Vehicles, p.Rows)
	}
	for i, want := range []string{"date: ", "amount: ", "date: is in the future", "choose which vehicle"} {
		if p.Rows[i].Line != i+2 || !strings.Contains(p.Rows[i].Message, want) {
			t.Errorf("row %d: %+v, want %q", i, p.Rows[i], want)
		}
	}

	// Someone else's vehicle can't be reached by id, name or mapping.
	row := []byte("vehicle,date,category,amount\n,2026-01-02,Parking,4\nSample Pickup,2026-01-03,Parking,4\nX,2026-01-04,Parking,4\n")
	p = bob.sheets("preview", "expenses.csv", row, map[string]any{"source": "drivestead", "vehicle_id": veh, "vehicle_map": map[string]int64{"X": veh}})
	if p.Counts.Expenses != 0 || p.Counts.Errors != 3 {
		t.Fatalf("bob: %+v %+v", p.Counts, p.Rows)
	}
	if st, _ := bob.importReq("/api/import/commit", "expenses.csv", row, map[string]any{"source": "drivestead", "vehicle_id": veh}); st != 422 {
		t.Fatalf("bob commit %d", st)
	}

	// Any other CSV: nothing is assumed until the user says what it holds,
	// which column is which, the date order and the units.
	other := []byte("When;Miles;Gallons;Paid\n03/04/2026;1000;10;30\n")
	opts := map[string]any{"source": "csv", "vehicle_id": veh}
	need := func(want ...string) {
		t.Helper()
		p := alice.sheets("preview", "log.csv", other, opts)
		if !slices.Equal(p.Needs, want) || len(p.Rows) != 0 {
			t.Fatalf("needs %v rows %d, want %v", p.Needs, len(p.Rows), want)
		}
		if st, b := alice.importReq("/api/import/commit", "log.csv", other, opts); st != 422 {
			t.Fatalf("commit with open choices: %d %s", st, b)
		}
	}
	need("kind:log.csv")
	opts["file_kinds"] = map[string]string{"log.csv": "fuel"}
	need("columns:log.csv")
	opts["column_map"] = map[string]map[string]string{"log.csv": {"date": "When", "odometer": "Miles", "volume": "Gallons", "total_cost": "Paid"}}
	need("date_order", "volume_unit", "distance_unit")
	opts["date_order"], opts["volume_unit"], opts["distance_unit"] = "dmy", "gal_us", "km"
	alice.sheets("commit", "log.csv", other, opts)
	got := exportRows(t, alice, "fuel")
	// Day first: 3 April. Kilometers become the vehicle's miles.
	if len(got) != 1 || !strings.Contains(got[0], "filled_at_utc=2026-04-03") || !strings.Contains(got[0], "odometer=621|") {
		t.Fatalf("%q", got)
	}
}

// Undoing an import that added a vehicle, and with it a category, leaves an
// audit entry with the vehicle's name and takes the category along.
func TestUndoImportWithNewVehicleIsAudited(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	files := zipOf(t, map[string]string{
		"vehicles.csv":   "year,make,model\n2019,Sample,Pickup\n",
		"expenses.csv":   "vehicle,date,category,amount\n2019 Sample Pickup,2026-01-05,Glovebox dues,12\n2019 Sample Pickup,2026-01-06,Insurance,5\n",
		"warranties.csv": "vehicle,name,end_date\n2019 Sample Pickup,Powertrain,2035-01-01\n",
	})
	alice.sheets("commit", "one.zip", files, drivesteadOpts)
	categories := func() string {
		var names string
		if err := h.srv.db.Read.QueryRow("SELECT group_concat(c.name) FROM expense_categories c JOIN users u ON u.id = c.user_id WHERE u.username = 'alice'").Scan(&names); err != nil {
			t.Fatal(err)
		}
		return names
	}
	if !strings.Contains(categories(), "Glovebox dues") {
		t.Fatal(categories())
	}
	var batch int64
	if err := h.srv.db.Read.QueryRow("SELECT max(id) FROM import_batches").Scan(&batch); err != nil {
		t.Fatal(err)
	}
	if st, b := alice.do("DELETE", fmt.Sprintf("/api/imports/%d", batch), nil); st != 200 {
		t.Fatalf("undo %d %s", st, b)
	}
	var detail, vehicle string
	var vehicleID *int64
	if err := h.srv.db.Read.QueryRow("SELECT detail, vehicle_name, vehicle_id FROM auth_events WHERE event = 'import_undone'").
		Scan(&detail, &vehicle, &vehicleID); err != nil {
		t.Fatalf("no import_undone entry: %v", err)
	}
	if vehicleID != nil || !strings.Contains(vehicle, "Sample Pickup") ||
		!strings.Contains(detail, "1 vehicles, 2 expenses, 0 scheduled, 1 warranties") {
		t.Fatalf("entry %q %q %v", detail, vehicle, vehicleID)
	}
	if got := categories(); strings.Contains(got, "Glovebox dues") || !strings.Contains(got, "Insurance") {
		t.Fatalf("categories after undo: %s", got)
	}
}

// Undoing an import keeps a vehicle that has tires or an issue by now:
// deleting it would take them along.
func TestUndoImportKeepsVehicleWithTiresOrIssues(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	alice.sheets("commit", "vehicles.csv", []byte("year,make,model\n2019,Sample,Pickup\n2020,Sample,Van\n2021,Sample,Coupe\n"), drivesteadOpts)
	id := func(model string) (n int64) {
		if err := h.srv.db.Read.QueryRow("SELECT id FROM vehicles WHERE model = ?", model).Scan(&n); err != nil {
			t.Fatal(model, err)
		}
		return n
	}
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/issues", id("Pickup")), issueBody("Rattle", nil))
	if st, b := alice.do("POST", fmt.Sprintf("/api/vehicles/%d/tire-sets", id("Van")), map[string]any{"name": "Winter",
		"tires": []any{map[string]any{"brand": "Corvane", "size": "205/55R16"}}}); st != 201 {
		t.Fatalf("tires: %d %s", st, b)
	}
	var batch int64
	if err := h.srv.db.Read.QueryRow("SELECT max(id) FROM import_batches").Scan(&batch); err != nil {
		t.Fatal(err)
	}
	if st, b := alice.do("DELETE", fmt.Sprintf("/api/imports/%d", batch), nil); st != 200 {
		t.Fatalf("undo %d %s", st, b)
	}
	id("Pickup")
	id("Van")
	var left int
	if err := h.srv.db.Read.QueryRow("SELECT count(*) FROM vehicles").Scan(&left); err != nil || left != 2 {
		t.Errorf("%d vehicles left, want 2 (%v)", left, err)
	}
}
