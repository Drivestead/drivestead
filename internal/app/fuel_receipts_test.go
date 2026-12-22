package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"testing"
)

// uploadFields posts a multipart upload with arbitrary form fields.
func (c *client) uploadFields(path string, fields map[string]string, data []byte) (int, []byte) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	fw, _ := mw.CreateFormFile("file", "receipt.png")
	fw.Write(data)
	mw.Close()
	return c.req("POST", path, nil, func(r *http.Request) {
		r.Body = ioNopCloser(bytes.NewReader(body.Bytes()))
		r.ContentLength = int64(body.Len())
		r.Header.Set("Content-Type", mw.FormDataContentType())
	})
}

func TestFuelReceipts(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	bob := h.user("bob", RoleUser)
	car := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Mazda", "model": "3", "odometer_unit": "mi"})
	van := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Ford", "model": "Transit", "odometer_unit": "mi"})
	bobCar := bob.mustID("POST", "/api/vehicles", map[string]any{"make": "Kia", "model": "Rio", "odometer_unit": "mi"})

	newFill := func(c *client, veh int64) int64 {
		st, b := c.do("POST", fmt.Sprintf("/api/vehicles/%d/fuel", veh), map[string]any{
			"filled_at": 1_760_000_000, "odometer": 1000, "volume": f(10), "price_per_unit": f(3), "volume_unit": "gal_us", "is_full": true})
		var out struct {
			Log fuelDTO `json:"log"`
		}
		json.Unmarshal(b, &out)
		if st != 201 || out.Log.ID == 0 {
			t.Fatalf("create fill: %d %s", st, b)
		}
		return out.Log.ID
	}
	fill := newFill(alice, car)
	vanFill := newFill(alice, van)
	bobFill := newFill(bob, bobCar)
	up := func(c *client, veh int64, fields map[string]string) (int, []byte) {
		return c.uploadFields(fmt.Sprintf("/api/vehicles/%d/attachments", veh), fields, pngBytes(t))
	}

	// Happy path.
	st, b := up(alice, car, map[string]string{"kind": "receipt", "fuel_log_id": fmt.Sprint(fill)})
	if st != 201 {
		t.Fatalf("upload receipt: %d %s", st, b)
	}
	var att attachmentDTO
	json.Unmarshal(b, &att)
	if att.FuelLogID == nil || *att.FuelLogID != fill {
		t.Fatalf("receipt not linked: %s", b)
	}

	// The fuel list marks it.
	_, b = alice.do("GET", fmt.Sprintf("/api/vehicles/%d/fuel", car), nil)
	var list struct {
		Logs []fuelDTO `json:"logs"`
	}
	json.Unmarshal(b, &list)
	if len(list.Logs) != 1 || len(list.Logs[0].Receipts) != 1 || list.Logs[0].Receipts[0].ID != att.ID {
		t.Fatalf("fuel list receipts: %s", b)
	}
	// And the per-fill-up attachment list returns it.
	_, b = alice.do("GET", fmt.Sprintf("/api/vehicles/%d/attachments?fuel_log_id=%d", car, fill), nil)
	var atts []attachmentDTO
	json.Unmarshal(b, &atts)
	if len(atts) != 1 || atts[0].ID != att.ID {
		t.Fatalf("fuel attachments list: %s", b)
	}

	// A fill-up on another of alice's vehicles: 404, same as a missing one.
	if st, b := up(alice, car, map[string]string{"kind": "receipt", "fuel_log_id": fmt.Sprint(vanFill)}); st != 404 {
		t.Errorf("cross-vehicle link: %d %s", st, b)
	}
	// Bob's fill-up, via alice's vehicle: 404.
	if st, b := up(alice, car, map[string]string{"kind": "receipt", "fuel_log_id": fmt.Sprint(bobFill)}); st != 404 {
		t.Errorf("cross-user link: %d %s", st, b)
	}
	// Bob uploading to alice's vehicle and fill-up: 404.
	if st, b := up(bob, car, map[string]string{"kind": "receipt", "fuel_log_id": fmt.Sprint(fill)}); st != 404 {
		t.Errorf("bob uploaded to alice's fill-up: %d %s", st, b)
	}
	// Bob can't list alice's fill-up receipts through his own vehicle.
	_, b = bob.do("GET", fmt.Sprintf("/api/vehicles/%d/attachments?fuel_log_id=%d", bobCar, fill), nil)
	if bytes.Contains(b, []byte(fmt.Sprintf(`"id":%d`, att.ID))) {
		t.Errorf("bob listed alice's receipt: %s", b)
	}
	// Two links at once: rejected.
	upg := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/upgrades", car), map[string]any{"category": "Lighting", "name": "LED bar", "status": "planned"})
	if st, b := up(alice, car, map[string]string{"kind": "receipt", "fuel_log_id": fmt.Sprint(fill), "upgrade_id": fmt.Sprint(upg)}); st != 400 {
		t.Errorf("double link: %d %s", st, b)
	}
	// Bad id.
	if st, _ := up(alice, car, map[string]string{"kind": "receipt", "fuel_log_id": "abc"}); st != 400 {
		t.Errorf("non-numeric fuel_log_id: %d", st)
	}
	// A photo linked to a fill-up can't become the vehicle cover.
	st, b = up(alice, car, map[string]string{"kind": "photo", "fuel_log_id": fmt.Sprint(fill)})
	if st != 201 {
		t.Fatalf("upload photo on fill: %d %s", st, b)
	}
	var photo attachmentDTO
	json.Unmarshal(b, &photo)
	if st, _ := alice.do("POST", fmt.Sprintf("/api/attachments/%d/cover", photo.ID), map[string]any{}); st != 400 {
		t.Errorf("fill-up photo set as cover: %d", st)
	}

	// Deleting the fill-up removes its receipts and their files.
	var keys []string
	for _, id := range []int64{att.ID, photo.ID} {
		var k string
		if err := h.srv.db.Read.QueryRow(`SELECT storage_key FROM attachments WHERE id = ?`, id).Scan(&k); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}
	if st, _ := alice.do("DELETE", fmt.Sprintf("/api/fuel/%d", fill), nil); st != 204 {
		t.Fatalf("delete fill: %d", st)
	}
	if st, _ := alice.do("GET", fmt.Sprintf("/api/attachments/%d/file", att.ID), nil); st != 404 {
		t.Errorf("receipt survived fill-up delete: %d", st)
	}
	for _, k := range keys {
		p, _ := h.srv.filePath(k, false)
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("file %s not removed: %v", k, err)
		}
	}
}

