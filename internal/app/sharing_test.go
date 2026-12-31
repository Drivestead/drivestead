package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/tires"
)

// Per-vehicle sharing: authorization matrix and behaviour tests.

// actors, in the order every matrix row is exercised.
var shareActors = []string{"owner", "logger", "viewer", "stranger", "revoked", "admin", "loggerRO", "loggerRW"}

const skip = -1 // the row does not run this actor (e.g. owner deleting shared data mid-matrix)

type shareFixture struct {
	h                                              *harness
	c                                              map[string]*client
	ids                                            map[string]int64 // user IDs
	carA, carB                                     int64            // carA is shared, carB is not
	ownerFuel, loggerFuel, ownerSvc, loggerSvc     int64
	upg, rem, photo, ownerReceipt, loggerReceipt   int64
	ownerType, loggerOwnType                       int64
	carBFuel, carBSvc, carBUpg, carBRem, carBPhoto int64
	doc, docFile, carBDoc, carBDocFile             int64
}

func (h *harness) userID(name string) int64 {
	h.t.Helper()
	u, err := h.srv.db.R.GetUserByUsername(context.Background(), name)
	if err != nil {
		h.t.Fatal(err)
	}
	return u.ID
}

func (c *client) uploadForm(path, kind, filename string, data []byte, fields map[string]string) (int, []byte) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	mw.WriteField("kind", kind)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	fw, _ := mw.CreateFormFile("file", filename)
	fw.Write(data)
	mw.Close()
	return c.req("POST", path, nil, func(r *http.Request) {
		r.Body = ioNopCloser(bytes.NewReader(body.Bytes()))
		r.ContentLength = int64(body.Len())
		r.Header.Set("Content-Type", mw.FormDataContentType())
	})
}

func (c *client) setAccess(userID int64, body map[string]any) {
	c.h.t.Helper()
	if st, b := c.do("PUT", fmt.Sprintf("/api/admin/users/%d/vehicle-access", userID), body); st != 200 {
		c.h.t.Fatalf("set access: %d %s", st, b)
	}
}

func firstServiceType(t *testing.T, c *client, query string) int64 {
	t.Helper()
	var types []struct {
		ID int64 `json:"id"`
	}
	_, b := c.do("GET", "/api/service-types"+query, nil)
	json.Unmarshal(b, &types)
	if len(types) == 0 {
		t.Fatalf("no service types: %s", b)
	}
	return types[0].ID
}

func fuelBody(odo int) map[string]any {
	return map[string]any{"filled_at": 1_760_000_000 + odo, "odometer": odo, "volume": f(10), "price_per_unit": f(3.5),
		"volume_unit": "gal_us", "is_full": true}
}

// confirmed marks a fill-up body as having its odometer warnings accepted,
// for tests that use made-up readings.
func confirmed(m map[string]any) map[string]any {
	m["confirm_odometer"] = true
	return m
}

func newShareFixture(t *testing.T) *shareFixture {
	h := newHarness(t)
	fx := &shareFixture{h: h, c: map[string]*client{}, ids: map[string]int64{}}
	fx.c["admin"] = h.user("admin", RoleAdmin)
	for _, n := range []string{"owner", "logger", "viewer", "stranger", "revoked"} {
		fx.c[n] = h.user(n, RoleUser)
		fx.ids[n] = h.userID(n)
	}
	owner, admin := fx.c["owner"], fx.c["admin"]

	fx.carA = owner.mustID("POST", "/api/vehicles", map[string]any{"make": "Honda", "model": "SharedCivic", "odometer_unit": "mi",
		"purchase_price_cents": 1234567, "purchase_date": "2020-01-02", "vin": "SHAREDVIN1"})
	fx.carB = owner.mustID("POST", "/api/vehicles", map[string]any{"make": "SecretMake", "model": "PrivateCar", "odometer_unit": "mi"})

	fx.ownerType = firstServiceType(t, owner, "")
	fx.loggerOwnType = firstServiceType(t, fx.c["logger"], "")

	fx.ownerFuel = mustNested(t, owner, "POST", fmt.Sprintf("/api/vehicles/%d/fuel", fx.carA), fuelBody(1000), "log")
	fx.ownerSvc = mustNested(t, owner, "POST", fmt.Sprintf("/api/vehicles/%d/service", fx.carA), map[string]any{
		"service_type_id": fx.ownerType, "service_date": "2026-01-02", "performed_by": "diy", "cost_cents": 1000}, "record")
	fx.upg = owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/upgrades", fx.carA), map[string]any{"category": "Lighting", "name": "LED bar", "status": "planned"})
	fx.rem = owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", fx.carA), map[string]any{"title": "Oil", "due_mode": "distance", "due_odometer": 5000, "interval_distance": 5000})
	fx.photo = mustUpload(t, owner, fx.carA, "photo", nil)
	fx.ownerReceipt = mustUpload(t, owner, fx.carA, "receipt", map[string]string{"service_record_id": fmt.Sprint(fx.ownerSvc)})

	// Car B: never shared. Every value carries "Secret" so leaks are easy to spot.
	fx.carBFuel = mustNested(t, owner, "POST", fmt.Sprintf("/api/vehicles/%d/fuel", fx.carB), map[string]any{
		"filled_at": 1_760_000_000, "odometer": 500, "volume": f(10), "price_per_unit": f(3.5), "volume_unit": "gal_us", "is_full": true, "station": "SecretStation"}, "log")
	fx.carBSvc = mustNested(t, owner, "POST", fmt.Sprintf("/api/vehicles/%d/service", fx.carB), map[string]any{
		"service_type_id": fx.ownerType, "service_date": "2026-01-03", "performed_by": "shop", "shop_name": "SecretShop"}, "record")
	fx.carBUpg = owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/upgrades", fx.carB), map[string]any{"category": "Secret", "name": "SecretUpgrade", "status": "installed"})
	fx.carBRem = owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", fx.carB), map[string]any{"title": "SecretReminder", "due_mode": "distance", "due_odometer": 100})
	fx.carBPhoto = mustUpload(t, owner, fx.carB, "photo", nil)

	fx.doc = owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/documents", fx.carA), map[string]any{"doc_type": "insurance", "number": "POL-A"})
	fx.docFile = mustDocFile(t, owner, fx.doc)
	fx.carBDoc = owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/documents", fx.carB), map[string]any{"doc_type": "registration", "number": "SecretRegNumber"})
	fx.carBDocFile = mustDocFile(t, owner, fx.carBDoc)

	// Grants: logger can log on car A, viewer can view car A, revoked had
	// log access to car A and lost it again.
	admin.setAccess(fx.ids["logger"], map[string]any{"mode": "specific", "grants": []map[string]any{{"vehicle_id": fx.carA, "level": "log"}}})
	admin.setAccess(fx.ids["viewer"], map[string]any{"mode": "specific", "grants": []map[string]any{{"vehicle_id": fx.carA, "level": "view"}}})
	admin.setAccess(fx.ids["revoked"], map[string]any{"mode": "specific", "grants": []map[string]any{{"vehicle_id": fx.carA, "level": "log"}}})
	if st, _ := fx.c["revoked"].do("GET", fmt.Sprintf("/api/vehicles/%d", fx.carA), nil); st != 200 {
		t.Fatalf("revoked user had no access before revocation: %d", st)
	}
	admin.setAccess(fx.ids["revoked"], map[string]any{"mode": "own"})

	logger := fx.c["logger"]
	fx.loggerFuel = mustNested(t, logger, "POST", fmt.Sprintf("/api/vehicles/%d/fuel", fx.carA), fuelBody(1300), "log")
	fx.loggerSvc = mustNested(t, logger, "POST", fmt.Sprintf("/api/vehicles/%d/service", fx.carA), map[string]any{
		"service_type_id": fx.ownerType, "service_date": "2026-02-02", "performed_by": "shop", "cost_cents": 5000}, "record")
	fx.loggerReceipt = mustUpload(t, logger, fx.carA, "receipt", map[string]string{"service_record_id": fmt.Sprint(fx.loggerSvc)})

	// API keys acting as the logger. The matrix sends a few hundred API
	// requests from one IP, so lift the per-IP API rate limit for this test.
	h.srv.apiLimiter = auth.NewRateLimiter(1_000_000, 1_000_000)
	if st, _ := admin.do("PUT", "/api/admin/settings/api", map[string]bool{"enabled": true}); st != 200 {
		t.Fatal("enable API")
	}
	for name, scope := range map[string]string{"loggerRO": "read", "loggerRW": "write"} {
		st, b := admin.do("POST", "/api/admin/api-keys", map[string]any{"name": name, "scope": scope, "user_id": fx.ids["logger"], "expires_in_days": 30})
		if st != 201 {
			t.Fatalf("api key: %d %s", st, b)
		}
		var k struct {
			Key string `json:"key"`
		}
		json.Unmarshal(b, &k)
		fx.c[name] = &client{h: h, bearer: k.Key}
	}
	return fx
}

