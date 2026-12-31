package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
)

func issueBody(title string, more map[string]any) map[string]any {
	b := map[string]any{"title": title, "noticed_on": "2026-03-01"}
	for k, v := range more {
		b[k] = v
	}
	return b
}

func getIssues(t *testing.T, c *client, path string) []issueDTO {
	t.Helper()
	st, b := c.do("GET", path, nil)
	var l []issueDTO
	if err := json.Unmarshal(b, &l); st != 200 || err != nil {
		t.Fatalf("GET %s: %d %s", path, st, b)
	}
	return l
}

func TestIssues(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice, bob := h.user("alice", RoleUser), h.user("bob", RoleUser)
	mk := func(c *client, model string) int64 {
		return c.mustID("POST", "/api/vehicles", map[string]any{"make": "Mazda", "model": model, "odometer_unit": "mi"})
	}
	car, van, bobCar := mk(alice, "3"), mk(alice, "5"), mk(bob, "6")
	list := fmt.Sprintf("/api/vehicles/%d/issues", car)
	svcType := firstServiceType(t, alice, "")
	service := func(c *client, car, typ int64, date string, fixes ...int64) (int, []byte) {
		return c.do("POST", fmt.Sprintf("/api/vehicles/%d/service", car), map[string]any{"service_type_id": typ, "service_date": date,
			"performed_by": "shop", "cost_cents": 100, "fixes_issue_ids": fixes})
	}
	recordID := func(st int, b []byte) int64 {
		t.Helper()
		var x struct {
			Record serviceDTO `json:"record"`
		}
		if json.Unmarshal(b, &x); st != 201 {
			t.Fatalf("service: %d %s", st, b)
		}
		return x.Record.ID
	}

	// Refused input names the field.
	for field, body := range map[string]map[string]any{
		"title":             {"title": "  ", "noticed_on": "2026-03-01"},
		"noticed_on":        {"title": "Rattle", "noticed_on": "2026-02-30"},
		"priority":          issueBody("Rattle", map[string]any{"priority": "urgent"}),
		"odometer":          issueBody("Rattle", map[string]any{"odometer": -1}),
		"notes":             issueBody("Rattle", map[string]any{"notes": strings.Repeat("x", 4001)}),
		"fixed_on":          issueBody("Rattle", map[string]any{"fixed_on": "2026-02-01"}),
		"service_record_id": issueBody("Rattle", map[string]any{"fixed_on": "2026-03-02", "service_record_id": 999}),
	} {
		if st, b := alice.do("POST", list, body); st != 422 || !strings.Contains(string(b), `"`+field+`"`) {
			t.Errorf("%s: %d %s", field, st, b)
		}
	}
	if st, _ := alice.do("POST", list, issueBody(strings.Repeat("x", 121), nil)); st != 422 {
		t.Errorf("long title: %d", st)
	}

	rattle := alice.mustID("POST", list, issueBody("Rattle", map[string]any{"priority": "low", "odometer": 1200, "notes": "Cold starts"}))
	leak := alice.mustID("POST", list, issueBody("Oil leak", map[string]any{"priority": "high"}))
	late := alice.mustID("POST", list, issueBody("Door ding", map[string]any{"noticed_on": "2026-06-01"}))
	vanIssue := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/issues", van), issueBody("Van horn", nil))
	bobIssue := bob.mustID("POST", fmt.Sprintf("/api/vehicles/%d/issues", bobCar), issueBody("Bob's horn", nil))
	bobSvc := recordID(service(bob, bobCar, firstServiceType(t, bob, ""), "2026-04-01"))
	vanSvc := recordID(service(alice, van, svcType, "2026-04-01"))

	got := getIssues(t, alice, list)
	if len(got) != 3 || got[0].ID != leak || got[1].ID != late || got[2].ID != rattle {
		t.Fatalf("open issues, most urgent first: %+v", got)
	}
	if all := getIssues(t, alice, "/api/issues"); len(all) != 4 {
		t.Errorf("all of alice's: %d", len(all))
	}

	// Links across vehicles and owners are refused, by the API and the database.
	for _, svc := range []int64{bobSvc, vanSvc} {
		if st, b := alice.do("PUT", fmt.Sprintf("/api/issues/%d", rattle), issueBody("Rattle", map[string]any{"fixed_on": "2026-04-01", "service_record_id": svc})); st != 422 {
			t.Errorf("service %d: %d %s", svc, st, b)
		}
		if _, err := h.srv.db.Write.Exec("UPDATE issues SET fixed_on = '2026-04-01', service_record_id = ? WHERE id = ?", svc, rattle); err == nil {
			t.Error("the database took a service of another vehicle")
		}
	}
	for _, id := range []int64{bobIssue, vanIssue, 9999} {
		if st, b := service(alice, car, svcType, "2026-04-01", id); st != 422 || !strings.Contains(string(b), "fixes_issue_ids") {
			t.Errorf("fixes %d: %d %s", id, st, b)
		}
	}
	if st, _ := service(alice, car, svcType, "2026-04-01", late); st != 422 {
		t.Errorf("fixed before it was noticed: %d", st)
	}
	if n := len(getService(t, alice, car)); n != 0 {
		t.Fatalf("%d refused services were saved", n)
	}

	// A service closes what it fixed.
	svc := recordID(service(alice, car, svcType, "2026-04-01", leak, rattle))
	got = getIssues(t, alice, list)
	if got[0].ID != late || got[1].FixedOn == nil || *got[1].FixedOn != "2026-04-01" || got[1].ServiceRecordID == nil ||
		*got[1].ServiceRecordID != svc || got[1].ServiceName == "" || got[1].ServiceDate != "2026-04-01" {
		t.Fatalf("after the service: %+v", got)
	}
	if st, b := service(alice, car, svcType, "2026-04-02", leak); st != 422 {
		t.Errorf("fixed twice: %d %s", st, b)
	}

	// Deleting the service keeps the issue fixed, and it can be opened again.
	if st, _ := alice.do("DELETE", fmt.Sprintf("/api/service/%d", svc), nil); st != 204 {
		t.Fatal(st)
	}
	i := slices.IndexFunc(getIssues(t, alice, list), func(x issueDTO) bool { return x.ID == leak })
	if x := getIssues(t, alice, list)[i]; x.FixedOn == nil || x.ServiceRecordID != nil {
		t.Errorf("after deleting the service: %+v", x)
	}
	st, b := alice.do("PUT", fmt.Sprintf("/api/issues/%d", leak), issueBody("Oil leak, again", nil))
	var back issueDTO
	if json.Unmarshal(b, &back); st != 200 || back.FixedOn != nil || back.Title != "Oil leak, again" || back.Priority != "normal" {
		t.Errorf("reopen: %d %s", st, b)
	}

	// Photos: linked to one issue on the same vehicle, gone with it.
	files := func() int {
		m, _ := filepath.Glob(filepath.Join(h.srv.cfg.UploadsDir(), "*", "*"))
		return len(m)
	}
	up := func(fields map[string]string) (int, []byte) {
		return alice.uploadForm(fmt.Sprintf("/api/vehicles/%d/attachments", car), "photo", "x.png", pngBytes(t), fields)
	}
	photo := mustUpload(t, alice, car, "photo", map[string]string{"issue_id": fmt.Sprint(leak)})
	for _, id := range []int64{bobIssue, vanIssue, 9999} {
		if st, b := up(map[string]string{"issue_id": fmt.Sprint(id)}); st != 404 {
			t.Errorf("photo on issue %d: %d %s", id, st, b)
		}
	}
	other := recordID(service(alice, car, svcType, "2026-04-03"))
	if st, _ := up(map[string]string{"issue_id": fmt.Sprint(leak), "service_record_id": fmt.Sprint(other)}); st != 400 {
		t.Errorf("two parents: %d", st)
	}
	for _, q := range []string{"UPDATE attachments SET is_cover = 1", fmt.Sprintf("UPDATE attachments SET service_record_id = %d", other),
		fmt.Sprintf("UPDATE attachments SET issue_id = %d", vanIssue)} {
		if _, err := h.srv.db.Write.Exec(q+" WHERE id = ?", photo); err == nil {
			t.Errorf("the database took: %s", q)
		}
	}
	if st, _ := alice.do("POST", fmt.Sprintf("/api/attachments/%d/cover", photo), nil); st != 400 {
		t.Errorf("cover: %d", st)
	}
	if st, _ := alice.do("PUT", fmt.Sprintf("/api/attachments/%d/cover", photo), nil); st == 204 {
		t.Errorf("cover: %d", st)
	}
	_, b = alice.do("GET", fmt.Sprintf("/api/vehicles/%d/attachments?issue_id=%d", car, leak), nil)
	var atts []attachmentDTO
	if json.Unmarshal(b, &atts); len(atts) != 1 || atts[0].IssueID == nil || *atts[0].IssueID != leak {
		t.Fatalf("photos of the issue: %s", b)
	}
	// Another user's issue id lists nothing.
	if _, b = bob.do("GET", fmt.Sprintf("/api/vehicles/%d/attachments?issue_id=%d", bobCar, leak), nil); strings.TrimSpace(string(b)) != "[]" {
		t.Errorf("bob sees %s", b)
	}
	if files() == 0 {
		t.Fatal("no file stored")
	}
	if st, _ := bob.do("DELETE", fmt.Sprintf("/api/issues/%d", leak), nil); st != 404 {
		t.Errorf("bob deletes: %d", st)
	}
	if st, _ := alice.do("DELETE", fmt.Sprintf("/api/issues/%d", leak), nil); st != 204 || files() != 0 {
		t.Errorf("delete: %d, %d files left", st, files())
	}

	// Export and search.
	alice.mustID("POST", list, issueBody("=HYPERLINK(1)", nil))
	if _, b = alice.do("GET", "/api/export/issues", nil); !strings.Contains(string(b), "'=HYPERLINK(1)") || !strings.Contains(string(b), "Door ding") ||
		strings.Contains(string(b), "Bob") {
		t.Errorf("export: %s", b)
	}
	if _, b = alice.do("GET", "/api/search?q=ding", nil); !strings.Contains(string(b), `"type":"issue"`) {
		t.Errorf("search: %s", b)
	}
	if _, b = alice.do("GET", "/api/search?q=horn", nil); strings.Contains(string(b), "Bob") {
		t.Errorf("search shows Bob's: %s", b)
	}

	// Limit per vehicle.
	for range maxVehicleIssues - 3 {
		if _, err := h.srv.db.W.CreateIssue(t.Context(), store.CreateIssueParams{UserID: h.userID("alice"), VehicleID: car, Title: "x", Priority: "low", NoticedOn: "2026-01-01"}); err != nil {
			t.Fatal(err)
		}
	}
	if st, _ := alice.do("POST", list, issueBody("One more", nil)); st != 400 {
		t.Errorf("over the limit: %d", st)
	}
	var n int
	if err := h.srv.db.Read.QueryRow("SELECT count(*) FROM auth_events WHERE event LIKE 'issue.%'").Scan(&n); err != nil || n != 8 {
		t.Errorf("audit entries: %d %v", n, err)
	}
	// The vehicle can still be deleted.
	if st, b := alice.do("DELETE", fmt.Sprintf("/api/vehicles/%d", car), nil); st != 204 {
		t.Errorf("delete vehicle: %d %s", st, b)
	}
}