// TestSharedFuelReceipts checks receipts follow the sharing access levels, and
// that deleting a shared user or a vehicle owner handles receipt files.
func TestSharedFuelReceipts(t *testing.T) {
	fx := newShareFixture(t)
	owner, logger, viewer, stranger, admin := fx.c["owner"], fx.c["logger"], fx.c["viewer"], fx.c["stranger"], fx.c["admin"]
	up := func(c *client, fill int64) (int, attachmentDTO) {
		st, b := c.uploadFields(fmt.Sprintf("/api/vehicles/%d/attachments", fx.carA),
			map[string]string{"kind": "receipt", "fuel_log_id": fmt.Sprint(fill)}, pngBytes(t))
		var a attachmentDTO
		json.Unmarshal(b, &a)
		return st, a
	}
	keyOf := func(id int64) string {
		var k string
		if err := fx.h.srv.db.Read.QueryRow(`SELECT storage_key FROM attachments WHERE id = ?`, id).Scan(&k); err != nil {
			t.Fatal(err)
		}
		return k
	}
	exists := func(k string) bool {
		p, _ := fx.h.srv.filePath(k, false)
		_, err := os.Stat(p)
		return err == nil
	}

	// A logger attaches to their own fill-up, not to the owner's.
	st, mine := up(logger, fx.loggerFuel)
	if st != 201 || mine.FuelLogID == nil {
		t.Fatalf("logger receipt on own fill-up: %d", st)
	}
	if st, _ := up(logger, fx.ownerFuel); st != 403 {
		t.Errorf("logger attached to the owner's fill-up: %d", st)
	}
	if st, _ := up(logger, fx.carBFuel); st != 404 {
		t.Errorf("logger attached to a fill-up on an unshared car: %d", st)
	}
	if st, _ := up(viewer, fx.ownerFuel); st != 403 {
		t.Errorf("view-only user uploaded: %d", st)
	}
	if st, _ := up(stranger, fx.ownerFuel); st != 404 {
		t.Errorf("stranger uploaded: %d", st)
	}
	st, byOwner := up(owner, fx.loggerFuel)
	if st != 201 {
		t.Fatalf("owner receipt on logger's fill-up: %d", st)
	}

	// Everyone with access can see them; a stranger can't; a viewer can't delete.
	for name, c := range map[string]*client{"owner": owner, "logger": logger, "viewer": viewer} {
		if st, _ := c.do("GET", fmt.Sprintf("/api/attachments/%d/file", mine.ID), nil); st != 200 {
			t.Errorf("%s can't read the receipt: %d", name, st)
		}
		_, b := c.do("GET", fmt.Sprintf("/api/vehicles/%d/fuel", fx.carA), nil)
		if !bytes.Contains(b, []byte(fmt.Sprintf(`"receipts":[{"id":%d`, mine.ID))) {
			t.Errorf("%s fuel list lacks the receipt: %s", name, b)
		}
	}
	if st, _ := stranger.do("GET", fmt.Sprintf("/api/attachments/%d/file", mine.ID), nil); st != 404 {
		t.Errorf("stranger read the receipt: %d", st)
	}
	if st, _ := viewer.do("DELETE", fmt.Sprintf("/api/attachments/%d", mine.ID), nil); st != 403 {
		t.Errorf("viewer deleted a receipt: %d", st)
	}
	if st, _ := logger.do("DELETE", fmt.Sprintf("/api/attachments/%d", byOwner.ID), nil); st != 403 {
		t.Errorf("logger deleted the owner's receipt: %d", st)
	}

	// Deleting the shared user keeps the receipts they added to the owner's car.
	mineKey, ownerKey := keyOf(mine.ID), keyOf(byOwner.ID)
	if st, b := admin.do("DELETE", fmt.Sprintf("/api/admin/users/%d", fx.ids["logger"]), nil); st != 204 {
		t.Fatalf("delete logger: %d %s", st, b)
	}
	if st, _ := owner.do("GET", fmt.Sprintf("/api/attachments/%d/file", mine.ID), nil); st != 200 || !exists(mineKey) {
		t.Errorf("former user's receipt lost: %d", st)
	}
	// Deleting the owner removes the rows and the files.
	if st, b := admin.do("DELETE", fmt.Sprintf("/api/admin/users/%d", fx.ids["owner"]), nil); st != 204 {
		t.Fatalf("delete owner: %d %s", st, b)
	}
	var n int
	fx.h.srv.db.Read.QueryRow(`SELECT count(*) FROM attachments`).Scan(&n)
	if n != 0 || exists(mineKey) || exists(ownerKey) {
		t.Errorf("owner's receipts survived deletion: rows=%d", n)
	}
}