func mustNested(t *testing.T, c *client, method, path string, body any, key string) int64 {
	t.Helper()
	st, b := c.do(method, path, body)
	if st != 201 && st != 200 {
		t.Fatalf("%s %s: %d %s", method, path, st, b)
	}
	var out map[string]json.RawMessage
	json.Unmarshal(b, &out)
	var rec struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(out[key], &rec)
	if rec.ID == 0 {
		t.Fatalf("no id in %s", b)
	}
	return rec.ID
}

func mustDocFile(t *testing.T, c *client, doc int64) int64 {
	t.Helper()
	st, b := c.uploadFile(fmt.Sprintf("/api/documents/%d/files", doc), "card.png", pngBytes(t))
	if st != 201 {
		t.Fatalf("document upload: %d %s", st, b)
	}
	var f struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(b, &f)
	return f.ID
}

func mustUpload(t *testing.T, c *client, vehicle int64, kind string, fields map[string]string) int64 {
	t.Helper()
	st, b := c.uploadForm(fmt.Sprintf("/api/vehicles/%d/attachments", vehicle), kind, "x.png", pngBytes(t), fields)
	if st != 201 {
		t.Fatalf("upload: %d %s", st, b)
	}
	var a struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(b, &a)
	return a.ID
}

type matrixRow struct {
	method, pattern string // pattern as registered in routes.go
	path            string
	body            func(actor string, i int) any
	upload          map[string]string // multipart fields; kind defaults to receipt
	want            map[string]int
}

// st builds an expectation map from statuses in shareActors order.
func st(owner, logger, viewer, stranger, revoked, admin, ro, rw int) map[string]int {
	return map[string]int{"owner": owner, "logger": logger, "viewer": viewer, "stranger": stranger,
		"revoked": revoked, "admin": admin, "loggerRO": ro, "loggerRW": rw}
}

func static(v any) func(string, int) any { return func(string, int) any { return v } }

