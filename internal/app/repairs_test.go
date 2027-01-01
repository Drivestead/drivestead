package app

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func serviceList(t *testing.T, c *client, car int64) []serviceDTO {
	t.Helper()
	st, b := c.do("GET", fmt.Sprintf("/api/vehicles/%d/service", car), nil)
	var l []serviceDTO
	if err := json.Unmarshal(b, &l); st != 200 || err != nil {
		t.Fatalf("service %d %s", st, b)
	}
	return l
}

// A repair is a mark on the record, and everything that lists or adds up
// service records tells the two apart.
func TestServiceRepairs(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	car := admin.mustID("POST", "/api/vehicles", map[string]any{"make": "Mazda", "model": "3", "odometer_unit": "mi"})
	day := time.Now().UTC().Format("2006-01-02")
	body := func(cents int, more map[string]any) map[string]any {
		b := map[string]any{"service_type_id": firstServiceType(t, admin, ""), "service_date": day, "performed_by": "diy", "cost_cents": cents}
		for k, v := range more {
			b[k] = v
		}
		return b
	}
	path := fmt.Sprintf("/api/vehicles/%d/service", car)
	mustNested(t, admin, "POST", path, body(1000, nil), "record")
	id := mustNested(t, admin, "POST", path, body(5000, map[string]any{"repair": true}), "record")
	repairs := func() (n int, last bool) {
		for _, r := range serviceList(t, admin, car) {
			if r.Repair {
				n++
			}
			if r.ID == id {
				last = r.Repair
			}
		}
		return
	}
	if n, is := repairs(); n != 1 || !is {
		t.Fatalf("%d repairs, %v", n, is)
	}
	// A change that doesn't mention it keeps it; one that does sets it.
	for _, x := range []struct {
		more map[string]any
		want bool
	}{{nil, true}, {map[string]any{"repair": nil}, true}, {map[string]any{"repair": false}, false}, {nil, false}, {map[string]any{"repair": true}, true}} {
		if st, b := admin.do("PUT", fmt.Sprintf("/api/service/%d", id), body(5000, x.more)); st != 200 {
			t.Fatalf("%d %s", st, b)
		}
		if _, is := repairs(); is != x.want {
			t.Errorf("after %v: repair %v", x.more, is)
		}
	}
	if st, _ := admin.do("POST", path, body(1, map[string]any{"repair": "yes"})); st != 400 {
		t.Errorf("text as repair: %d", st)
	}

	_, b := admin.do("GET", "/api/insights/year", nil)
	var year struct {
		Report struct {
			Total struct{ Values map[string]*float64 }
		}
		Biggest []struct{ Repair bool } `json:"biggest_services"`
	}
	if err := json.Unmarshal(b, &year); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]float64{"service_spend": 60, "maintenance_spend": 10, "repair_spend": 50, "total_spend": 60} {
		if v := year.Report.Total.Values[k]; v == nil || *v != want {
			t.Errorf("insights %s: %s", k, b)
		}
	}
	if len(year.Biggest) != 2 || !year.Biggest[0].Repair || year.Biggest[1].Repair {
		t.Errorf("biggest %+v", year.Biggest)
	}
	if _, b := admin.do("GET", "/api/search?q=repair", nil); strings.Count(string(b), `"type":"service"`) != 1 {
		t.Errorf("search %s", b)
	}
	if _, b := admin.do("GET", fmt.Sprintf("/api/vehicles/%d/timeline", car), nil); strings.Count(string(b), `"kind":"repair"`) == 0 {
		t.Errorf("timeline %s", b)
	}

	s := connect(t, h, assistant(t, admin, h.userID("admin")), "")
	out, _ := call(t, s, "get_costs", map[string]any{"from": day, "to": day})
	if !strings.Contains(out, `"maintenance":10`) || !strings.Contains(out, `"repairs":50`) || !strings.Contains(out, `"total":60`) {
		t.Errorf("costs %s", out)
	}
	out, _ = call(t, s, "list_service_records", map[string]any{"vehicle_id": car})
	if strings.Count(out, `"kind":"repair"`) != 1 || strings.Count(out, `"kind":"maintenance"`) != 1 {
		t.Errorf("records %s", out)
	}

	// The export carries it, and comes back in the same.
	_, csv := admin.do("GET", "/api/export/service", nil)
	if exp := exportRows(t, admin, "service"); len(exp) != 2 || !strings.Contains(strings.Join(exp, "\n"), "repair=true") || !strings.Contains(strings.Join(exp, "\n"), "repair=false") {
		t.Errorf("export %q", exp)
	}
	bob := h.user("bob", RoleUser)
	bobCar := bob.mustID("POST", "/api/vehicles", map[string]any{"make": "Mazda", "model": "3", "odometer_unit": "mi"})
	bob.sheets("commit", "services.csv", csv, drivesteadOpts)
	n := 0
	for _, r := range serviceList(t, bob, bobCar) {
		if r.Repair != (r.CostCents == 5000) {
			t.Errorf("imported %+v", r)
		}
		n++
	}
	if n != 2 {
		t.Errorf("%d imported", n)
	}
}

func TestImportLubeLoggerRepairs(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	opts := map[string]any{"source": "lubelogger", "performed_by": "diy"}
	for name, want := range map[string]bool{"LubeLogger_ServiceRecords.csv": false, "LubeLogger_RepairRecords.csv": true} {
		car := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Mazda", "model": name, "odometer_unit": "mi"})
		opts["vehicle_id"] = car
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		w, _ := zw.Create(name)
		w.Write(fixture(t, "LubeLogger_ServiceRecords.csv")) // both exports have the same columns
		zw.Close()
		if st, b := alice.importReq("/api/import/commit", "export.zip", buf.Bytes(), opts); st != 201 {
			t.Fatalf("commit %d %s", st, b)
		}
		l := serviceList(t, alice, car)
		if len(l) != 2 || l[0].Repair != want || l[1].Repair != want {
			t.Errorf("%s: %+v", name, l)
		}
	}
}
