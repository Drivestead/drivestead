package app

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Drivestead/drivestead/internal/db/store"
)

func TestAuditRetentionAndSizeLimit(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	now := h.srv.now()
	add := func(event string, daysAgo, n int) {
		t.Helper()
		err := h.srv.db.Tx(ctx, func(q *store.Queries) error {
			for range n {
				if err := q.InsertAuthEvent(ctx, store.InsertAuthEventParams{Event: event, CreatedAt: now.AddDate(0, 0, -daysAgo).Unix()}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	count := func(event string) (n int) {
		t.Helper()
		if err := h.srv.db.Read.QueryRow("SELECT count(*) FROM auth_events WHERE event = ?", event).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	put := func(days, max int, dry bool) int {
		t.Helper()
		st, b := admin.do("PUT", "/api/admin/audit/settings", map[string]any{"retention_days": days, "max_entries": max, "dry_run": dry})
		var out struct {
			Removed int `json:"removed"`
		}
		if err := json.Unmarshal(b, &out); st != http.StatusOK || err != nil {
			t.Fatalf("put: %d %s", st, b)
		}
		return out.Removed
	}

	// The default is one year, with no size limit.
	add("old_login", 400, 1)
	add("half_year_login", 200, 1)
	h.srv.pruneAuditLog(ctx)
	if count("old_login") != 0 || count("half_year_login") != 1 {
		t.Fatal("default retention")
	}

	if st, _ := alice.do("PUT", "/api/admin/audit/settings", map[string]any{"retention_days": 90, "max_entries": 0}); st != http.StatusForbidden {
		t.Errorf("user changed settings: %d", st)
	}
	if st, _ := admin.do("PUT", "/api/admin/audit/settings", map[string]any{"retention_days": 1, "max_entries": 0}); st != http.StatusBadRequest {
		t.Errorf("one-day retention: %d", st)
	}
	if n := put(90, 0, true); n != 1 || count("half_year_login") != 1 || count("audit_settings_changed") != 0 {
		t.Fatalf("dry run changed something: %d", n)
	}
	if n := put(90, 0, false); n != 1 || count("half_year_login") != 0 || count("audit_settings_changed") != 1 {
		t.Fatalf("shorter retention: %d", n)
	}

	// Size: plain changes go first, then deletions, then old security events.
	// Recent security events stay even if that leaves the log over the limit.
	add("fuel.create", 1, 9990)
	add("fuel.delete", 2, 20)
	add("recent_fail", 1, 30)
	put(365, 10_000, false)
	if count("recent_fail") != 30 || count("fuel.delete") != 20 || count("fuel.create") >= 9990 {
		t.Errorf("trim order: %d %d %d", count("recent_fail"), count("fuel.delete"), count("fuel.create"))
	}
	add("flood_fail", 1, 10_100)
	h.srv.pruneAuditLog(ctx)
	if count("flood_fail") != 10_100 || count("recent_fail") != 30 || count("fuel.create") != 0 || count("fuel.delete") != 0 {
		t.Errorf("protected events: %d %d %d", count("flood_fail"), count("recent_fail"), count("fuel.create"))
	}
	st, b := admin.do("GET", "/api/admin/audit/settings", nil)
	var got struct {
		Blocked bool `json:"limit_blocked"`
	}
	if err := json.Unmarshal(b, &got); st != http.StatusOK || err != nil || !got.Blocked {
		t.Errorf("settings: %d %s", st, b)
	}
}