// TestUndoImportRemovesReceiptFiles: a receipt added to an imported fill-up
// goes with it, file included, when the import is undone.
func TestUndoImportRemovesReceiptFiles(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Toyota", "model": "Tacoma", "odometer_unit": "mi"})
	if st, b := alice.importReq("/api/import/commit", "f.csv", fixture(t, "fuelly_us.csv"), map[string]any{"source": "fuelly", "vehicle_id": veh}); st != 201 {
		t.Fatalf("commit %d %s", st, b)
	}
	var list struct {
		Logs []fuelDTO `json:"logs"`
	}
	_, b := alice.do("GET", fmt.Sprintf("/api/vehicles/%d/fuel", veh), nil)
	json.Unmarshal(b, &list)
	st, b := alice.uploadFields(fmt.Sprintf("/api/vehicles/%d/attachments", veh),
		map[string]string{"kind": "receipt", "fuel_log_id": fmt.Sprint(list.Logs[0].ID)}, pngBytes(t))
	if st != 201 {
		t.Fatalf("upload: %d %s", st, b)
	}
	var att attachmentDTO
	json.Unmarshal(b, &att)
	var key string
	if err := h.srv.db.Read.QueryRow(`SELECT storage_key FROM attachments WHERE id = ?`, att.ID).Scan(&key); err != nil {
		t.Fatal(err)
	}
	var imports struct {
		Imports []struct {
			ID int64 `json:"id"`
		} `json:"imports"`
	}
	_, b = alice.do("GET", "/api/imports", nil)
	json.Unmarshal(b, &imports)
	if st, b := alice.do("DELETE", fmt.Sprintf("/api/imports/%d", imports.Imports[0].ID), nil); st != 200 {
		t.Fatalf("undo: %d %s", st, b)
	}
	p, _ := h.srv.filePath(key, false)
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Errorf("receipt file left behind after undo: %v", err)
	}
}