func getService(t *testing.T, c *client, car int64) []serviceDTO {
	t.Helper()
	return tireCar{t, c, car}.services()
}

// A log user may close only the issues they noted.
func TestIssuesSharedFixes(t *testing.T) {
	fx := newShareFixture(t)
	list := fmt.Sprintf("/api/vehicles/%d/issues", fx.carA)
	own := fx.c["owner"].mustID("POST", list, issueBody("Owner's", nil))
	mine := fx.c["logger"].mustID("POST", list, issueBody("Logger's", nil))
	try := func(id int64) int {
		st, _ := fx.c["logger"].do("POST", fmt.Sprintf("/api/vehicles/%d/service", fx.carA), map[string]any{"service_type_id": fx.ownerType,
			"service_date": "2026-05-01", "performed_by": "shop", "fixes_issue_ids": []int64{id}})
		return st
	}
	if st := try(own); st != 422 {
		t.Errorf("closing the owner's issue: %d", st)
	}
	if st := try(mine); st != 201 {
		t.Errorf("closing their own: %d", st)
	}
	for _, x := range getIssues(t, fx.c["owner"], list) {
		if (x.ID == mine) != (x.FixedOn != nil) {
			t.Errorf("%s: fixed %v", x.Title, x.FixedOn)
		}
	}
}