// TestVehicleSharingMatrix runs every vehicle-scoped data route as every
// kind of caller. 404 = the vehicle doesn't exist for them; 403 = they can
// see it but not do this (or a read-only API key tried to write).
func TestVehicleSharingMatrix(t *testing.T) {
	fx := newShareFixture(t)
	A, B := fx.carA, fx.carB
	p := func(format string, a ...any) string { return fmt.Sprintf(format, a...) }
	fuelUpd := static(fuelBody(1300))
	svcBody := func(string, int) any {
		return map[string]any{"service_type_id": fx.ownerType, "service_date": "2026-02-02", "performed_by": "shop", "cost_cents": 5000}
	}
	remBody := static(map[string]any{"title": "Oil", "due_mode": "distance", "due_odometer": 5000, "interval_distance": 5000})
	upgBody := static(map[string]any{"category": "Lighting", "name": "LED bar", "status": "planned"})
	vehBody := static(map[string]any{"make": "Honda", "model": "SharedCivic", "odometer_unit": "mi", "purchase_price_cents": 1234567, "purchase_date": "2020-01-02", "vin": "SHAREDVIN1"})
	docBody := static(map[string]any{"doc_type": "insurance", "number": "POL-A"})
	newFuel := func(_ string, i int) any { return fuelBody(2000 + i*100) }

	cats := fx.c["owner"].expenses(A)
	tollCat, insCat := cats.category(t, "Tolls"), cats.category(t, "Insurance")
	expBody := func(cat int64) map[string]any {
		return map[string]any{"category_id": cat, "expense_date": "2026-03-03", "amount_cents": 250}
	}
	expPath := p("/api/vehicles/%d/expenses", A)
	ownerToll := fx.c["owner"].mustID("POST", expPath, expBody(tollCat))
	ownerIns := fx.c["owner"].mustID("POST", expPath, expBody(insCat))
	loggerToll := fx.c["logger"].mustID("POST", expPath, expBody(tollCat))
	tollBody := static(expBody(tollCat))
	recBody := static(map[string]any{"category_id": tollCat, "amount_cents": 100, "interval_months": 12, "start_date": "2026-01-01"})
	recID := fx.c["owner"].mustID("POST", p("/api/vehicles/%d/expense-recurrences", A), recBody("", 0))

	warBody := func(field string, id int64) func(string, int) any {
		b := map[string]any{"name": "Battery", "end_date": "2030-01-01"}
		if field != "" {
			b[field] = id
		}
		return static(b)
	}
	newWar := func(car int64, field string, id int64) int64 {
		return fx.c["owner"].mustID("POST", p("/api/vehicles/%d/warranties", car), warBody(field, id)("", 0))
	}
	warLogger := newWar(A, "service_record_id", fx.loggerSvc)
	warOwner := newWar(A, "service_record_id", fx.ownerSvc)
	warB := newWar(B, "", 0)

	// Tires: each caller's own set and wheels, and the owner's, on both cars.
	setBody := static(map[string]any{"name": "Set", "tires": []any{map[string]any{"brand": "Corvane", "size": "205/55R16"}},
		"new_wheels": []any{map[string]any{"brand": "Ardent"}}})
	type madeTires struct{ set, tire, wheel int64 }
	newTires := func(actor string, car int64) madeTires {
		t.Helper()
		st, b := fx.c[actor].do("POST", p("/api/vehicles/%d/tire-sets", car), setBody("", 0))
		var d tiresDTO
		if json.Unmarshal(b, &d); st != 201 {
			t.Fatalf("add tires as %s: %d %s", actor, st, b)
		}
		s := d.Sets[len(d.Sets)-1]
		return madeTires{s.ID, s.Tires[0].ID, d.Wheels[len(d.Wheels)-1].ID}
	}
	tiresO, tiresL, tiresB := newTires("owner", A), newTires("logger", A), newTires("owner", B)
	day := func(odo int) map[string]any { return map[string]any{"date": "2026-05-05", "odometer": odo} }
	treadBody := func(tire int64) func(string, int) any {
		return func(_ string, i int) any {
			b := day(3000 + i)
			b["tires"] = []any{map[string]any{"tire_id": tire, "depth_um": 6000}}
			return b
		}
	}
	fitBody := func(tire int64) func(string, int) any {
		return func(_ string, i int) any {
			b := day(4000 + i)
			b["kind"], b["positions"] = "swap", map[string]any{tires.Positions[i%5]: tire}
			return b
		}
	}
	wheelBody := static(map[string]any{"brand": "Ardent"})

	issueUpd := static(map[string]any{"title": "Rattle", "noticed_on": "2026-02-02"})
	newIssue := func(actor string, car int64) int64 {
		return fx.c[actor].mustID("POST", p("/api/vehicles/%d/issues", car), issueUpd("", 0))
	}
	issueO, issueL, issueB := newIssue("owner", A), newIssue("logger", A), newIssue("owner", B)
	issuePhotoO := mustUpload(t, fx.c["owner"], A, "photo", map[string]string{"issue_id": fmt.Sprint(issueO)})
	issuePhotoB := mustUpload(t, fx.c["owner"], B, "photo", map[string]string{"issue_id": fmt.Sprint(issueB)})

	rows := []matrixRow{
		{"GET", "/api/vehicles/{id}/timeline", p("/api/vehicles/%d/timeline", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/vehicles/{id}/timeline", p("/api/vehicles/%d/timeline", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"GET", "/api/vehicles/{id}/issues", p("/api/vehicles/%d/issues", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/vehicles/{id}/issues", p("/api/vehicles/%d/issues", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"POST", "/api/vehicles/{id}/issues", p("/api/vehicles/%d/issues", A), issueUpd, nil, st(201, 201, 403, 404, 404, 404, 403, 201)},
		{"POST", "/api/vehicles/{id}/issues", p("/api/vehicles/%d/issues", B), issueUpd, nil, st(201, 404, 404, 404, 404, 404, 403, 404)},
		{"PUT", "/api/issues/{id}", p("/api/issues/%d", issueO), issueUpd, nil, st(200, 403, 403, 404, 404, 404, 403, 403)},
		{"PUT", "/api/issues/{id}", p("/api/issues/%d", issueL), issueUpd, nil, st(200, 200, 403, 404, 404, 404, 403, 200)},
		{"PUT", "/api/issues/{id}", p("/api/issues/%d", issueB), issueUpd, nil, st(200, 404, 404, 404, 404, 404, 403, 404)},
		{"POST", "/api/vehicles/{id}/attachments", p("/api/vehicles/%d/attachments", A), nil,
			map[string]string{"kind": "photo", "issue_id": fmt.Sprint(issueL)}, st(201, 201, 403, 404, 404, 404, 403, 201)},
		{"POST", "/api/vehicles/{id}/attachments", p("/api/vehicles/%d/attachments", A), nil,
			map[string]string{"kind": "photo", "issue_id": fmt.Sprint(issueO)}, st(201, 403, 403, 404, 404, 404, 403, 403)},
		{"POST", "/api/vehicles/{id}/attachments", p("/api/vehicles/%d/attachments", A), nil,
			map[string]string{"kind": "photo", "issue_id": fmt.Sprint(issueB)}, st(404, 404, 403, 404, 404, 404, 403, 404)},
		{"GET", "/api/attachments/{id}/file", p("/api/attachments/%d/file", issuePhotoO), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/attachments/{id}/file", p("/api/attachments/%d/file", issuePhotoB), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"DELETE", "/api/attachments/{id}", p("/api/attachments/%d", issuePhotoO), nil, nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/issues/{id}", p("/api/issues/%d", issueO), nil, nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/issues/{id}", p("/api/issues/%d", issueB), nil, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"GET", "/api/vehicles/{id}/tires", p("/api/vehicles/%d/tires", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/vehicles/{id}/tires", p("/api/vehicles/%d/tires", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"GET", "/api/tires/schedule", p("/api/tires/schedule?vehicle_id=%d", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/tires/schedule", p("/api/tires/schedule?vehicle_id=%d", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"POST", "/api/vehicles/{id}/tire-sets", p("/api/vehicles/%d/tire-sets", A), setBody, nil, st(201, 201, 403, 404, 404, 404, 403, 201)},
		{"POST", "/api/vehicles/{id}/tire-sets", p("/api/vehicles/%d/tire-sets", B), setBody, nil, st(201, 404, 404, 404, 404, 404, 403, 404)},
		{"PUT", "/api/tire-sets/{id}", p("/api/tire-sets/%d", tiresO.set), static(map[string]any{"name": "New"}), nil, st(200, 403, 403, 404, 404, 404, 403, 403)},
		{"PUT", "/api/tire-sets/{id}", p("/api/tire-sets/%d", tiresL.set), static(map[string]any{"name": "New"}), nil, st(200, 200, 403, 404, 404, 404, 403, 200)},
		{"PUT", "/api/tire-sets/{id}", p("/api/tire-sets/%d", tiresB.set), static(map[string]any{"name": "New"}), nil, st(200, 404, 404, 404, 404, 404, 403, 404)},
		{"POST", "/api/tire-sets/{id}/retire", p("/api/tire-sets/%d/retire", tiresO.set), static(map[string]any{"retired": false}), nil, st(200, 403, 403, 404, 404, 404, 403, 403)},
		{"POST", "/api/tire-sets/{id}/retire", p("/api/tire-sets/%d/retire", tiresB.set), static(map[string]any{"retired": false}), nil, st(200, 404, 404, 404, 404, 404, 403, 404)},
		{"DELETE", "/api/tire-sets/{id}", p("/api/tire-sets/%d", tiresO.set), nil, nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/tire-sets/{id}", p("/api/tire-sets/%d", tiresB.set), nil, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"DELETE", "/api/tires/{id}", p("/api/tires/%d", tiresO.tire), nil, nil, st(422, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/tires/{id}", p("/api/tires/%d", tiresB.tire), nil, nil, st(422, 404, 404, 404, 404, 404, 403, 404)},
		{"POST", "/api/vehicles/{id}/tread", p("/api/vehicles/%d/tread", A), treadBody(tiresO.tire), nil, st(201, 201, 403, 404, 404, 404, 403, 201)},
		{"POST", "/api/vehicles/{id}/tread", p("/api/vehicles/%d/tread", A), treadBody(tiresB.tire), nil, st(422, 422, 403, 404, 404, 404, 403, 422)},
		{"POST", "/api/vehicles/{id}/tread", p("/api/vehicles/%d/tread", B), treadBody(tiresB.tire), nil, st(201, 404, 404, 404, 404, 404, 403, 404)},
		{"POST", "/api/vehicles/{id}/tread/delete", p("/api/vehicles/%d/tread/delete", A), static(day(3000)), nil, st(200, 404, 403, 404, 404, 404, 403, 404)},
		{"POST", "/api/vehicles/{id}/tire-changes", p("/api/vehicles/%d/tire-changes", A), fitBody(tiresO.tire), nil, st(201, 201, 403, 404, 404, 404, 403, 201)},
		{"POST", "/api/vehicles/{id}/tire-changes", p("/api/vehicles/%d/tire-changes", A), fitBody(tiresB.tire), nil, st(422, 422, 403, 404, 404, 404, 403, 422)},
		{"POST", "/api/vehicles/{id}/tire-changes", p("/api/vehicles/%d/tire-changes", B), fitBody(tiresB.tire), nil, st(201, 404, 404, 404, 404, 404, 403, 404)},
		{"POST", "/api/vehicles/{id}/tire-changes/undo", p("/api/vehicles/%d/tire-changes/undo", B), static(day(4000)), nil, st(200, 404, 404, 404, 404, 404, 403, 404)},
		{"POST", "/api/vehicles/{id}/tire-changes/undo", p("/api/vehicles/%d/tire-changes/undo", A), static(day(4000)), nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"PUT", "/api/wheels/{id}", p("/api/wheels/%d", tiresO.wheel), wheelBody, nil, st(200, 403, 403, 404, 404, 404, 403, 403)},
		{"PUT", "/api/wheels/{id}", p("/api/wheels/%d", tiresB.wheel), wheelBody, nil, st(200, 404, 404, 404, 404, 404, 403, 404)},
		{"DELETE", "/api/wheels/{id}", p("/api/wheels/%d", tiresO.wheel), nil, nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/wheels/{id}", p("/api/wheels/%d", tiresB.wheel), nil, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		// Warranties follow the record they cover; vehicle-wide ones are the owner's.
		{"GET", "/api/vehicles/{id}/warranties", p("/api/vehicles/%d/warranties", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/vehicles/{id}/warranties", p("/api/vehicles/%d/warranties", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"POST", "/api/vehicles/{id}/warranties", p("/api/vehicles/%d/warranties", A), warBody("service_record_id", fx.loggerSvc), nil, st(201, 201, 403, 404, 404, 404, 403, 201)},
		{"POST", "/api/vehicles/{id}/warranties", p("/api/vehicles/%d/warranties", A), warBody("service_record_id", fx.ownerSvc), nil, st(201, 403, 403, 404, 404, 404, 403, 403)},
		{"POST", "/api/vehicles/{id}/warranties", p("/api/vehicles/%d/warranties", A), warBody("upgrade_id", fx.upg), nil, st(201, 403, 403, 404, 404, 404, 403, 403)},
		{"POST", "/api/vehicles/{id}/warranties", p("/api/vehicles/%d/warranties", A), warBody("", 0), nil, st(201, 403, 403, 404, 404, 404, 403, 403)},
		{"POST", "/api/vehicles/{id}/warranties", p("/api/vehicles/%d/warranties", B), warBody("", 0), nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"PUT", "/api/warranties/{id}", p("/api/warranties/%d", warLogger), warBody("service_record_id", fx.loggerSvc), nil, st(200, 200, 403, 404, 404, 404, 403, 200)},
		{"PUT", "/api/warranties/{id}", p("/api/warranties/%d", warOwner), warBody("service_record_id", fx.loggerSvc), nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"PUT", "/api/warranties/{id}", p("/api/warranties/%d", warB), warBody("", 0), nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"DELETE", "/api/warranties/{id}", p("/api/warranties/%d", warOwner), nil, nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/warranties/{id}", p("/api/warranties/%d", warB), nil, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		// Vehicles.
		{"GET", "/api/vehicles/{id}", p("/api/vehicles/%d", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/vehicles/{id}", p("/api/vehicles/%d", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"PUT", "/api/vehicles/{id}", p("/api/vehicles/%d", A), vehBody, nil, st(200, 403, 403, 404, 404, 404, 403, 403)},
		{"PUT", "/api/vehicles/{id}", p("/api/vehicles/%d", B), vehBody, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"DELETE", "/api/vehicles/{id}", p("/api/vehicles/%d", A), nil, nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/vehicles/{id}", p("/api/vehicles/%d", B), nil, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		// Fuel.
		{"GET", "/api/vehicles/{id}/fuel", p("/api/vehicles/%d/fuel", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/vehicles/{id}/fuel", p("/api/vehicles/%d/fuel", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"POST", "/api/vehicles/{id}/fuel", p("/api/vehicles/%d/fuel", A), newFuel, nil, st(201, 201, 403, 404, 404, 404, 403, 201)},
		{"POST", "/api/vehicles/{id}/fuel", p("/api/vehicles/%d/fuel", B), newFuel, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"PUT", "/api/fuel/{id}", p("/api/fuel/%d", fx.loggerFuel), fuelUpd, nil, st(200, 200, 403, 404, 404, 404, 403, 200)},
		{"PUT", "/api/fuel/{id}", p("/api/fuel/%d", fx.ownerFuel), static(fuelBody(1000)), nil, st(200, 403, 403, 404, 404, 404, 403, 403)},
		{"PUT", "/api/fuel/{id}", p("/api/fuel/%d", fx.carBFuel), static(fuelBody(500)), nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"DELETE", "/api/fuel/{id}", p("/api/fuel/%d", fx.ownerFuel), nil, nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/fuel/{id}", p("/api/fuel/%d", fx.loggerFuel), nil, nil, st(skip, skip, 403, 404, 404, 404, 403, skip)},
		{"DELETE", "/api/fuel/{id}", p("/api/fuel/%d", fx.carBFuel), nil, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"POST", "/api/vehicles/{id}/economy-alert/dismiss", p("/api/vehicles/%d/economy-alert/dismiss", A), nil, nil, st(204, 403, 403, 404, 404, 404, 403, 403)},
		{"POST", "/api/vehicles/{id}/economy-alert/dismiss", p("/api/vehicles/%d/economy-alert/dismiss", B), nil, nil, st(204, 404, 404, 404, 404, 404, 403, 404)},
		// Service records and the owner's service types.
		{"GET", "/api/service-types", p("/api/service-types?vehicle_id=%d", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/service-types", p("/api/service-types?vehicle_id=%d", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"GET", "/api/vehicles/{id}/service", p("/api/vehicles/%d/service", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/vehicles/{id}/service", p("/api/vehicles/%d/service", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"POST", "/api/vehicles/{id}/service", p("/api/vehicles/%d/service", A), svcBody, nil, st(201, 201, 403, 404, 404, 404, 403, 201)},
		{"POST", "/api/vehicles/{id}/service", p("/api/vehicles/%d/service", B), svcBody, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"PUT", "/api/service/{id}", p("/api/service/%d", fx.loggerSvc), svcBody, nil, st(200, 200, 403, 404, 404, 404, 403, 200)},
		{"PUT", "/api/service/{id}", p("/api/service/%d", fx.ownerSvc), svcBody, nil, st(200, 403, 403, 404, 404, 404, 403, 403)},
		{"PUT", "/api/service/{id}", p("/api/service/%d", fx.carBSvc), svcBody, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"DELETE", "/api/service/{id}", p("/api/service/%d", fx.ownerSvc), nil, nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/service/{id}", p("/api/service/%d", fx.carBSvc), nil, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		// Upgrades: shared users may view, only the owner writes.
		{"GET", "/api/vehicles/{id}/upgrades", p("/api/vehicles/%d/upgrades", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/vehicles/{id}/upgrades", p("/api/vehicles/%d/upgrades", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"POST", "/api/vehicles/{id}/upgrades", p("/api/vehicles/%d/upgrades", A), upgBody, nil, st(201, 403, 403, 404, 404, 404, 403, 403)},
		{"PUT", "/api/upgrades/{id}", p("/api/upgrades/%d", fx.upg), upgBody, nil, st(200, 403, 403, 404, 404, 404, 403, 403)},
		{"PUT", "/api/upgrades/{id}", p("/api/upgrades/%d", fx.carBUpg), upgBody, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"DELETE", "/api/upgrades/{id}", p("/api/upgrades/%d", fx.upg), nil, nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/upgrades/{id}", p("/api/upgrades/%d", fx.carBUpg), nil, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		// Reminders: view for all shared users, mark done with log, the rest owner only.
		{"GET", "/api/vehicles/{id}/reminders", p("/api/vehicles/%d/reminders", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/vehicles/{id}/reminders", p("/api/vehicles/%d/reminders", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"POST", "/api/vehicles/{id}/reminders", p("/api/vehicles/%d/reminders", A), remBody, nil, st(201, 403, 403, 404, 404, 404, 403, 403)},
		{"PUT", "/api/reminders/{id}", p("/api/reminders/%d", fx.rem), remBody, nil, st(200, 403, 403, 404, 404, 404, 403, 403)},
		{"PUT", "/api/reminders/{id}", p("/api/reminders/%d", fx.carBRem), remBody, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"POST", "/api/reminders/{id}/complete", p("/api/reminders/%d/complete", fx.rem), static(map[string]any{}), nil, st(200, 200, 403, 404, 404, 404, 403, 200)},
		{"POST", "/api/reminders/{id}/complete", p("/api/reminders/%d/complete", fx.carBRem), static(map[string]any{}), nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"DELETE", "/api/reminders/{id}", p("/api/reminders/%d", fx.rem), nil, nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/reminders/{id}", p("/api/reminders/%d", fx.carBRem), nil, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		// Photos and receipts.
		{"GET", "/api/vehicles/{id}/attachments", p("/api/vehicles/%d/attachments", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/vehicles/{id}/attachments", p("/api/vehicles/%d/attachments", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"POST", "/api/vehicles/{id}/attachments", p("/api/vehicles/%d/attachments", A), nil,
			map[string]string{"service_record_id": fmt.Sprint(fx.loggerSvc)}, st(201, 201, 403, 404, 404, 404, 403, 201)},
		{"POST", "/api/vehicles/{id}/attachments", p("/api/vehicles/%d/attachments", A), nil,
			map[string]string{"service_record_id": fmt.Sprint(fx.ownerSvc)}, st(201, 403, 403, 404, 404, 404, 403, 403)},
		{"POST", "/api/vehicles/{id}/attachments", p("/api/vehicles/%d/attachments", A), nil,
			map[string]string{"kind": "photo"}, st(201, 403, 403, 404, 404, 404, 403, 403)},
		{"POST", "/api/vehicles/{id}/attachments", p("/api/vehicles/%d/attachments", A), nil,
			map[string]string{"upgrade_id": fmt.Sprint(fx.upg)}, st(201, 403, 403, 404, 404, 404, 403, 403)},
		{"POST", "/api/vehicles/{id}/attachments", p("/api/vehicles/%d/attachments", B), nil,
			map[string]string{"kind": "photo"}, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"GET", "/api/attachments/{id}/file", p("/api/attachments/%d/file", fx.photo), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/attachments/{id}/file", p("/api/attachments/%d/file", fx.ownerReceipt), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/attachments/{id}/file", p("/api/attachments/%d/file", fx.carBPhoto), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"GET", "/api/attachments/{id}/thumb", p("/api/attachments/%d/thumb", fx.photo), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/attachments/{id}/thumb", p("/api/attachments/%d/thumb", fx.carBPhoto), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"POST", "/api/attachments/{id}/cover", p("/api/attachments/%d/cover", fx.photo), static(map[string]any{}), nil, st(204, 403, 403, 404, 404, 404, 403, 403)},
		{"POST", "/api/attachments/{id}/cover", p("/api/attachments/%d/cover", fx.carBPhoto), static(map[string]any{}), nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"DELETE", "/api/attachments/{id}", p("/api/attachments/%d", fx.photo), nil, nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/attachments/{id}", p("/api/attachments/%d", fx.ownerReceipt), nil, nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/attachments/{id}", p("/api/attachments/%d", fx.carBPhoto), nil, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		// Other expenses: sharers reach only shared categories (Tolls).
		{"GET", "/api/vehicles/{id}/expenses", p("/api/vehicles/%d/expenses", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/vehicles/{id}/expenses", p("/api/vehicles/%d/expenses", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"POST", "/api/vehicles/{id}/expenses", p("/api/vehicles/%d/expenses", A), tollBody, nil, st(201, 201, 403, 404, 404, 404, 403, 201)},
		{"POST", "/api/vehicles/{id}/expenses", p("/api/vehicles/%d/expenses", B), tollBody, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"PUT", "/api/expenses/{id}", p("/api/expenses/%d", loggerToll), tollBody, nil, st(200, 200, 403, 404, 404, 404, 403, 200)},
		{"PUT", "/api/expenses/{id}", p("/api/expenses/%d", ownerToll), tollBody, nil, st(200, 403, 403, 404, 404, 404, 403, 403)},
		{"PUT", "/api/expenses/{id}", p("/api/expenses/%d", ownerIns), tollBody, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"DELETE", "/api/expenses/{id}", p("/api/expenses/%d", ownerToll), nil, nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/expenses/{id}", p("/api/expenses/%d", ownerIns), nil, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"POST", "/api/vehicles/{id}/expense-recurrences", p("/api/vehicles/%d/expense-recurrences", A), recBody, nil, st(201, 403, 403, 404, 404, 404, 403, 403)},
		{"PUT", "/api/expense-recurrences/{id}", p("/api/expense-recurrences/%d", recID), recBody, nil, st(200, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/expense-recurrences/{id}", p("/api/expense-recurrences/%d", recID), nil, nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"POST", "/api/vehicles/{id}/attachments", p("/api/vehicles/%d/attachments", A), nil,
			map[string]string{"expense_id": fmt.Sprint(loggerToll)}, st(201, 201, 403, 404, 404, 404, 403, 201)},
		{"POST", "/api/vehicles/{id}/attachments", p("/api/vehicles/%d/attachments", A), nil,
			map[string]string{"expense_id": fmt.Sprint(ownerToll)}, st(201, 403, 403, 404, 404, 404, 403, 403)},
		{"POST", "/api/vehicles/{id}/attachments", p("/api/vehicles/%d/attachments", A), nil,
			map[string]string{"expense_id": fmt.Sprint(ownerIns)}, st(201, 404, 403, 404, 404, 404, 403, 404)},
		// Documents: everyone with access may view and download, only the owner writes.
		{"GET", "/api/vehicles/{id}/documents", p("/api/vehicles/%d/documents", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/vehicles/{id}/documents", p("/api/vehicles/%d/documents", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"POST", "/api/vehicles/{id}/documents", p("/api/vehicles/%d/documents", A), docBody, nil, st(201, 403, 403, 404, 404, 404, 403, 403)},
		{"POST", "/api/vehicles/{id}/documents", p("/api/vehicles/%d/documents", B), docBody, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"GET", "/api/documents/{id}", p("/api/documents/%d", fx.doc), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/documents/{id}", p("/api/documents/%d", fx.carBDoc), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"PUT", "/api/documents/{id}", p("/api/documents/%d", fx.doc), docBody, nil, st(200, 403, 403, 404, 404, 404, 403, 403)},
		{"PUT", "/api/documents/{id}", p("/api/documents/%d", fx.carBDoc), docBody, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"DELETE", "/api/documents/{id}", p("/api/documents/%d", fx.doc), nil, nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/documents/{id}", p("/api/documents/%d", fx.carBDoc), nil, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"POST", "/api/documents/{id}/files", p("/api/documents/%d/files", fx.doc), nil,
			map[string]string{}, st(201, 403, 403, 404, 404, 404, 403, 403)},
		{"POST", "/api/documents/{id}/files", p("/api/documents/%d/files", fx.carBDoc), nil,
			map[string]string{}, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		{"GET", "/api/document-files/{id}/file", p("/api/document-files/%d/file", fx.docFile), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/document-files/{id}/file", p("/api/document-files/%d/file", fx.carBDocFile), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"GET", "/api/document-files/{id}/thumb", p("/api/document-files/%d/thumb", fx.docFile), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/document-files/{id}/thumb", p("/api/document-files/%d/thumb", fx.carBDocFile), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"DELETE", "/api/document-files/{id}", p("/api/document-files/%d", fx.docFile), nil, nil, st(skip, 403, 403, 404, 404, 404, 403, 403)},
		{"DELETE", "/api/document-files/{id}", p("/api/document-files/%d", fx.carBDocFile), nil, nil, st(skip, 404, 404, 404, 404, 404, 403, 404)},
		// Dashboard filtered to one vehicle.
		{"GET", "/api/dashboard", p("/api/dashboard?vehicle_id=%d", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/dashboard", p("/api/dashboard?vehicle_id=%d", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"GET", "/api/insights/fuel-prices", p("/api/insights/fuel-prices?vehicle_id=%d", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/insights/fuel-prices", p("/api/insights/fuel-prices?vehicle_id=%d", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
		{"GET", "/api/vehicles/{id}/history.pdf", p("/api/vehicles/%d/history.pdf?costs=1", A), nil, nil, st(200, 200, 200, 404, 404, 404, 200, 200)},
		{"GET", "/api/vehicles/{id}/history.pdf", p("/api/vehicles/%d/history.pdf", B), nil, nil, st(200, 404, 404, 404, 404, 404, 404, 404)},
	}

	covered := map[string]bool{}
	for _, row := range rows {
		covered[row.method+" "+row.pattern] = true
		for i, actor := range shareActors {
			want, ok := row.want[actor]
			if !ok {
				t.Fatalf("%s %s: no expectation for %s", row.method, row.path, actor)
			}
			if want == skip {
				continue
			}
			c := fx.c[actor]
			var status int
			var body []byte
			if row.upload != nil {
				kind := row.upload["kind"]
				fields := map[string]string{}
				for k, v := range row.upload {
					if k != "kind" {
						fields[k] = v
					}
				}
				if kind == "" {
					kind = "receipt"
				}
				status, body = c.uploadForm(row.path, kind, "r.png", pngBytes(t), fields)
			} else {
				var b any
				if row.body != nil {
					b = row.body(actor, i)
				}
				status, body = c.do(row.method, row.path, b)
			}
			if status != want {
				t.Errorf("%-8s %s %s = %d, want %d: %s", actor, row.method, row.path, status, want, truncate(string(body), 160))
			}
		}
	}

	// Every vehicle-scoped data route registered in routes.go must appear in
	// the matrix above. Routes that aren't tied to one vehicle are listed
	// here with the test that covers them.
	notVehicleScoped := map[string]string{
		"GET /api/me":                      "identity only",
		"GET /api/search":                  "TestSearch",
		"GET /api/warranties":              "TestVehicleSharingLists",
		"GET /api/issues":                  "TestVehicleSharingLists",
		"GET /api/vehicles":                "TestVehicleSharingLists",
		"POST /api/vehicles":               "creates the caller's own vehicle",
		"GET /api/fuel/defaults":           "TestVehicleSharingLists",
		"PUT /api/fuel/default-vehicle":    "needs log access on the named vehicle (TestDefaultVehicle)",
		"DELETE /api/fuel/stations/{id}":   "caller's own quick-select list (TestCrossUserIsolation)",
		"DELETE /api/fuel/grades/{id}":     "caller's own quick-select list (TestCrossUserIsolation)",
		"POST /api/service-types":          "caller's own service types",
		"PUT /api/service-types/{id}":      "caller's own service types (TestCrossUserIsolation)",
		"DELETE /api/service-types/{id}":   "caller's own unused service types (TestServiceTypeDeleteAndUndoCleanup)",
		"GET /api/reminders":               "TestVehicleSharingLists",
		"GET /api/documents":               "TestVehicleSharingLists",
		"GET /api/expense-categories":      "caller's own categories (TestExpensesCRUDAndIsolation)",
		"POST /api/expense-categories":     "caller's own categories (TestExpensesCRUDAndIsolation)",
		"PUT /api/expense-categories/{id}": "caller's own categories (TestExpensesCRUDAndIsolation)",
		"GET /api/export/{kind}":           "TestVehicleSharingLists",
		"GET /api/insights/year":           "aggregate over accessible vehicles (TestInsightsSharing)",
		"GET /api/import/schema":           "column definitions; no user data",
		"GET /api/import/template":         "empty template; no user data",
		"POST /api/import/preview":         "imports only into the caller's own vehicles (TestImportIntoSharedVehicleIsOwnerOnly)",
		"POST /api/import/commit":          "imports only into the caller's own vehicles (TestImportIntoSharedVehicleIsOwnerOnly)",
		"GET /api/imports":                 "caller's own import history (user_id-scoped)",
		"DELETE /api/imports/{id}":         "caller's own import batches (TestImportIntoOtherUsersVehicleRejected)",
		"GET /api/reports":                 "caller's own reports over vehicles they can access (TestReportsSharing)",
		"POST /api/reports":                "caller's own reports over vehicles they can access (TestReportsSharing)",
		"POST /api/reports/preview":        "caller's own reports over vehicles they can access (TestReportsSharing)",
		"GET /api/reports/{id}":            "caller's own reports over vehicles they can access (TestReportsSharing)",
		"PUT /api/reports/{id}":            "caller's own reports over vehicles they can access (TestReportsSharing)",
		"DELETE /api/reports/{id}":         "caller's own reports over vehicles they can access (TestReportsSharing)",
		"POST /api/reports/{id}/send":      "caller's own reports over vehicles they can access (TestReportsSharing)",
		"GET /api/reports/{id}/runs":       "caller's own reports over vehicles they can access (TestReportsSharing)",
		"GET /api/report-runs/{id}":        "caller's own reports over vehicles they can access (TestReportsSharing)",
		"GET /api/report-runs/{id}/csv":    "caller's own reports over vehicles they can access (TestReportsSharing)",
	}
	src, err := os.ReadFile("routes.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`mux\.HandleFunc\("([A-Z]+ /api/[^"]+)", user\(`)
	var missing []string
	for _, m := range re.FindAllStringSubmatch(string(src), -1) {
		r := m[1]
		if !covered[r] && notVehicleScoped[r] == "" {
			missing = append(missing, r)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("data routes missing from the sharing matrix: %s", strings.Join(missing, ", "))
	}
}

// TestVehicleSharingLists checks every list and aggregate: shared users see
// the shared car, never the owner's other car, and never the purchase price.
func TestVehicleSharingLists(t *testing.T) {
	fx := newShareFixture(t)
	lists := []string{"/api/vehicles", "/api/dashboard", "/api/reminders", "/api/documents", "/api/fuel/defaults",
		"/api/export/vehicles", "/api/export/fuel", "/api/export/service", "/api/export/upgrades", "/api/export/expenses", "/api/export/reminders",
		"/api/warranties", "/api/export/warranties", "/api/tires/schedule", "/api/export/tires", "/api/export/tread",
		"/api/issues", "/api/export/issues"}
	secrets := []string{"Secret", "1234567", "12345.67", "2020-01-02"}
	owner := fx.c["owner"]
	cats := owner.expenses(fx.carA)
	for _, e := range []struct {
		car            int64
		category, note string
	}{{fx.carA, "Tolls", "bridge"}, {fx.carA, "Insurance", "SecretInsurer"}, {fx.carB, "Tolls", "SecretToll"}} {
		owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/expenses", e.car), map[string]any{
			"category_id": cats.category(t, e.category), "expense_date": "2026-03-03", "amount_cents": 250, "vendor": e.note})
	}
	owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/warranties", fx.carA), map[string]any{"name": "Powertrain", "end_date": "2030-01-01"})
	owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/warranties", fx.carB), map[string]any{"name": "SecretWarranty", "end_date": "2030-01-01"})
	owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/issues", fx.carA), map[string]any{"title": "Rattle", "noticed_on": "2026-01-01"})
	owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/issues", fx.carB), map[string]any{"title": "SecretIssue", "noticed_on": "2026-01-01"})
	for _, car := range []struct {
		id    int64
		brand string
	}{{fx.carA, "Corvane"}, {fx.carB, "SecretTire"}} {
		st, b := owner.do("POST", fmt.Sprintf("/api/vehicles/%d/tire-sets", car.id), map[string]any{"date": "2026-01-01", "odometer": 1,
			"tires": []any{map[string]any{"brand": car.brand, "size": "205/55R16", "date_code": "0120", "position": "front_left"}}})
		var d tiresDTO
		if json.Unmarshal(b, &d); st != 201 {
			t.Fatalf("tires: %d %s", st, b)
		}
		if st, b := owner.do("POST", fmt.Sprintf("/api/vehicles/%d/tread", car.id), map[string]any{"date": "2026-01-01", "odometer": 1,
			"tires": []any{map[string]any{"tire_id": d.Sets[0].Tires[0].ID, "depth_um": 7000}}}); st != 201 {
			t.Fatalf("tread: %d %s", st, b)
		}
	}
	for _, actor := range []string{"logger", "viewer", "stranger", "revoked", "admin", "loggerRO"} {
		for _, path := range lists {
			st, body := fx.c[actor].do("GET", path, nil)
			if st != 200 {
				t.Errorf("%s GET %s = %d", actor, path, st)
				continue
			}
			for _, s := range secrets {
				if bytes.Contains(body, []byte(s)) {
					t.Errorf("%s sees %q at %s: %s", actor, s, path, truncate(string(body), 300))
				}
			}
			shared := bytes.Contains(body, []byte("SharedCivic"))
			wantShared := actor == "logger" || actor == "viewer" || actor == "loggerRO"
			// The fill-up form only offers vehicles the caller can log on.
			if path == "/api/fuel/defaults" {
				shared = bytes.Contains(body, []byte(fmt.Sprintf(`"vehicle_id":%d`, fx.carA)))
				wantShared = actor == "logger" || actor == "loggerRO"
			}
			if path == "/api/warranties" || path == "/api/export/warranties" {
				shared = bytes.Contains(body, []byte("Powertrain"))
			}
			if path == "/api/reminders" || path == "/api/export/reminders" {
				shared = bytes.Contains(body, []byte(`Oil`))
			}
			if path == "/api/export/fuel" || path == "/api/export/service" || path == "/api/export/upgrades" || path == "/api/export/expenses" || path == "/api/dashboard" {
				shared = bytes.Contains(body, []byte("SharedCivic"))
			}
			if shared != wantShared {
				t.Errorf("%s at %s: shared car visible=%v, want %v: %s", actor, path, shared, wantShared, truncate(string(body), 300))
			}
		}
	}
	// The owner still sees both cars, the purchase price, and who the car is shared with.
	_, body := fx.c["owner"].do("GET", "/api/vehicles", nil)
	if !bytes.Contains(body, []byte("SecretMake")) || !bytes.Contains(body, []byte("1234567")) {
		t.Errorf("owner list incomplete: %s", body)
	}
	_, body = fx.c["owner"].do("GET", fmt.Sprintf("/api/vehicles/%d", fx.carA), nil)
	var v vehicleDTO
	json.Unmarshal(body, &v)
	names := map[string]string{}
	for _, s := range v.SharedWith {
		names[s.Username] = s.Level
	}
	if v.Access != "owner" || names["logger"] != "log" || names["viewer"] != "view" || len(names) != 2 {
		t.Errorf("owner's shared-with list = %+v", v.SharedWith)
	}
	// Shared users see the owner's name and their level, but no shared-with list.
	_, body = fx.c["logger"].do("GET", fmt.Sprintf("/api/vehicles/%d", fx.carA), nil)
	v = vehicleDTO{}
	json.Unmarshal(body, &v)
	if v.Access != "log" || v.OwnerUsername == nil || *v.OwnerUsername != "owner" || v.SharedWith != nil || v.PurchasePriceCents != nil {
		t.Errorf("logger's view of car A: %s", body)
	}
	// Owner's totals include entries a shared user logged.
	_, body = fx.c["owner"].do("GET", "/api/export/fuel", nil)
	if strings.Count(string(body), "\n") < 4 { // header + 2 on A + 1 on B
		t.Errorf("owner's export misses shared entries: %s", body)
	}
}

// TestVehicleSharingRecordsAndLabels: who logged what, and who may change it.
func TestVehicleSharingRecordsAndLabels(t *testing.T) {
	fx := newShareFixture(t)
	var res struct {
		Logs []fuelDTO `json:"logs"`
	}
	_, body := fx.c["viewer"].do("GET", fmt.Sprintf("/api/vehicles/%d/fuel", fx.carA), nil)
	json.Unmarshal(body, &res)
	by := map[int64]fuelDTO{}
	for _, l := range res.Logs {
		by[l.ID] = l
	}
	if by[fx.loggerFuel].LoggedBy != "logger" || by[fx.ownerFuel].LoggedBy != "owner" || by[fx.loggerFuel].CanEdit {
		t.Errorf("viewer labels: %s", body)
	}
	res.Logs = nil
	_, body = fx.c["logger"].do("GET", fmt.Sprintf("/api/vehicles/%d/fuel", fx.carA), nil)
	json.Unmarshal(body, &res)
	for _, l := range res.Logs {
		if l.CanEdit != (l.ID == fx.loggerFuel) {
			t.Errorf("logger can_edit wrong for %d: %+v", l.ID, l.loggedBy)
		}
	}

	// A log user picks the owner's service types; their own types don't apply.
	if st, b := fx.c["logger"].do("POST", fmt.Sprintf("/api/vehicles/%d/service", fx.carA), map[string]any{
		"service_type_id": fx.loggerOwnType, "service_date": "2026-01-02", "performed_by": "diy"}); st != 422 {
		t.Errorf("logger used own service type on owner's car: %d %s", st, b)
	}

	// Records on a shared car stay owned by the car's owner.
	rec, err := fx.h.srv.db.R.FuelLogRef(context.Background(), fx.loggerFuel)
	if err != nil || rec.UserID != fx.ids["owner"] || rec.CreatedBy == nil || *rec.CreatedBy != fx.ids["logger"] {
		t.Errorf("logger's fill-up ownership: %+v %v", rec, err)
	}

	// The logger can delete their own receipt and entry, not the owner's.
	if st, _ := fx.c["logger"].do("DELETE", fmt.Sprintf("/api/attachments/%d", fx.loggerReceipt), nil); st != 204 {
		t.Errorf("logger deleting own receipt = %d", st)
	}
	if st, _ := fx.c["logger"].do("DELETE", fmt.Sprintf("/api/service/%d", fx.loggerSvc), nil); st != 204 {
		t.Errorf("logger deleting own service record = %d", st)
	}
	if st, _ := fx.c["logger"].do("DELETE", fmt.Sprintf("/api/fuel/%d", fx.loggerFuel), nil); st != 204 {
		t.Errorf("logger deleting own fill-up = %d", st)
	}

	// Deleting the shared user keeps what they logged, owned by the car's owner.
	keep := mustNested(t, fx.c["logger"], "POST", fmt.Sprintf("/api/vehicles/%d/fuel", fx.carA), confirmed(fuelBody(7000)), "log")
	if st, _ := fx.c["admin"].do("DELETE", fmt.Sprintf("/api/admin/users/%d", fx.ids["logger"]), nil); st != 204 {
		t.Fatal("delete logger")
	}
	ref, err := fx.h.srv.db.R.FuelLogRef(context.Background(), keep)
	if err != nil || ref.CreatedBy != nil || ref.UserID != fx.ids["owner"] {
		t.Errorf("deleted user's entry: %+v %v", ref, err)
	}
	if st, _ := fx.c["owner"].do("PUT", fmt.Sprintf("/api/fuel/%d", keep), confirmed(fuelBody(7001))); st != 200 {
		t.Errorf("owner can't edit a former user's entry: %d", st)
	}
	n := 0
	fx.h.srv.db.Read.QueryRow(`SELECT count(*) FROM vehicle_grants WHERE user_id = ?`, fx.ids["logger"]).Scan(&n)
	if n != 0 {
		t.Errorf("grants survived user deletion: %d", n)
	}
}

// TestVehicleSharingRevocationIsImmediate: no caching anywhere, including API keys.
func TestVehicleSharingRevocationIsImmediate(t *testing.T) {
	fx := newShareFixture(t)
	path := fmt.Sprintf("/api/vehicles/%d", fx.carA)
	for _, c := range []string{"logger", "loggerRW"} {
		if st, _ := fx.c[c].do("GET", path, nil); st != 200 {
			t.Fatalf("%s before revoke: %d", c, st)
		}
	}
	// Lowering access needs no step-up, even from a stale admin session.
	stale := staleAdmin(t, fx.h, "stale")
	stale.setAccess(fx.ids["logger"], map[string]any{"mode": "specific", "grants": []map[string]any{{"vehicle_id": fx.carA, "level": "view"}}})
	if st, _ := fx.c["logger"].do("POST", fmt.Sprintf("/api/vehicles/%d/fuel", fx.carA), fuelBody(9000)); st != 403 {
		t.Errorf("logger wrote after downgrade to view: %d", st)
	}
	stale.setAccess(fx.ids["logger"], map[string]any{"mode": "own"})
	for _, c := range []string{"logger", "loggerRW", "loggerRO"} {
		if st, _ := fx.c[c].do("GET", path, nil); st != 404 {
			t.Errorf("%s after revoke: %d", c, st)
		}
		if st, _ := fx.c[c].do("GET", fmt.Sprintf("/api/attachments/%d/file", fx.photo), nil); st != 404 {
			t.Errorf("%s fetched a photo after revoke: %d", c, st)
		}
	}
	// Deleting the vehicle removes its grants.
	fx.c["admin"].setAccess(fx.ids["viewer"], map[string]any{"mode": "specific", "grants": []map[string]any{{"vehicle_id": fx.carB, "level": "view"}}})
	if st, _ := fx.c["owner"].do("DELETE", fmt.Sprintf("/api/vehicles/%d", fx.carB), nil); st != 204 {
		t.Fatal("delete car B")
	}
	n := 1
	fx.h.srv.db.Read.QueryRow(`SELECT count(*) FROM vehicle_grants WHERE vehicle_id = ?`, fx.carB).Scan(&n)
	if n != 0 {
		t.Errorf("grants survived vehicle deletion: %d", n)
	}
}

// TestVehicleSharingAdmin covers the admin endpoint: validation, step-up,
// "all vehicles" mode (including cars added later) and the audit trail.
func TestVehicleSharingAdmin(t *testing.T) {
	fx := newShareFixture(t)
	admin, stale := fx.c["admin"], staleAdmin(t, fx.h, "stale")
	fleet := fx.h.user("fleet", RoleUser)
	fleetID := fx.h.userID("fleet")
	url := fmt.Sprintf("/api/admin/users/%d/vehicle-access", fleetID)

	// Non-admins and API keys can't read or change access.
	for _, c := range []string{"owner", "logger", "loggerRW"} {
		if st, _ := fx.c[c].do("GET", url, nil); st != 403 {
			t.Errorf("%s read access config: %d", c, st)
		}
		if st, _ := fx.c[c].do("PUT", url, map[string]any{"mode": "all", "all_level": "log"}); st != 403 {
			t.Errorf("%s changed access config: %d", c, st)
		}
	}
	// Granting needs a step-up.
	st, b := stale.do("PUT", url, map[string]any{"mode": "all", "all_level": "view"})
	wantStepUp(t, "grant all vehicles", st, b)
	st, b = stale.do("PUT", url, map[string]any{"mode": "specific", "grants": []map[string]any{{"vehicle_id": fx.carA, "level": "view"}}})
	wantStepUp(t, "grant one vehicle", st, b)

	// Validation.
	bad := []map[string]any{
		{"mode": "everything"},
		{"mode": "all"},
		{"mode": "all", "all_level": "owner"},
		{"mode": "specific", "grants": []map[string]any{{"vehicle_id": 999999, "level": "view"}}},
		{"mode": "specific", "grants": []map[string]any{{"vehicle_id": fx.carA, "level": "manage"}}},
		{"mode": "specific", "grants": []map[string]any{{"vehicle_id": fx.carA, "level": "view"}, {"vehicle_id": fx.carA, "level": "log"}}},
	}
	for _, body := range bad {
		if st, b := admin.do("PUT", url, body); st != 422 {
			t.Errorf("accepted %v: %d %s", body, st, b)
		}
	}
	// Granting a user their own vehicle is refused.
	if st, _ := admin.do("PUT", fmt.Sprintf("/api/admin/users/%d/vehicle-access", fx.ids["owner"]), map[string]any{
		"mode": "specific", "grants": []map[string]any{{"vehicle_id": fx.carA, "level": "view"}}}); st != 422 {
		t.Errorf("granted owner their own car: %d", st)
	}

	// All vehicles, view: sees both cars, can't write.
	admin.setAccess(fleetID, map[string]any{"mode": "all", "all_level": "view"})
	_, body := fleet.do("GET", "/api/vehicles", nil)
	if !bytes.Contains(body, []byte("SharedCivic")) || !bytes.Contains(body, []byte("SecretMake")) {
		t.Errorf("all-vehicles user list: %s", body)
	}
	if st, _ := fleet.do("POST", fmt.Sprintf("/api/vehicles/%d/fuel", fx.carB), fuelBody(8000)); st != 403 {
		t.Errorf("all/view user wrote: %d", st)
	}
	// Raising to log needs a step-up; then writes work, including on cars added later.
	st, b = stale.do("PUT", url, map[string]any{"mode": "all", "all_level": "log"})
	wantStepUp(t, "raise all to log", st, b)
	admin.setAccess(fleetID, map[string]any{"mode": "all", "all_level": "log"})
	later := fx.c["stranger"].mustID("POST", "/api/vehicles", map[string]any{"make": "Later", "model": "Added", "odometer_unit": "km"})
	if st, b := fleet.do("POST", fmt.Sprintf("/api/vehicles/%d/fuel", later), fuelBody(100)); st != 201 {
		t.Errorf("all/log user on a later car: %d %s", st, b)
	}
	// Still never the owner: can't edit or delete the car itself.
	if st, _ := fleet.do("DELETE", fmt.Sprintf("/api/vehicles/%d", later), nil); st != 403 {
		t.Errorf("all/log user deleted a car: %d", st)
	}
	// Lowering from all/log to all/view needs no step-up.
	stale.setAccess(fleetID, map[string]any{"mode": "all", "all_level": "view"})

	// The admin view lists other users' cars (names only) and the current config.
	_, body = admin.do("GET", url, nil)
	if bytes.Contains(body, []byte("SHAREDVIN1")) || !bytes.Contains(body, []byte("SharedCivic")) || !bytes.Contains(body, []byte(`"mode":"all"`)) {
		t.Errorf("admin config view: %s", body)
	}
	_, body = admin.do("GET", "/api/admin/users", nil)
	if !bytes.Contains(body, []byte(`"vehicle_access":{"mode":"all","all_level":"view"`)) {
		t.Errorf("admin user list summary: %s", body)
	}
	// Every change is audited.
	n := 0
	fx.h.srv.db.Read.QueryRow(`SELECT count(*) FROM auth_events WHERE event = 'vehicle_access_changed' AND user_id = ?`, fleetID).Scan(&n)
	if n != 3 {
		t.Errorf("audit events for fleet = %d, want 3", n)
	}
}

// TestSharedReminderEmailsGoToOwnerOnly: the notifier groups by vehicle owner.
func TestSharedReminderEmailsGoToOwnerOnly(t *testing.T) {
	fx := newShareFixture(t)
	open, err := fx.h.srv.db.R.ListOpenRemindersAllUsers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range open {
		if r.UserID != fx.ids["owner"] {
			t.Errorf("reminder %d would be emailed to user %d", r.ID, r.UserID)
		}
	}
}

// TestImportIntoSharedVehicleIsOwnerOnly: importing is an owner action, even
// with log access to the vehicle.
func TestImportIntoSharedVehicleIsOwnerOnly(t *testing.T) {
	fx := newShareFixture(t)
	data := fixture(t, "fuelly_us.csv")
	opts := map[string]any{"source": "fuelly", "vehicle_id": fx.carA}
	if st, b := fx.c["logger"].importReq("/api/import/commit", "f.csv", data, opts); st != 422 {
		t.Errorf("log user imported into the owner's car: %d %s", st, b)
	}
	_, b := fx.c["logger"].importReq("/api/import/preview", "f.csv", data, opts)
	if p := decodePreview(t, b); p.Counts.Fuel != 0 {
		t.Errorf("log user preview offers rows for the owner's car: %+v", p.Counts)
	}
	// The owner's own import is recorded as logged by the owner.
	// The same holds for the CSV layout, whether the vehicle is picked or named.
	sheet := []byte("vehicle,date,category,amount\n,2026-01-02,Parking,4\n")
	if st, b := fx.c["logger"].importReq("/api/import/commit", "expenses.csv", sheet,
		map[string]any{"source": "drivestead", "vehicle_id": opts["vehicle_id"]}); st != 422 {
		t.Fatalf("logger sheet commit %d %s", st, b)
	}
	if st, b := fx.c["owner"].importReq("/api/import/commit", "f.csv", data, opts); st != 201 {
		t.Fatalf("owner import: %d %s", st, b)
	}
	n := 0
	fx.h.srv.db.Read.QueryRow(`SELECT count(*) FROM fuel_logs WHERE vehicle_id = ? AND created_by IS NULL`, fx.carA).Scan(&n)
	if n != 0 {
		t.Errorf("%d imported fill-ups have no created_by", n)
	}
}

// Entering the date and odometer of a change that someone else logged must
// not replace it.
func TestSharedUserCannotReplaceOwnersTireChange(t *testing.T) {
	fx := newShareFixture(t)
	url := fmt.Sprintf("/api/vehicles/%d/", fx.carA)
	st, b := fx.c["owner"].do("POST", url+"tire-sets", map[string]any{"date": "2026-01-01", "odometer": 1500, "tires": []any{
		map[string]any{"brand": "Corvane", "size": "205/55R16", "position": "front_left"}}})
	var d tiresDTO
	if err := json.Unmarshal(b, &d); st != 201 || err != nil {
		t.Fatalf("owner adds tires: %d %s", st, b)
	}
	body := map[string]any{"kind": "swap", "date": "2026-01-01", "odometer": 1500, "positions": map[string]any{"rear_left": d.Sets[0].Tires[0].ID}}
	if st, b := fx.c["logger"].do("POST", url+"tire-changes", body); st != 422 || !strings.Contains(string(b), "someone else") {
		t.Fatalf("same day and odometer: %d %s", st, b)
	}
	body["odometer"] = 1600
	if st, b := fx.c["logger"].do("POST", url+"tire-changes", body); st != 201 {
		t.Fatalf("a later change: %d %s", st, b)
	}
	if st, b := fx.c["owner"].do("POST", url+"tire-changes", with(body, "positions", map[string]any{"rear_right": d.Sets[0].Tires[0].ID})); st != 201 {
		t.Fatalf("the owner may correct it: %d %s", st, b)
	}
}
