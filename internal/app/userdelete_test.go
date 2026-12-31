package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"testing"
)

// deleteFixture is a user with every kind of data, sharing a car both ways
// with someone who stays.
type deleteFixture struct {
	h                  *harness
	admin, alice, carl *client
	aliceID, carlCar   int64
	carlSvc            int64
}

func newDeleteFixture(t *testing.T) *deleteFixture {
	t.Helper()
	h := newHarness(t)
	fx := &deleteFixture{h: h, admin: h.user("admin", RoleAdmin), alice: h.user("alice", RoleUser), carl: h.user("carl", RoleUser)}
	fx.aliceID = h.userID("alice")
	alice, carl := fx.alice, fx.carl
	car := func(c *client) int64 {
		return c.mustID("POST", "/api/vehicles", map[string]any{"make": "Saab", "model": "900", "odometer_unit": "mi"})
	}
	aCar := car(alice)
	fx.carlCar = car(carl)

	custom := alice.mustID("POST", "/api/service-types", map[string]any{"name": "Mine"})
	v := func(path string, car int64) string { return fmt.Sprintf("/api/vehicles/%d/%s", car, path) }
	mustNested(t, alice, "POST", v("fuel", aCar), fuelBody(1000), "log")
	for _, typ := range []int64{custom, firstServiceType(t, alice, "")} {
		svc := mustNested(t, alice, "POST", v("service", aCar), map[string]any{
			"service_type_id": typ, "service_date": "2026-01-02", "performed_by": "diy", "odometer": 1100}, "record")
		mustUpload(t, alice, aCar, "receipt", map[string]string{"service_record_id": fmt.Sprint(svc)})
	}
	alice.mustID("POST", v("reminders", aCar), map[string]any{"title": "Oil", "service_type_id": custom, "due_mode": "distance", "due_odometer": 5000})
	upg := alice.mustID("POST", v("upgrades", aCar), map[string]any{"category": "Lighting", "name": "LED bar", "status": "installed"})
	mustUpload(t, alice, aCar, "photo", map[string]string{"upgrade_id": fmt.Sprint(upg)})
	mustUpload(t, alice, aCar, "photo", nil)
	doc := alice.mustID("POST", v("documents", aCar), map[string]any{"doc_type": "registration", "expires_on": "2027-01-01"})
	mustDocFile(t, alice, doc)
	cats := alice.expenses(aCar)
	exp := alice.mustID("POST", v("expenses", aCar), map[string]any{
		"category_id": cats.category(t, "Tolls"), "expense_date": "2026-03-03", "amount_cents": 100})
	mustUpload(t, alice, aCar, "receipt", map[string]string{"expense_id": fmt.Sprint(exp)})
	alice.mustID("POST", v("expense-recurrences", aCar), map[string]any{
		"category_id": cats.category(t, "Insurance"), "amount_cents": 100, "interval_months": 12, "start_date": "2025-01-01"})
	issue := alice.mustID("POST", v("issues", aCar), map[string]any{"title": "Rattle", "noticed_on": "2026-01-03"})
	mustUpload(t, alice, aCar, "photo", map[string]string{"issue_id": fmt.Sprint(issue)})
	svc := mustNested(t, alice, "POST", v("service", aCar), map[string]any{"service_type_id": custom, "service_date": "2026-01-04",
		"performed_by": "diy", "odometer": 1200, "fixes_issue_ids": []int64{issue}}, "record")
	st, b := alice.do("POST", v("tire-sets", aCar), map[string]any{"date": "2026-01-04", "odometer": 1200, "service": map[string]any{"mode": "existing", "id": svc},
		"tires":      []any{map[string]any{"brand": "Corvane", "size": "205/55R16", "position": "front_left"}},
		"new_wheels": []any{map[string]any{"brand": "Ardent", "upgrade_id": upg}}})
	var tiresNow tiresDTO
	if json.Unmarshal(b, &tiresNow); st != 201 {
		t.Fatalf("tires: %d %s", st, b)
	}
	if st, b := alice.do("POST", v("tread", aCar), map[string]any{"date": "2026-01-04", "odometer": 1200,
		"tires": []any{map[string]any{"tire_id": tiresNow.Sets[0].Tires[0].ID, "depth_um": 7000}}}); st != 201 {
		t.Fatalf("tread: %d %s", st, b)
	}
	if st, b := alice.importReq("/api/import/commit", "fuelly.csv", fixture(t, "fuelly_us.csv"), map[string]any{"source": "fuelly", "vehicle_id": aCar}); st != 201 {
		t.Fatalf("import: %d %s", st, b)
	}

	// Each logs on the other's car.
	grant := func(who string, car int64) {
		fx.admin.setAccess(h.userID(who), map[string]any{"mode": "specific", "grants": []map[string]any{{"vehicle_id": car, "level": "log"}}})
	}
	grant("carl", aCar)
	grant("alice", fx.carlCar)
	mustNested(t, carl, "POST", v("fuel", aCar), fuelBody(2000), "log")
	carlType := firstServiceType(t, carl, "")
	fx.carlSvc = mustNested(t, alice, "POST", v("service", fx.carlCar), map[string]any{
		"service_type_id": carlType, "service_date": "2026-02-02", "performed_by": "shop"}, "record")
	mustUpload(t, alice, fx.carlCar, "receipt", map[string]string{"service_record_id": fmt.Sprint(fx.carlSvc)})

	// Each has a report, with a stored run, covering both cars.
	for _, c := range []*client{alice, carl} {
		id := c.mustID("POST", "/api/reports", monthlyReport(aCar, fx.carlCar))
		if st, b := c.do("POST", fmt.Sprintf("/api/reports/%d/send", id), map[string]any{}); st != 200 {
			t.Fatalf("send report: %d %s", st, b)
		}
	}

	if st, b := fx.admin.do("POST", "/api/admin/step-up", map[string]string{"password": testPassword}); st != 200 && st != 204 {
		t.Fatalf("step up: %d %s", st, b)
	}
	return fx
}

