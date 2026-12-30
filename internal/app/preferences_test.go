package app

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestHideArchivedPreference(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice", RoleUser)
	bob := h.user("bob", RoleUser)
	prefs := func() map[string]any {
		return map[string]any{"distance_unit": "mi", "volume_unit": "gal_us", "economy_unit": "mpg_us", "currency": "USD",
			"timezone": "UTC", "fuel_tracking": "odometer", "notify_email": true,
			"reminder_lead_distance": 500, "reminder_lead_days": 14, "reminder_overdue_distance": 0, "reminder_overdue_days": 0}
	}
	put := func(in map[string]any, want bool) {
		t.Helper()
		st, b := alice.do("PUT", "/api/account/preferences", in)
		var u struct {
			Hide *bool `json:"hide_archived"`
		}
		if err := json.Unmarshal(b, &u); st != http.StatusOK || err != nil || u.Hide == nil || *u.Hide != want {
			t.Fatalf("want %v: %d %s", want, st, b)
		}
	}
	put(prefs(), false) // off until chosen
	on := prefs()
	on["hide_archived"] = true
	put(on, true)
	put(prefs(), true) // a page from before the setting doesn't clear it

	var me struct {
		User struct {
			Hide bool `json:"hide_archived"`
		} `json:"user"`
	}
	if _, b := bob.do("GET", "/api/auth/me", nil); json.Unmarshal(b, &me) != nil || me.User.Hide {
		t.Errorf("bob got alice's choice: %s", b)
	}
	off := prefs()
	off["hide_archived"] = false
	put(off, false)
}

func TestHomeVehiclesPreference(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice", RoleUser)
	bob := h.user("bob", RoleUser)
	put := func(style any, wantStatus int, want string) {
		t.Helper()
		in := map[string]any{"distance_unit": "mi", "volume_unit": "gal_us", "economy_unit": "mpg_us", "currency": "USD",
			"timezone": "UTC", "fuel_tracking": "odometer", "notify_email": true,
			"reminder_lead_distance": 500, "reminder_lead_days": 14, "reminder_overdue_distance": 0, "reminder_overdue_days": 0}
		if style != nil {
			in["home_vehicles"] = style
		}
		st, b := alice.do("PUT", "/api/account/preferences", in)
		var u struct {
			Style string `json:"home_vehicles"`
		}
		if err := json.Unmarshal(b, &u); st != wantStatus || err != nil || u.Style != want {
			t.Fatalf("%v: %d %s", style, st, b)
		}
	}
	put(nil, http.StatusOK, "road") // until chosen
	for _, style := range []string{"bars", "photos", "table"} {
		put(style, http.StatusOK, style)
	}
	put(nil, http.StatusOK, "table") // a page from before the setting doesn't reset it
	put("carousel", http.StatusUnprocessableEntity, "")
	put(nil, http.StatusOK, "table")

	var me struct {
		User struct {
			Style string `json:"home_vehicles"`
		} `json:"user"`
	}
	if _, b := bob.do("GET", "/api/auth/me", nil); json.Unmarshal(b, &me) != nil || me.User.Style != "road" {
		t.Errorf("bob got alice's choice: %s", b)
	}
}