func TestMileageLine(t *testing.T) {
	odo := func(n int64) *int64 { return &n }
	bought, at := "2025-01-01", int64(10)
	owner := vehicleAccess{Vehicle: store.Vehicle{UserID: 1, PurchaseDate: &bought, PurchaseOdometer: &at}, Level: levelOwner, Caller: 1}
	logged := []timelineEntry{{Date: "2026-05-01", Odometer: odo(500)}, {Date: "2026-04-01", Odometer: odo(9000)}, // a typing mistake
		{Date: "2026-03-01", Odometer: odo(300)}, {Date: "2026-03-01", Odometer: odo(310)}, {Date: "2026-02-01"}, {Date: "2026-01-01", Odometer: odo(100)}}
	rest := []timelinePoint{{"2026-01-01", 100}, {"2026-03-01", 310}, {"2026-05-01", 500}}
	if got := mileage(owner, logged); !slices.Equal(got, append([]timelinePoint{{bought, at}}, rest...)) {
		t.Errorf("owner: %v", got)
	}
	shared := owner
	shared.Level, shared.Caller = levelView, 2
	if got := mileage(shared, logged); !slices.Equal(got, rest) {
		t.Errorf("a viewer must not see the purchase: %v", got)
	}
	if got := mileage(shared, nil); got == nil || len(got) != 0 {
		t.Errorf("empty: %v", got)
	}
}