func (fx *deleteFixture) count(t *testing.T, query string, args ...any) (n int) {
	t.Helper()
	if err := fx.h.srv.db.Read.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

var userTables = []string{"vehicles", "fuel_logs", "service_types", "service_records", "upgrades", "attachments",
	"reminders", "documents", "document_files", "import_batches", "expense_categories", "expense_recurrences", "expenses",
	"reports", "report_runs", "tire_sets", "wheels", "issues"}

func (fx *deleteFixture) rows(t *testing.T, userID int64) map[string]int {
	out := map[string]int{}
	for _, table := range userTables {
		out[table] = fx.count(t, "SELECT count(*) FROM "+table+" WHERE user_id = ?", userID)
	}
	return out
}

func (fx *deleteFixture) files(t *testing.T) (n int) {
	t.Helper()
	err := filepath.WalkDir(filepath.Join(fx.h.srv.cfg.DataDir, "uploads"), func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDeleteUserWithEveryKindOfData(t *testing.T) {
	fx := newDeleteFixture(t)
	for table, n := range fx.rows(t, fx.aliceID) {
		if n == 0 {
			t.Errorf("fixture has no %s", table)
		}
	}
	carlID := fx.h.userID("carl")
	carlBefore, filesBefore := fx.rows(t, carlID), fx.files(t)

	if st, b := fx.admin.do("DELETE", fmt.Sprintf("/api/admin/users/%d", fx.aliceID), nil); st != 204 {
		t.Fatalf("delete: %d %s", st, b)
	}
	for table, n := range fx.rows(t, fx.aliceID) {
		if n != 0 {
			t.Errorf("%d rows left in %s", n, table)
		}
	}
	// Alice's report links are gone, and Carl's report no longer covers her car.
	if n := fx.count(t, "SELECT count(*) FROM report_vehicles"); n != 1 {
		t.Errorf("%d report_vehicles rows left, want 1", n)
	}
	// Carl's data, including what Alice logged on Carl's car, is untouched.
	if got := fx.rows(t, carlID); fmt.Sprint(got) != fmt.Sprint(carlBefore) {
		t.Errorf("carl's rows changed: %v, was %v", got, carlBefore)
	}
	if n := fx.count(t, "SELECT count(*) FROM service_records WHERE id = ? AND created_by IS NULL", fx.carlSvc); n != 1 {
		t.Errorf("alice's entry on carl's car was not kept")
	}
	for _, table := range []string{"tires", "tire_fits", "tire_readings"} {
		if n := fx.count(t, "SELECT count(*) FROM "+table); n != 0 {
			t.Errorf("%d rows left in %s", n, table)
		}
	}
	if n := fx.count(t, "SELECT count(*) FROM pragma_foreign_key_check"); n != 0 {
		t.Errorf("%d foreign key violations", n)
	}
	// Alice's files are gone (7 uploads, each with any thumbnail); the
	// receipt on Carl's car stays.
	if after := fx.files(t); after == 0 || after >= filesBefore {
		t.Errorf("files: %d before, %d after", filesBefore, after)
	}
	if left := fx.count(t, "SELECT count(*) FROM attachments"); left != 1 {
		t.Errorf("%d attachments left, want 1", left)
	}
}

// A delete that fails part way keeps every record and file.
func TestDeleteUserFailureKeepsData(t *testing.T) {
	fx := newDeleteFixture(t)
	if _, err := fx.h.srv.db.Write.Exec(`CREATE TRIGGER block_delete BEFORE DELETE ON users BEGIN SELECT RAISE(ABORT, 'blocked'); END`); err != nil {
		t.Fatal(err)
	}
	before, files := fx.rows(t, fx.aliceID), fx.files(t)
	if st, _ := fx.admin.do("DELETE", fmt.Sprintf("/api/admin/users/%d", fx.aliceID), nil); st == 204 {
		t.Fatal("delete succeeded")
	}
	if got := fx.rows(t, fx.aliceID); fmt.Sprint(got) != fmt.Sprint(before) {
		t.Errorf("records lost: %v, was %v", got, before)
	}
	if got := fx.files(t); got != files {
		t.Errorf("files lost: %d, was %d", got, files)
	}
}
