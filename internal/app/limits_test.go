package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// burst runs n requests released at the same moment and counts the statuses.
// The connections are opened first, so the requests really do overlap.
func burst(c *client, n int, fn func(i int) int) map[int]int {
	c.http = &http.Client{Jar: c.http.Jar, Transport: &http.Transport{MaxIdleConns: n, MaxIdleConnsPerHost: n}}
	run := func(f func(i int) int) map[int]int {
		var mu sync.Mutex
		var wg sync.WaitGroup
		res := map[int]int{}
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				st := f(i)
				mu.Lock()
				res[st]++
				mu.Unlock()
			}()
		}
		close(start)
		wg.Wait()
		return res
	}
	run(func(int) int { st, _ := c.do("GET", "/healthz", nil); return st })
	return run(fn)
}

func TestParallelSignInsStayWithinTheLimit(t *testing.T) {
	h := newHarness(t)
	h.user("amy", RoleUser)
	anon := &client{h: h, http: &http.Client{}}
	res := burst(anon, 60, func(i int) int {
		st, _ := anon.do("POST", "/api/auth/login", map[string]string{"username": "amy", "password": fmt.Sprintf("wrong password number %d", i)})
		return st
	})
	if res[401] != 8 || res[429] != 52 {
		t.Errorf("wrong passwords checked: %v, want 8 and the rest refused", res)
	}
	if st, _ := anon.do("POST", "/api/auth/login", map[string]string{"username": "amy", "password": testPassword}); st != 429 {
		t.Errorf("after the burst: %d, want locked", st)
	}
}

func TestParallelSecondFactorCodesStayWithinTheLimit(t *testing.T) {
	h := newHarness(t)
	h.user("amy", RoleUser)
	sealed, err := h.srv.box.Seal("totp", "JBSWY3DPEHPK3PXP")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.srv.db.Write.Exec(`UPDATE users SET mfa_method='totp', totp_secret_enc=? WHERE username='amy'`, sealed); err != nil {
		t.Fatal(err)
	}
	anon := &client{h: h, http: &http.Client{}}
	_, b := anon.do("POST", "/api/auth/login", map[string]string{"username": "amy", "password": testPassword})
	var lr struct {
		Challenge string `json:"challenge"`
	}
	if err := json.Unmarshal(b, &lr); err != nil || lr.Challenge == "" {
		t.Fatalf("no challenge: %s", b)
	}
	burst(anon, 100, func(i int) int {
		// Not six digits, so none can be right by chance.
		st, _ := anon.do("POST", "/api/auth/login/mfa", map[string]string{"challenge": lr.Challenge, "code": fmt.Sprintf("x%05d", i)})
		return st
	})
	var checked int
	if err := h.srv.db.Read.QueryRow(`SELECT count(*) FROM auth_events WHERE event='mfa_fail'`).Scan(&checked); err != nil {
		t.Fatal(err)
	}
	if checked != challengeMaxTry {
		t.Errorf("codes checked: %d, want %d", checked, challengeMaxTry)
	}
}

func TestParallelPasswordRechecksStayWithinTheLimit(t *testing.T) {
	h := newHarness(t)
	admin := h.user("root", RoleAdmin)
	res := burst(admin, 40, func(i int) int {
		st, _ := admin.do("POST", "/api/admin/step-up", map[string]string{"password": fmt.Sprintf("wrong password number %d", i)})
		return st
	})
	if res[429] != 40-6 {
		t.Errorf("statuses: %v, want 6 checked and the rest refused", res)
	}
}

