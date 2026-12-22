package app

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "importer", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (c *client) importReq(path, filename string, data []byte, opts map[string]any) (int, []byte) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	ob, _ := json.Marshal(opts)
	mw.WriteField("options", string(ob))
	fw, _ := mw.CreateFormFile("file", filename)
	fw.Write(data)
	mw.Close()
	return c.req("POST", path, nil, func(r *http.Request) {
		r.Body = ioNopCloser(bytes.NewReader(body.Bytes()))
		r.ContentLength = int64(body.Len())
		r.Header.Set("Content-Type", mw.FormDataContentType())
	})
}

type previewResp struct {
	Counts struct {
		Fuel, Service, Upgrades, Duplicates, Skipped, Errors int
	} `json:"counts"`
	Rows []struct {
		Line    int    `json:"line"`
		Status  string `json:"status"`
		Message string `json:"message"`
	} `json:"rows"`
	Vehicles []string `json:"vehicles"`
}

func decodePreview(t *testing.T, b []byte) previewResp {
	t.Helper()
	var p previewResp
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return p
}

func TestImportFuellyPreviewCommitDedupeUndo(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Toyota", "model": "Tacoma", "odometer_unit": "mi"})
	data := fixture(t, "fuelly_us.csv")
	opts := map[string]any{"source": "fuelly", "vehicle_id": veh}

	st, b := alice.importReq("/api/import/preview", "fuelly.csv", data, opts)
	if st != 200 {
		t.Fatalf("preview %d %s", st, b)
	}
	p := decodePreview(t, b)
	if p.Counts.Fuel != 5 || p.Counts.Errors != 0 || p.Counts.Duplicates != 0 {
		t.Fatalf("preview counts %+v", p.Counts)
	}
	// Preview writes nothing.
	_, lb := alice.do("GET", fmt.Sprintf("/api/vehicles/%d/fuel", veh), nil)
	if strings.Contains(string(lb), `"odometer":45012`) {
		t.Fatal("preview wrote data")
	}

	st, b = alice.importReq("/api/import/commit", "fuelly.csv", data, opts)
	if st != 201 {
		t.Fatalf("commit %d %s", st, b)
	}
	var fuel struct {
		Logs []struct {
			Odometer *int64   `json:"odometer"`
			Economy  *float64 `json:"economy"`
		} `json:"logs"`
		Summary struct {
			Segments int `json:"segments"`
		} `json:"summary"`
	}
	_, lb = alice.do("GET", fmt.Sprintf("/api/vehicles/%d/fuel", veh), nil)
	json.Unmarshal(lb, &fuel)
	if len(fuel.Logs) != 5 || fuel.Summary.Segments != 2 {
		t.Fatalf("after commit: %d logs, %d segments: %s", len(fuel.Logs), fuel.Summary.Segments, lb)
	}

	// Re-importing the same file finds only duplicates and refuses to commit.
	_, b = alice.importReq("/api/import/preview", "fuelly.csv", data, opts)
	if p := decodePreview(t, b); p.Counts.Fuel != 0 || p.Counts.Duplicates != 5 {
		t.Fatalf("re-preview %+v", p.Counts)
	}
	if st, b := alice.importReq("/api/import/commit", "fuelly.csv", data, opts); st != 422 {
		t.Fatalf("re-commit %d %s", st, b)
	}

	var list struct {
		Imports []struct {
			ID        int64 `json:"id"`
			Fuel      int64 `json:"fuel"`
			Remaining int64 `json:"remaining"`
		} `json:"imports"`
	}
	_, lb = alice.do("GET", "/api/imports", nil)
	json.Unmarshal(lb, &list)
	if len(list.Imports) != 1 || list.Imports[0].Fuel != 5 || list.Imports[0].Remaining != 5 {
		t.Fatalf("imports %s", lb)
	}
	batch := list.Imports[0].ID

	// A fill-up added by hand is not touched by undo.
	manual := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/fuel", veh), map[string]any{
		"filled_at": 1717243200, "odometer": 47000, "volume": 10.0, "price_per_unit": 3.5, "is_full": true})

	// Bob can neither see nor undo Alice's import.
	bob := h.user("bob", RoleUser)
	if st, _ := bob.do("DELETE", fmt.Sprintf("/api/imports/%d", batch), nil); st != 404 {
		t.Fatalf("bob undo: %d", st)
	}
	_, lb = bob.do("GET", "/api/imports", nil)
	if strings.Contains(string(lb), fmt.Sprintf(`"id":%d`, batch)) {
		t.Fatal("bob sees alice's imports")
	}

	if st, b := alice.do("DELETE", fmt.Sprintf("/api/imports/%d", batch), nil); st != 200 || !strings.Contains(string(b), `"fuel":5`) {
		t.Fatalf("undo %d %s", st, b)
	}
	_, lb = alice.do("GET", fmt.Sprintf("/api/vehicles/%d/fuel", veh), nil)
	json.Unmarshal(lb, &fuel)
	if len(fuel.Logs) != 1 || *fuel.Logs[0].Odometer != 47000 {
		t.Fatalf("after undo: %s (manual id %d)", lb, manual)
	}
	if st, _ := alice.do("DELETE", fmt.Sprintf("/api/imports/%d", batch), nil); st != 422 {
		t.Fatalf("second undo: %d", st)
	}
}

