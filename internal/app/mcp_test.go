package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Drivestead/drivestead/internal/auth"
)

// assistant turns AI assistant access on and makes a key for userID.
func assistant(t *testing.T, admin *client, userID int64) string {
	t.Helper()
	if st, b := admin.do("PUT", "/api/admin/settings/mcp", map[string]bool{"enabled": true}); st != 200 {
		t.Fatalf("enable: %d %s", st, b)
	}
	return newKey(t, admin, map[string]any{"name": "ai", "scope": "read", "user_id": userID, "expires_in_days": 30, "assistant": true})
}

func newKey(t *testing.T, admin *client, body map[string]any) string {
	t.Helper()
	st, b := admin.do("POST", "/api/admin/api-keys", body)
	var k apiKeyDTO
	json.Unmarshal(b, &k)
	if st != 201 || k.Key == "" {
		t.Fatalf("key: %d %s", st, b)
	}
	return k.Key
}

type bearerTransport struct{ key string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.key)
	return http.DefaultTransport.RoundTrip(r)
}

func connect(t *testing.T, h *harness, key, version string) *mcp.ClientSession {
	t.Helper()
	cl := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	var opts *mcp.ClientSessionOptions
	if version != "" {
		opts = &mcp.ClientSessionOptions{ProtocolVersion: version}
	}
	s, err := cl.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: h.url + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{key}},
		DisableStandaloneSSE: true,
	}, opts)
	if err != nil {
		t.Fatalf("connect %q: %v", version, err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// call runs a tool and returns its JSON text and whether it failed.
func call(t *testing.T, s *mcp.ClientSession, tool string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return err.Error(), true
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String(), res.IsError
}

const listTools = `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`

// post sends a raw MCP request.
func (h *harness) post(t *testing.T, key, body string, mutate func(*http.Request)) (int, string, http.Header) {
	t.Helper()
	r, _ := http.NewRequest("POST", h.url+"/mcp", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	if mutate != nil {
		mutate(r)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header
}

func TestMCPToolsFollowSharing(t *testing.T) {
	fx := newShareFixture(t)
	h, admin, owner := fx.h, fx.c["admin"], fx.c["owner"]

	// Text a person could type, with hidden tag characters and a control
	// character, on the shared car.
	owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/upgrades", fx.carA), map[string]any{
		"category": "Lighting", "name": "Bar\U000E0041\u200b\u202e", "status": "installed", "cost_cents": 2500,
		"install_date": "2026-03-01", "notes": strings.Repeat("n", 600)})

	// Expenses: the owner's private one stays private, a shared one shows.
	var cats struct {
		Categories []expenseCategoryOption `json:"categories"`
	}
	_, b := owner.do("GET", fmt.Sprintf("/api/vehicles/%d/expenses", fx.carA), nil)
	json.Unmarshal(b, &cats)
	seen := map[bool]bool{}
	for _, cat := range cats.Categories {
		if seen[cat.Shared] {
			continue
		}
		seen[cat.Shared] = true
		vendor := map[bool]string{true: "OpenTollCo", false: "SecretInsurer"}[cat.Shared]
		if st, b := owner.do("POST", fmt.Sprintf("/api/vehicles/%d/expenses", fx.carA), map[string]any{
			"category_id": cat.ID, "expense_date": "2026-03-02", "amount_cents": 777, "vendor": vendor}); st != 201 {
			t.Fatalf("expense: %d %s", st, b)
		}
	}
	if !seen[true] || !seen[false] {
		t.Fatal("need a shared and a private category")
	}

	for _, version := range []string{"", "2025-06-18", "2025-03-26"} {
		t.Run("protocol "+version, func(t *testing.T) {
			s := connect(t, h, assistant(t, admin, fx.ids["viewer"]), version)
			tools, err := s.ListTools(context.Background(), nil)
			if err != nil || len(tools.Tools) != 8 {
				t.Fatalf("tools: %v %v", tools, err)
			}
			for _, tl := range tools.Tools {
				if tl.Annotations == nil || !tl.Annotations.ReadOnlyHint {
					t.Errorf("%s is not marked read-only", tl.Name)
				}
			}
			var all strings.Builder
			for _, c := range []struct {
				tool string
				args map[string]any
			}{
				{"list_vehicles", nil},
				{"get_upcoming_service", nil},
				{"get_costs", map[string]any{"from": "2000-01-01"}},
				{"list_fill_ups", map[string]any{"vehicle_id": fx.carA}},
				{"list_service_records", map[string]any{"vehicle_id": fx.carA}},
				{"list_upgrades", map[string]any{"vehicle_id": fx.carA}},
				{"list_expenses", map[string]any{"vehicle_id": fx.carA}},
				{"list_warranties", nil},
			} {
				out, failed := call(t, s, c.tool, c.args)
				if failed {
					t.Fatalf("%s: %s", c.tool, out)
				}
				all.WriteString(out)
			}
			got := all.String()
			if !strings.Contains(got, "SharedCivic") || !strings.Contains(got, "OpenTollCo") {
				t.Error("the shared car or shared expense is missing")
			}
			for _, secret := range []string{"Secret", "SHAREDVIN1", "1234567", "12345.67", "2020-01-02", "POL-A",
				"owner", "logger", "\U000E0041", "\u200b", "\u202e", strings.Repeat("n", mcpMaxNotes+1)} {
				// "owner" and "logger" are user names; "access":"view" is fine.
				if strings.Contains(got, secret) {
					t.Errorf("leaked %q in %s", secret, truncate(got, 4000))
				}
			}
			// The private car doesn't exist for this key.
			for _, tool := range []string{"list_fill_ups", "list_service_records", "list_upgrades", "list_expenses", "get_upcoming_service", "list_warranties", "get_costs"} {
				out, failed := call(t, s, tool, map[string]any{"vehicle_id": fx.carB})
				if !failed || strings.Contains(out, "Secret") {
					t.Errorf("%s on the private car: failed=%v %s", tool, failed, out)
				}
			}
		})
	}

	// A user whose access was taken away sees nothing.
	s := connect(t, h, assistant(t, admin, fx.ids["revoked"]), "")
	if out, failed := call(t, s, "list_fill_ups", map[string]any{"vehicle_id": fx.carA}); !failed {
		t.Errorf("revoked: %s", out)
	}
	if out, _ := call(t, s, "list_vehicles", nil); strings.Contains(out, "Civic") {
		t.Errorf("revoked: %s", out)
	}
}

func TestMCPNullArguments(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	s := connect(t, h, assistant(t, admin, h.userID("admin")), "")
	if text, failed := call(t, s, "list_vehicles", map[string]any{"vehicle_id": nil}); failed {
		t.Fatalf("a null argument should be ignored: %s", text)
	}
	if text, failed := call(t, s, "list_vehicles", map[string]any{"vehicle_id": 1}); !failed {
		t.Fatalf("an argument with a value must still be checked: %s", text)
	}
}

func TestMCPCostsAndPaging(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	car := admin.mustID("POST", "/api/vehicles", map[string]any{"year": 2020, "make": "Test", "model": "Car", "odometer_unit": "mi"})
	for i := 1; i <= 3; i++ {
		mustNested(t, admin, "POST", fmt.Sprintf("/api/vehicles/%d/service", car), map[string]any{
			"service_type_id": firstServiceType(t, admin, ""), "service_date": fmt.Sprintf("2025-0%d-10", i),
			"performed_by": "diy", "cost_cents": 1000 * i}, "record")
	}
	admin.mustID("POST", fmt.Sprintf("/api/vehicles/%d/upgrades", car), map[string]any{"category": "x", "name": "later", "status": "planned", "cost_cents": 99999})
	s := connect(t, h, assistant(t, admin, h.userID("admin")), "")

	out, failed := call(t, s, "get_costs", map[string]any{"from": "2025-02-01", "to": "2025-12-31"})
	var costs struct {
		Total mcpCostLine `json:"total"`
	}
	json.Unmarshal([]byte(out), &costs)
	if failed || costs.Total.Service != 50 || costs.Total.Total != 50 {
		t.Errorf("costs: %s", out)
	}
	out, _ = call(t, s, "list_service_records", map[string]any{"vehicle_id": car, "limit": 1, "offset": 1})
	if !strings.Contains(out, "2025-02-10") || strings.Contains(out, "2025-03-10") || !strings.Contains(out, `"total_matching":3`) || !strings.Contains(out, `"more":true`) {
		t.Errorf("page: %s", out)
	}
	for _, bad := range []map[string]any{
		{"vehicle_id": car, "limit": -1}, {"vehicle_id": car, "offset": -5}, {"vehicle_id": car, "from": "yesterday"},
		{"vehicle_id": car, "extra": 1}, {"vehicle_id": "1 OR 1=1"}, {},
	} {
		if out, failed := call(t, s, "list_service_records", bad); !failed {
			t.Errorf("%v: %s", bad, out)
		}
	}
	// A huge offset is only an empty page.
	if out, failed := call(t, s, "list_service_records", map[string]any{"vehicle_id": car, "offset": 1 << 62}); failed || !strings.Contains(out, `"rows":[]`) {
		t.Errorf("offset: %s", out)
	}

	// Reads are in the audit log once, without the data.
	_, b := admin.do("GET", "/api/admin/audit?event=assistant.read", nil)
	if !strings.Contains(string(b), `via API key \"ai\": get_costs`) || strings.Count(string(b), "list_service_records") != 1 {
		t.Errorf("audit: %s", b)
	}
}

func TestMCPKeysAndSwitches(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	me := h.userID("admin")

	// Off by default.
	apiKey := newKey(t, admin, map[string]any{"name": "rest", "scope": "write", "user_id": me, "expires_in_days": 30})
	early := newKey(t, admin, map[string]any{"name": "early", "scope": "read", "user_id": me, "expires_in_days": 30, "assistant": true})
	if st, _, _ := h.post(t, early, listTools, nil); st != 403 {
		t.Fatalf("while off: %d", st)
	}
	key := assistant(t, admin, me)
	if st, b, _ := h.post(t, key, listTools, nil); st != 200 || !strings.Contains(b, "list_vehicles") {
		t.Fatalf("list: %d %s", st, b)
	}

	// The two kinds of key don't cross over, with both doors open.
	admin.do("PUT", "/api/admin/settings/api", map[string]bool{"enabled": true})
	if st, _, _ := h.post(t, apiKey, listTools, nil); st != 401 {
		t.Errorf("API key on /mcp: %d", st)
	}
	rest := func(k string) int {
		st, _ := (&client{h: h, bearer: k}).do("GET", "/api/vehicles", nil)
		return st
	}
	if st := rest(apiKey); st != 200 {
		t.Fatalf("API key on REST: %d", st)
	}
	prefix, secret, _ := strings.Cut(strings.TrimPrefix(key, "vet_"), "_")
	for _, k := range []string{key, "vet_" + prefix + "_assistant" + secret, "vet_" + prefix + `_assistant\x00` + secret, "vet_" + prefix + "_assistant:" + secret} {
		if st := rest(k); st != 401 {
			t.Errorf("assistant key on REST: %d", st)
		}
	}
	// Even a row that lost its mark is refused, by the hash.
	if _, err := h.srv.db.Write.Exec(`DELETE FROM assistant_keys`); err != nil {
		t.Fatal(err)
	}
	if st := rest(key); st != 401 {
		t.Errorf("unmarked assistant key on REST: %d", st)
	}

	if st, b := admin.do("POST", "/api/admin/api-keys", map[string]any{"name": "w", "scope": "write", "user_id": me, "expires_in_days": 30, "assistant": true}); st != 422 {
		t.Errorf("writing assistant key: %d %s", st, b)
	}

	// A signed-in browser session is not enough.
	if st, _ := admin.do("POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}); st != 401 {
		t.Errorf("session on /mcp: %d", st)
	}

	// Disabled, revoked, expired: refused on the next request.
	h.srv.loginIPLimiter = auth.NewLimiter(1000, 1, 1)
	// Disabling the user comes last: the admin can't make keys after it.
	for _, c := range []struct{ name, change string }{
		{"revoked", `UPDATE api_keys SET revoked_at = 1`},
		{"expired", `UPDATE api_keys SET expires_at = 1`},
		{"disabled", `UPDATE users SET disabled_at = 1`},
	} {
		k := assistant(t, admin, me)
		if st, _, _ := h.post(t, k, listTools, nil); st != 200 {
			t.Fatalf("before %s: %d", c.name, st)
		}
		if _, err := h.srv.db.Write.Exec(c.change); err != nil {
			t.Fatal(err)
		}
		if st, b, _ := h.post(t, k, listTools, nil); st != 401 || !strings.Contains(b, c.name) {
			t.Errorf("%s: %d %s", c.name, st, b)
		}
	}
}

func TestMCPRequestGuards(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	key := assistant(t, admin, h.userID("admin"))
	h.srv.mcp.limiter = auth.NewRateLimiter(1000, 1000)

	for name, c := range map[string]struct {
		key, body string
		mutate    func(*http.Request)
		want      int
	}{
		"no key":        {"", listTools, nil, 401},
		"wrong key":     {"vet_abcdefgh_" + strings.Repeat("x", 43), listTools, nil, 401},
		"not bearer":    {"", listTools, func(r *http.Request) { r.SetBasicAuth("a", key) }, 401},
		"two keys":      {key, listTools, func(r *http.Request) { r.Header.Add("Authorization", "Bearer other") }, 401},
		"key in URL":    {"", listTools, func(r *http.Request) { r.URL.RawQuery = "access_token=" + key }, 400},
		"any query":     {key, listTools, func(r *http.Request) { r.URL.RawQuery = "a=1" }, 400},
		"other origin":  {key, listTools, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, 403},
		"null origin":   {key, listTools, func(r *http.Request) { r.Header.Set("Origin", "null") }, 403},
		"own origin":    {key, listTools, func(r *http.Request) { r.Header.Set("Origin", h.origin) }, 200},
		"other host":    {key, listTools, func(r *http.Request) { r.Host = "evil.example" }, 403},
		"batch":         {key, "[" + listTools + "," + listTools + "]", nil, 400},
		"spaced batch":  {key, " \n\t[" + listTools + "]", nil, 400},
		"too big":       {key, strings.Repeat(" ", mcpMaxBody) + listTools, nil, 413},
		"not JSON type": {key, listTools, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, 415},
		"GET":           {key, "", func(r *http.Request) { r.Method = "GET" }, 405},
		"DELETE":        {key, "", func(r *http.Request) { r.Method = "DELETE" }, 405},
	} {
		h.srv.loginIPLimiter = auth.NewLimiter(1000, 1, 1)
		st, b, hdr := h.post(t, c.key, c.body, c.mutate)
		if st != c.want {
			t.Errorf("%s: %d, want %d: %s", name, st, c.want, b)
		}
		if st == 401 && !strings.HasPrefix(hdr.Get("WWW-Authenticate"), "Bearer ") {
			t.Errorf("%s: no challenge", name)
		}
		if hdr.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s: CORS header", name)
		}
	}

	// Only the methods for reading are served.
	for _, m := range []string{"resources/list", "prompts/list", "logging/setLevel", "subscriptions/listen", "completion/complete"} {
		st, b, _ := h.post(t, key, `{"jsonrpc":"2.0","id":1,"method":"`+m+`","params":{}}`, nil)
		if !strings.Contains(b, `"error"`) && st == 200 {
			t.Errorf("%s: %d %s", m, st, b)
		}
		if strings.Contains(b, `"result"`) {
			t.Errorf("%s was served: %s", m, b)
		}
	}

	// Failed guesses lock the network out.
	h.srv.loginIPLimiter = auth.NewLimiter(3, 1e12, 1e12)
	for range 3 {
		h.post(t, "vet_abcdefgh_"+strings.Repeat("y", 43), listTools, nil)
	}
	if st, _, _ := h.post(t, key, listTools, nil); st != 429 {
		t.Errorf("after guessing: %d", st)
	}

	// One key can't go on for ever.
	h.srv.loginIPLimiter = auth.NewLimiter(1000, 1, 1)
	h.srv.mcp.limiter = auth.NewRateLimiter(1, 2)
	var last int
	for range 3 {
		last, _, _ = h.post(t, key, listTools, nil)
	}
	if last != 429 {
		t.Errorf("rate limit: %d", last)
	}
}

// A panic in a tool must not take the app down.
func TestMCPToolPanic(t *testing.T) {
	h := newHarness(t)
	server := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "1"}, nil)
	addMCPTool(server, &mcpCall{s: h.srv}, "boom", "Boom", "panics", func(context.Context, mcpNoArgs) (any, error) { panic("boom") })
	ct, st := mcp.NewInMemoryTransports()
	ss, err := server.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if out, failed := call(t, cs, "boom", nil); !failed || !strings.Contains(out, "internal error") {
		t.Errorf("panic: %v %s", failed, out)
	}
}
