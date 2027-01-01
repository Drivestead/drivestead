package app

import (
	"encoding/json"
	"fmt"
	"testing"
)

// A vehicle's first photo becomes its cover. Receipts and photos of records
// never do, and a cover once set is left alone.
func TestFirstPhotoBecomesCover(t *testing.T) {
	h := newHarness(t)
	c := h.user("alice", RoleUser)
	veh := c.mustID("POST", "/api/vehicles", map[string]any{"make": "Testmake", "model": "Alpha", "odometer_unit": "mi"})
	rec := mustNested(t, c, "POST", fmt.Sprintf("/api/vehicles/%d/service", veh), map[string]any{
		"service_type_id": firstServiceType(t, c, ""), "service_date": "2026-01-02", "performed_by": "diy"}, "record")

	cover := func() int64 {
		t.Helper()
		_, b := c.do("GET", fmt.Sprintf("/api/vehicles/%d", veh), nil)
		var v struct {
			Cover *int64 `json:"cover_attachment_id"`
		}
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatalf("vehicle: %s", b)
		}
		if v.Cover == nil {
			return 0
		}
		return *v.Cover
	}
	mustUpload(t, c, veh, "receipt", nil)
	mustUpload(t, c, veh, "photo", map[string]string{"service_record_id": fmt.Sprint(rec)})
	if got := cover(); got != 0 {
		t.Fatalf("a receipt or record photo became the cover: %d", got)
	}
	first := mustUpload(t, c, veh, "photo", nil)
	if got := cover(); got != first {
		t.Fatalf("cover is %d, want the first photo %d", got, first)
	}
	second := mustUpload(t, c, veh, "photo", nil)
	if got := cover(); got != first {
		t.Fatalf("a second photo %d replaced the cover: %d", second, got)
	}
}