func TestImportIntoOtherUsersVehicleRejected(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	bob := h.user("bob", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Toyota", "model": "Tacoma", "odometer_unit": "mi"})
	data := fixture(t, "fuelly_us.csv")
	for _, path := range []string{"/api/import/preview", "/api/import/commit"} {
		st, b := bob.importReq(path, "f.csv", data, map[string]any{"source": "fuelly", "vehicle_id": veh})
		if path == "/api/import/preview" {
			p := decodePreview(t, b)
			if st != 200 || p.Counts.Fuel != 0 || p.Counts.Errors != 5 {
				t.Fatalf("bob preview %d %+v", st, p.Counts)
			}
			continue
		}
		if st != 422 {
			t.Fatalf("bob commit %d %s", st, b)
		}
	}
	// Vehicle map can't point at someone else's vehicle either.
	st, b := bob.importReq("/api/import/preview", "f.csv", data, map[string]any{"source": "fuelly", "vehicle_map": map[string]int64{"Daily Driver": veh}})
	if p := decodePreview(t, b); st != 200 || p.Counts.Fuel != 0 {
		t.Fatalf("bob map %d %+v", st, p.Counts)
	}
	if st, _ := (&client{h: h}).importReq("/api/import/preview", "f.csv", data, map[string]any{}); st != 401 {
		t.Fatalf("anonymous: %d", st)
	}
}

func TestImportLubeLoggerZipAndGap(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Mazda", "model": "3", "odometer_unit": "mi"})
	// A fill-up already in Drivestead before the imported range.
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/fuel", veh), map[string]any{
		"filled_at": 1672574400, "odometer": 9000, "volume": 10.0, "price_per_unit": 3.0, "is_full": true})

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range []string{"LubeLogger_GasRecords.csv", "LubeLogger_ServiceRecords.csv", "LubeLogger_UpgradeRecords.csv"} {
		w, _ := zw.Create(n)
		w.Write(fixture(t, n))
	}
	zw.Close()
	opts := map[string]any{"source": "lubelogger", "vehicle_id": veh, "performed_by": "diy"}
	st, b := alice.importReq("/api/import/preview", "export.zip", buf.Bytes(), opts)
	p := decodePreview(t, b)
	if st != 200 || p.Counts.Fuel != 5 || p.Counts.Service != 2 || p.Counts.Upgrades != 1 || p.Counts.Errors != 0 {
		t.Fatalf("preview %d %+v %s", st, p.Counts, b)
	}
	if !strings.Contains(string(b), "missed previous") {
		t.Fatal("gap after existing fill not flagged")
	}
	if st, b := alice.importReq("/api/import/commit", "export.zip", buf.Bytes(), opts); st != 201 {
		t.Fatalf("commit %d %s", st, b)
	}
	_, sb := alice.do("GET", fmt.Sprintf("/api/vehicles/%d/service", veh), nil)
	if !strings.Contains(string(sb), `"type_name":"Oil Change"`) || !strings.Contains(string(sb), `"performed_by":"diy"`) {
		t.Fatalf("service %s", sb)
	}
	_, ub := alice.do("GET", fmt.Sprintf("/api/vehicles/%d/upgrades", veh), nil)
	if !strings.Contains(string(ub), `"name":"LED headlight bulbs"`) {
		t.Fatalf("upgrades %s", ub)
	}
	// Only the first imported fill is flagged, so later segments still count.
	var fuel struct {
		Summary struct {
			Segments int `json:"segments"`
		} `json:"summary"`
	}
	_, fb := alice.do("GET", fmt.Sprintf("/api/vehicles/%d/fuel", veh), nil)
	json.Unmarshal(fb, &fuel)
	if fuel.Summary.Segments != 2 {
		t.Fatalf("segments %d: %s", fuel.Summary.Segments, fb)
	}
}

