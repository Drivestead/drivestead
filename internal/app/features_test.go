package app

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/Drivestead/drivestead/internal/db/store"
)

func TestHiddenFeatures(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)

	want := func(names ...string) {
		t.Helper()
		// Everyone gets the same list, whoever set it.
		for who, c := range map[string]interface {
			do(string, string, any) (int, []byte)
		}{"admin": admin, "alice": alice} {
			st, b := c.do("GET", "/api/auth/me", nil)
			var me struct {
				Hidden []string `json:"hidden_features"`
			}
			if err := json.Unmarshal(b, &me); st != http.StatusOK || err != nil {
				t.Fatalf("me: %d %s", st, b)
			}
			if me.Hidden == nil || !slices.Equal(me.Hidden, names) {
				t.Errorf("%s: hidden %v, want %v", who, me.Hidden, names)
			}
		}
	}
	put := func(name string, shown bool) {
		t.Helper()
		if st, b := admin.do("PUT", "/api/admin/settings/features", map[string]any{"name": name, "shown": shown}); st != http.StatusOK {
			t.Fatalf("put %s: %d %s", name, st, b)
		}
	}

	want()
	put("reports", false)
	put("insights", false)
	put("insights", false) // no change, no second audit entry
	want("insights", "reports")

	// Hidden is not closed: the pages keep their data.
	for _, path := range []string{"/api/reports", "/api/warranties"} {
		if st, b := alice.do("GET", path, nil); st != http.StatusOK {
			t.Errorf("%s: %d %s", path, st, b)
		}
	}

	put("insights", true)
	want("reports")
	var n int
	if err := h.srv.db.Read.QueryRow("SELECT count(*) FROM auth_events WHERE event IN ('feature_hidden', 'feature_shown')").Scan(&n); err != nil || n != 3 {
		t.Errorf("audit entries: %d %v, want 3", n, err)
	}

	if st, _ := alice.do("PUT", "/api/admin/settings/features", map[string]any{"name": "photos", "shown": false}); st != http.StatusForbidden {
		t.Errorf("a user changed it: %d", st)
	}
	for _, bad := range []map[string]any{{"name": "settings", "shown": false}, {"name": "admin", "shown": false}, {"name": "photos"}} {
		if st, _ := admin.do("PUT", "/api/admin/settings/features", bad); st != http.StatusBadRequest {
			t.Errorf("%v: %d, want 400", bad, st)
		}
	}
	want("reports")

	// A value from another version, or a broken one, never blocks sign-in.
	set := func(v string) {
		t.Helper()
		if err := h.srv.db.W.SetSystemSetting(context.Background(), store.SetSystemSettingParams{Key: settingHiddenFeatures, Value: v}); err != nil {
			t.Fatal(err)
		}
	}
	set(`["photos","something_new"]`)
	want("photos")
	set(`broken`)
	want()
	put("photos", false)
	want("photos")
}