func timelineOf(t *testing.T, c *client, car int64, query string) timelineDTO {
	t.Helper()
	st, b := c.do("GET", fmt.Sprintf("/api/vehicles/%d/timeline%s", car, query), nil)
	var d timelineDTO
	if err := json.Unmarshal(b, &d); st != http.StatusOK || err != nil {
		t.Fatalf("timeline%s: %d %s", query, st, b)
	}
	return d
}

func words(d timelineDTO) []string {
	out := []string{}
	for _, e := range d.Entries {
		s := e.Date + " " + e.Type
		if e.Kind != "" {
			s += "/" + e.Kind
		}
		if e.Type != "fuel" && e.Title != "" {
			s += " " + e.Title
		}
		for _, n := range e.Notes {
			s += " +" + n.Type + "/" + n.Kind
		}
		out = append(out, s)
	}
	return out
}

func TestTimeline(t *testing.T) {
	fx := newShareFixture(t)
	owner, viewer := fx.c["owner"], fx.c["viewer"]
	car := owner.mustID("POST", "/api/vehicles", map[string]any{"make": "Mazda", "model": "Timeline", "odometer_unit": "mi"})
	v := func(path string) string { return fmt.Sprintf("/api/vehicles/%d/%s", car, path) }
	fx.c["admin"].setAccess(fx.h.userID("viewer"), map[string]any{"mode": "specific", "grants": []map[string]any{{"vehicle_id": car, "level": "view"}}})
	if got := timelineOf(t, owner, car, ""); got.Total != 0 || got.Entries == nil || len(got.Types) != 6 {
		t.Fatalf("empty: %+v", got)
	}

	fuel := func(day string, odo int) {
		d, err := time.Parse(time.DateOnly, day)
		if err != nil {
			t.Fatal(err)
		}
		at := d.Unix() + 12*3600
		if st, b := owner.do("POST", v("fuel"), map[string]any{"filled_at": at, "odometer": odo, "volume": f(10), "price_per_unit": f(3),
			"volume_unit": "gal_us", "is_full": true}); st != 201 {
			t.Fatalf("%d %s", st, b)
		}
	}
	fuel("2026-01-05", 1000)
	fuel("2026-02-05", 1300)
	cats := owner.expenses(car)
	for _, c := range []string{"Tolls", "Insurance"} {
		owner.mustID("POST", v("expenses"), map[string]any{"category_id": cats.category(t, c), "expense_date": "2026-01-20", "amount_cents": 250})
	}
	owner.mustID("POST", v("upgrades"), map[string]any{"category": "Lighting", "name": "LED bar", "status": "removed",
		"install_date": "2026-01-10", "removed_date": "2026-03-10", "cost_cents": 5000})
	owner.mustID("POST", v("upgrades"), map[string]any{"category": "Lighting", "name": "Wish", "status": "planned", "install_date": "2026-01-11"})
	leak := owner.mustID("POST", v("issues"), issueBody("Leak", map[string]any{"noticed_on": "2026-01-15"}))
	owner.mustID("POST", v("issues"), issueBody("Squeak", map[string]any{"noticed_on": "2026-01-16", "fixed_on": "2026-01-18"}))
	svc := mustNested(t, owner, "POST", v("service"), map[string]any{"service_type_id": fx.ownerType, "service_date": "2026-02-01",
		"performed_by": "diy", "cost_cents": 900, "odometer": 1250, "fixes_issue_ids": []int64{leak}}, "record")
	if st, b := owner.do("POST", v("tire-sets"), map[string]any{"name": "Summer", "date": "2026-02-01", "odometer": 1250, "service": map[string]any{"mode": "existing", "id": svc},
		"tires": []any{map[string]any{"brand": "Corvane", "size": "205/55R16", "position": "front_left"}}}); st != 201 {
		t.Fatalf("tires: %d %s", st, b)
	}

	all := timelineOf(t, owner, car, "")
	name := getService(t, owner, car)[0].TypeName
	want := []string{"2026-03-10 upgrades/removed LED bar", "2026-02-05 fuel", "2026-02-01 service " + name + " +tires/fitted +issues/fixed",
		"2026-01-20 expenses Insurance", "2026-01-20 expenses Tolls", "2026-01-18 issues/fixed Squeak", "2026-01-16 issues/noticed Squeak",
		"2026-01-15 issues/noticed Leak", "2026-01-10 upgrades/installed LED bar", "2026-01-05 fuel"}
	if got := words(all); !slices.Equal(got, want) || all.Total != len(want) {
		t.Fatalf("got  %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
	if e := all.Entries[1]; e.Economy == nil || *e.Economy < 29.9 || *e.Economy > 30.1 {
		t.Errorf("economy: %v", e.Economy)
	}

	// The chart comes with the first page. Its markers point into the list, and
	// a service that changed tires is marked as that.
	marks := func(d timelineDTO) string {
		out := []string{}
		for _, m := range d.Chart.Markers {
			out = append(out, fmt.Sprintf("%d %s %s", m.Index, m.Mark, m.Kind))
		}
		return strings.Join(out, ", ")
	}
	if got := marks(all); got != "0 upgrades removed, 2 tires , 6 issues noticed, 7 issues noticed, 8 upgrades installed" {
		t.Errorf("markers: %s", got)
	}
	line := []timelinePoint{{"2026-01-05", 1000}, {"2026-02-01", 1250}, {"2026-02-05", 1300}}
	if !slices.Equal(all.Chart.Mileage, line) {
		t.Errorf("mileage: %v", all.Chart.Mileage)
	}
	if d := timelineOf(t, owner, car, "?types=issues"); marks(d) != "2 issues noticed, 3 issues noticed" || len(d.Chart.Mileage) != 3 {
		t.Errorf("filtered chart: %s %v", marks(d), d.Chart.Mileage)
	}
	if d := timelineOf(t, owner, car, "?offset=3"); d.Chart != nil {
		t.Error("the chart is on the first page only")
	}

	// Without services, tire changes and fixes stand on their own.
	if got := words(timelineOf(t, owner, car, "?types=tires,issues")); !slices.Equal(got, []string{"2026-02-01 tires/fitted",
		"2026-02-01 issues/fixed Leak", "2026-01-18 issues/fixed Squeak", "2026-01-16 issues/noticed Squeak", "2026-01-15 issues/noticed Leak"}) {
		t.Errorf("tires and issues: %v", got)
	}

	// Pages don't overlap or skip.
	var paged []string
	for o := 0; o < len(want); o += 3 {
		d := timelineOf(t, owner, car, fmt.Sprintf("?limit=3&offset=%d", o))
		if d.Total != len(want) {
			t.Fatal(d.Total)
		}
		paged = append(paged, words(d)...)
	}
	if !slices.Equal(paged, want) {
		t.Errorf("pages: %v", paged)
	}
	if d := timelineOf(t, owner, car, "?offset=500"); len(d.Entries) != 0 {
		t.Errorf("past the end: %v", words(d))
	}

	// Private expenses stay with the owner, their odometer too.
	owner.mustID("POST", v("expenses"), map[string]any{"category_id": cats.category(t, "Insurance"), "expense_date": "2026-01-25", "amount_cents": 1, "odometer": 1200})
	if o, w := timelineOf(t, owner, car, ""), timelineOf(t, viewer, car, ""); len(o.Chart.Mileage) != 4 || !slices.Equal(w.Chart.Mileage, line) {
		t.Errorf("mileage from a private expense: %v %v", o.Chart.Mileage, w.Chart.Mileage)
	}
	if got := strings.Join(words(timelineOf(t, viewer, car, "")), "|"); strings.Contains(got, "Insurance") || !strings.Contains(got, "Tolls") {
		t.Errorf("viewer: %s", got)
	}

	// Hidden features stay out, also inside a service and when asked for.
	for _, n := range []string{"tires", "issues", "expenses", "upgrades"} {
		if st, _ := fx.c["admin"].do("PUT", "/api/admin/settings/features", map[string]any{"name": n, "shown": false}); st != 200 {
			t.Fatal(st)
		}
	}
	d := timelineOf(t, owner, car, "")
	if got := words(d); !slices.Equal(d.Types, []string{"fuel", "service"}) || !slices.Equal(got, []string{"2026-02-05 fuel", "2026-02-01 service " + name, "2026-01-05 fuel"}) {
		t.Errorf("hidden: %v %v", d.Types, got)
	}
	if d := timelineOf(t, owner, car, "?types=tires,issues,upgrades"); d.Total != 0 {
		t.Errorf("hidden but asked for: %v", words(d))
	}
	for _, q := range []string{"?types=secrets", "?types=fuel,", "?limit=0", "?limit=201", "?limit=x", "?offset=-1", "?offset=99999999999999999999"} {
		if st, _ := owner.do("GET", v("timeline")+q, nil); st != 400 {
			t.Errorf("%s: %d", q, st)
		}
	}
}