func TestImportRejectsBadUploads(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Ford", "model": "F-150", "odometer_unit": "mi"})

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("../../etc/evil.csv")
	w.Write([]byte("Date,Description\n"))
	zw.Close()
	if st, b := alice.importReq("/api/import/preview", "x.zip", buf.Bytes(), map[string]any{"vehicle_id": veh}); st != 422 || !strings.Contains(string(b), "unsafe") {
		t.Fatalf("zip slip: %d %s", st, b)
	}
	if st, _ := alice.importReq("/api/import/preview", "x.csv", []byte("hello,world\n1,2\n"), map[string]any{"vehicle_id": veh}); st != 422 {
		t.Fatalf("unknown format: %d", st)
	}
	if st, _ := alice.importReq("/api/import/preview", "x.csv", []byte("a\n"), map[string]any{"vehicle_id": veh, "bogus": 1}); st != 400 {
		t.Fatalf("unknown option: %d", st)
	}
	big := bytes.Repeat([]byte("a"), (20<<20)+100)
	if st, _ := alice.importReq("/api/import/preview", "x.csv", big, map[string]any{"vehicle_id": veh}); st != 413 {
		t.Fatalf("oversize: %d", st)
	}
}

func TestExportNeutralisesImportedFormula(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Toyota", "model": "Tacoma", "odometer_unit": "mi"})
	data := fixture(t, "fuelly_us.csv")
	if st, b := alice.importReq("/api/import/commit", "f.csv", data, map[string]any{"source": "fuelly", "vehicle_id": veh}); st != 201 {
		t.Fatalf("commit %d %s", st, b)
	}
	_, csv := alice.do("GET", "/api/export/fuel", nil)
	if strings.Contains(string(csv), ",=HYPERLINK") || strings.Contains(string(csv), ",\"=HYPERLINK") {
		t.Fatalf("formula not neutralised: %s", csv)
	}
	if !strings.Contains(string(csv), "'=HYPERLINK") {
		t.Fatalf("station missing: %s", csv)
	}
}

func TestCSVSafe(t *testing.T) {
	cases := map[string]string{
		"=1+1":       "'=1+1",
		"  =cmd|x":   "'  =cmd|x",
		"@SUM(A1)":   "'@SUM(A1)",
		"\t=1":       "'\t=1",
		"＝1+1":       "'＝1+1",
		"|calc":      "'|calc",
		"Shell":      "Shell",
		"":           "",
		"   ":        "   ",
		"3.459":      "3.459",
		"2024-01-03": "2024-01-03",
	}
	for in, want := range cases {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q) = %q, want %q", in, got, want)
		}
	}
}