func TestChallengeAttemptsAreCapped(t *testing.T) {
	cs := newChallengeStore()
	id := cs.put(&challenge{kind: "verify_email", userID: 1})
	var mu sync.Mutex
	var wg sync.WaitGroup
	granted := 0
	for range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, ok := cs.attempt(id); ok {
				mu.Lock()
				granted++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if granted != challengeMaxTry {
		t.Errorf("attempts granted: %d, want %d", granted, challengeMaxTry)
	}
}

func TestSignInDoesNotClearTheAddressCount(t *testing.T) {
	h := newHarness(t)
	h.user("amy", RoleUser)
	anon := &client{h: h, http: &http.Client{}}
	try := func(user, pw string) int {
		st, _ := anon.do("POST", "/api/auth/login", map[string]string{"username": user, "password": pw})
		return st
	}
	// The address allows 20 failures. Spread them over names so no one name
	// locks, with good sign-ins in between.
	for i := range 20 {
		if st := try(fmt.Sprintf("guess%d", i), "not the password"); st != 401 {
			t.Fatalf("failure %d: %d", i, st)
		}
		if i < 19 {
			if st := try("amy", testPassword); st != 200 {
				t.Fatalf("good sign-in after %d failures: %d", i+1, st)
			}
		}
	}
	if st := try("amy", testPassword); st != 429 {
		t.Errorf("after 20 failures: %d, want 429", st)
	}
}

func TestSecuringTheAccountRemovesPasskeys(t *testing.T) {
	h := passkeyHarness(t)
	amy, bob := h.user("amy", RoleUser), h.user("bob", RoleUser)
	bk := newSoftKey(t)
	bob.addPasskey(bk)

	const next = "another long passphrase here"
	current := testPassword
	for _, tc := range []struct {
		name string
		path string
		body map[string]any
		kept bool
	}{
		{"sign out others", "/api/account/sessions/revoke-others", map[string]any{"password": testPassword}, false},
		{"sign out others, keep", "/api/account/sessions/revoke-others", map[string]any{"password": testPassword, "remove_passkeys": false}, true},
		{"password change, keep", "/api/account/password", map[string]any{"new_password": next, "remove_passkeys": false}, true},
		{"password change", "/api/account/password", map[string]any{"new_password": testPassword}, false},
	} {
		if _, err := h.srv.db.Write.ExecContext(context.Background(), "DELETE FROM passkeys WHERE user_id = ?", h.userID("amy")); err != nil {
			t.Fatal(err)
		}
		// addPasskey confirms with testPassword, so add it while that is current.
		if current != testPassword {
			if st, b := amy.do("POST", "/api/account/password", map[string]any{"current_password": current, "new_password": testPassword}); st != 204 {
				t.Fatalf("restore password: %d %s", st, b)
			}
			current = testPassword
		}
		k := newSoftKey(t)
		amy.addPasskey(k)
		var body any
		if tc.body != nil {
			if tc.path == "/api/account/password" {
				tc.body["current_password"] = current
				current = tc.body["new_password"].(string)
			}
			body = tc.body
		}
		if st, b := amy.do("POST", tc.path, body); st >= 300 {
			t.Fatalf("%s: %d %s", tc.name, st, b)
		}
		want := 401
		if tc.kept {
			want = 200
		}
		if st, _ := h.passkeyLogin(k); st != want {
			t.Errorf("%s: passkey sign-in %d, want %d", tc.name, st, want)
		}
	}
	if st, _ := h.passkeyLogin(bk); st != 200 {
		t.Errorf("another user's passkey was removed: %d", st)
	}
}

func TestSharersSeeOnlyThisVehiclesUpgradeCategories(t *testing.T) {
	fx := newShareFixture(t)
	owner := fx.c["owner"]
	add := func(car int64, category string) {
		owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/upgrades", car), map[string]any{"category": category, "name": "x", "status": "planned"})
	}
	add(fx.carA, "Wheels")
	add(fx.carA, "Audio")
	add(fx.carA, "Wheels")
	add(fx.carB, "Secret project")
	categories := func(c *client) []string {
		_, b := c.do("GET", fmt.Sprintf("/api/vehicles/%d/upgrades", fx.carA), nil)
		var out struct {
			Categories []string `json:"categories"`
		}
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return out.Categories
	}
	if got := categories(fx.c["viewer"]); !slices.Equal(got, []string{"Audio", "Lighting", "Wheels"}) { // Lighting is from the fixture
		t.Errorf("sharer sees %v", got)
	}
	if got := strings.Join(categories(owner), ","); !strings.Contains(got, "Secret project") {
		t.Errorf("owner lost suggestions from other vehicles: %s", got)
	}
}

func TestDashboardAveragePriceAcrossVolumeUnits(t *testing.T) {
	h := newHarness(t)
	a := h.user("amy", RoleUser)
	v := a.mustID("POST", "/api/vehicles", map[string]any{"make": "A", "model": "B", "odometer_unit": "mi"})
	now := time.Now().Unix()
	for i, f := range []struct {
		unit  string
		price float64
	}{{"gal_us", 3.50}, {"l", 1.00}} {
		if st, b := a.do("POST", fmt.Sprintf("/api/vehicles/%d/fuel", v), map[string]any{"filled_at": now - int64(100-i), "odometer": 1000 + i*200,
			"volume": 10, "price_per_unit": f.price, "volume_unit": f.unit, "is_full": true, "confirm_odometer": true}); st >= 300 {
			t.Fatalf("fill-up: %d %s", st, b)
		}
	}
	_, b := a.do("GET", "/api/dashboard", nil)
	var d struct {
		YTD struct {
			Avg float64 `json:"avg_price_per_unit"`
		} `json:"ytd"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	// Per US gallon: $3.50, and $1.00/L is $3.785.
	if want := (3.50 + 3.785411784) / 2; d.YTD.Avg < want-0.001 || d.YTD.Avg > want+0.001 {
		t.Errorf("average %v, want %v", d.YTD.Avg, want)
	}
}