// SQLite reuses the highest rowid after a delete. An imported row deleted by
// hand must not leave a stale link that makes undo delete a newer row.
func TestUndoAfterRowidReuse(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Toyota", "model": "Tacoma", "odometer_unit": "mi"})
	if st, b := alice.importReq("/api/import/commit", "f.csv", fixture(t, "fuelly_us.csv"), map[string]any{"source": "fuelly", "vehicle_id": veh}); st != 201 {
		t.Fatalf("commit %d %s", st, b)
	}
	var fuel struct {
		Logs []struct {
			ID       int64  `json:"id"`
			Odometer *int64 `json:"odometer"`
		} `json:"logs"`
	}
	_, lb := alice.do("GET", fmt.Sprintf("/api/vehicles/%d/fuel", veh), nil)
	json.Unmarshal(lb, &fuel)
	top := fuel.Logs[0].ID // newest first
	for _, l := range fuel.Logs {
		top = max(top, l.ID)
	}
	if st, _ := alice.do("DELETE", fmt.Sprintf("/api/fuel/%d", top), nil); st != 204 {
		t.Fatalf("delete: %d", st)
	}
	if st, b := alice.do("POST", fmt.Sprintf("/api/vehicles/%d/fuel", veh), map[string]any{
		"filled_at": 1717243200, "odometer": 47000, "volume": 10.0, "price_per_unit": 3.5, "is_full": true}); st != 201 {
		t.Fatalf("manual: %d %s", st, b)
	}
	var list struct {
		Imports []struct {
			ID        int64 `json:"id"`
			Remaining int64 `json:"remaining"`
		} `json:"imports"`
	}
	_, ib := alice.do("GET", "/api/imports", nil)
	json.Unmarshal(ib, &list)
	if list.Imports[0].Remaining != 4 {
		t.Fatalf("remaining %d", list.Imports[0].Remaining)
	}
	alice.do("DELETE", fmt.Sprintf("/api/imports/%d", list.Imports[0].ID), nil)
	_, lb = alice.do("GET", fmt.Sprintf("/api/vehicles/%d/fuel", veh), nil)
	json.Unmarshal(lb, &fuel)
	if len(fuel.Logs) != 1 || *fuel.Logs[0].Odometer != 47000 {
		t.Fatalf("manual fill-up lost: %s", lb)
	}
	if fuel.Logs[0].ID != top {
		t.Logf("rowid %d was not reused (expected %d); the trigger path wasn't exercised", fuel.Logs[0].ID, top)
	}
}

func TestImportServiceTypeFloodRefused(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Ford", "model": "F-150", "odometer_unit": "mi"})
	var sb strings.Builder
	sb.WriteString("Date,Odometer,Description,Cost,Notes,Tags\n")
	for i := 0; i <= maxNewServiceTypes; i++ {
		fmt.Fprintf(&sb, "1/1/2024,%d,Thing %d,1,,\n", 1000+i, i)
	}
	st, b := alice.importReq("/api/import/preview", "ServiceRecords.csv", []byte(sb.String()), map[string]any{"source": "lubelogger", "vehicle_id": veh})
	if st != 422 || !strings.Contains(string(b), "new service types") {
		t.Fatalf("%d %s", st, b)
	}
}

// Services imported first, then an upgrades export whose name doesn't say what
// it is: it must ask, never become services, and never be blocked as a
// duplicate of service records.
func TestImportUpgradesAfterServices(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Ford", "model": "Explorer", "odometer_unit": "mi"})
	const head = "Date,Description,Cost,Notes,Odometer,Tags\r\n"
	row := "7/13/2026,Pushbar,$180.00,Westin,0,\r\n"
	services := []byte(head + "9/19/2026,Transmission Service,$60.00,,137051,\r\n" + row)
	upgrades := []byte(head + row)
	opts := func(file, kind string) map[string]any {
		o := map[string]any{"source": "lubelogger", "vehicle_id": veh}
		if kind != "" {
			o["file_kinds"] = map[string]string{file: kind}
		}
		return o
	}
	if st, b := alice.importReq("/api/import/commit", "aaaa.csv", services, opts("aaaa.csv", "service")); st != 201 {
		t.Fatalf("services %d %s", st, b)
	}
	st, b := alice.importReq("/api/import/preview", "bbbb.csv", upgrades, opts("bbbb.csv", ""))
	if st != 200 || !strings.Contains(string(b), `"kind":"unknown"`) || !strings.Contains(string(b), `"rows":[]`) {
		t.Fatalf("preview %d %s", st, b)
	}
	if st, b := alice.importReq("/api/import/commit", "bbbb.csv", upgrades, opts("bbbb.csv", "")); st != 422 || !strings.Contains(string(b), "choose what") {
		t.Fatalf("commit without choice %d %s", st, b)
	}
	_, b = alice.importReq("/api/import/preview", "bbbb.csv", upgrades, opts("bbbb.csv", "upgrade"))
	if p := decodePreview(t, b); p.Counts.Upgrades != 1 || p.Counts.Duplicates != 0 {
		t.Fatalf("upgrade preview %+v", p.Counts)
	}
	_, before := alice.do("GET", "/api/service-types", nil)
	if st, b := alice.importReq("/api/import/commit", "bbbb.csv", upgrades, opts("bbbb.csv", "upgrade")); st != 201 {
		t.Fatalf("upgrades %d %s", st, b)
	}
	_, after := alice.do("GET", "/api/service-types", nil)
	if string(before) != string(after) {
		t.Fatalf("upgrade import changed service types: %s", after)
	}
}

func TestServiceTypeDeleteAndUndoCleanup(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	bob := h.user("bob", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Ford", "model": "Explorer", "odometer_unit": "mi"})
	types := func() map[string]int64 {
		_, b := alice.do("GET", "/api/service-types", nil)
		var list []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(b, &list); err != nil {
			t.Fatalf("%v %s", err, b)
		}
		m := map[string]int64{}
		for _, x := range list {
			m[x.Name] = x.ID
		}
		return m
	}
	data := []byte("Date,Description,Cost,Notes,Odometer,Tags\n1/2/2024,Pushbar,1,,0,\n1/3/2024,Sunshade,1,,0,\n1/4/2024,Battery,1,,0,\n")
	opts := map[string]any{"source": "lubelogger", "vehicle_id": veh, "file_kinds": map[string]string{"services.csv": "service"}}
	st, b := alice.importReq("/api/import/commit", "services.csv", data, opts)
	if st != 201 {
		t.Fatalf("commit %d %s", st, b)
	}
	var res struct {
		Batch struct{ ID int64 } `json:"batch"`
	}
	json.Unmarshal(b, &res)

	id := types()["Pushbar"]
	path := fmt.Sprintf("/api/service-types/%d", id)
	if st, _ := alice.do("DELETE", path, nil); st != 409 {
		t.Fatalf("delete in-use type: %d", st)
	}
	if st, _ := bob.do("DELETE", path, nil); st != 404 {
		t.Fatalf("bob delete: %d", st)
	}

	if st, b := alice.do("DELETE", fmt.Sprintf("/api/imports/%d", res.Batch.ID), nil); st != 200 {
		t.Fatalf("undo %d %s", st, b)
	}
	got := types()
	if got["Pushbar"] != 0 || got["Sunshade"] != 0 || got["Battery"] == 0 {
		t.Fatalf("types after undo: %v", got)
	}

	// An unused type can be deleted by hand.
	own := alice.mustID("POST", "/api/service-types", map[string]any{"name": "Detailing"})
	if st, _ := alice.do("DELETE", fmt.Sprintf("/api/service-types/%d", own), nil); st != 204 {
		t.Fatalf("delete unused: %d", st)
	}
}
