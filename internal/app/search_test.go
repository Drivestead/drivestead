package app

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func TestSearch(t *testing.T) {
	fx := newShareFixture(t)
	owner := fx.c["owner"]
	types := fmt.Sprintf("/api/vehicles/%d/service", fx.carA)
	cats := owner.expenses(fx.carA)
	for _, e := range []struct{ category, vendor string }{{"Tolls", "Zephyr bridge"}, {"Insurance", "Zephyr Mutual"}} {
		owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/expenses", fx.carA), map[string]any{
			"category_id": cats.category(t, e.category), "expense_date": "2026-03-03", "amount_cents": 250, "vendor": e.vendor})
	}
	owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/upgrades", fx.carA), map[string]any{
		"category": "Suspension", "name": "Coilovers", "brand": "Zephyr", "status": "installed", "install_date": "2026-02-01"})
	owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/upgrades", fx.carB), map[string]any{
		"category": "Audio", "name": "Zephyr speakers", "status": "planned"})
	var serviceTypes []struct {
		ID int64 `json:"id"`
	}
	_, body := owner.do("GET", "/api/service-types", nil)
	if err := json.Unmarshal(body, &serviceTypes); err != nil || len(serviceTypes) == 0 {
		t.Fatalf("service types: %v %s", err, body)
	}
	owner.mustID("POST", types, map[string]any{
		"service_type_id": serviceTypes[0].ID, "service_date": "2026-04-01", "performed_by": "shop",
		"shop_name": "Corner Garage", "notes": strings.Repeat("long note ", 40) + "squeak from the front left",
		"parts": []map[string]any{{"name": "Sway bar link", "brand": "Zephyr", "part_number": "ZX-99", "quantity": 1}}})

	search := func(actor, q string) searchResponse {
		t.Helper()
		st, body := fx.c[actor].do("GET", "/api/search?q="+url.QueryEscape(q), nil)
		if st != 200 {
			t.Fatalf("%s search %q = %d: %s", actor, q, st, body)
		}
		var out searchResponse
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	kinds := func(r searchResponse) string {
		var k []string
		for _, x := range r.Results {
			k = append(k, x.Type)
		}
		return strings.Join(k, ",")
	}

	// Newest first. The owner sees the private expense and both cars.
	if got := search("owner", "zephyr"); got.Total != 5 {
		t.Errorf("owner: %d results (%s), want 5", got.Total, kinds(got))
	}
	// Shared users see only the shared car, and no private category.
	for _, actor := range []string{"viewer", "logger", "loggerRO"} {
		if got := search(actor, "ZEPHYR"); kinds(got) != "service,expense,upgrade" {
			t.Errorf("%s: %s, want service,expense,upgrade", actor, kinds(got))
		}
	}
	for _, actor := range []string{"stranger", "revoked", "admin"} {
		if got := search(actor, "zephyr"); got.Total != 0 {
			t.Errorf("%s sees %d results", actor, got.Total)
		}
	}
	// Every word must match, across the fields of one record.
	got := search("owner", "squeak zx-99 garage")
	if kinds(got) != "service" || !strings.Contains(got.Results[0].Detail, "squeak") {
		t.Errorf("multi-word: %+v", got)
	}
	if got := search("owner", "squeak coilovers"); got.Total != 0 {
		t.Errorf("words from two records matched: %+v", got)
	}
	// LIKE and pattern characters are plain text.
	if got := search("owner", "%_"); got.Total != 0 {
		t.Errorf("wildcards matched %d", got.Total)
	}
	for _, q := range []string{"", "a", strings.Repeat("a", 101), "a b c d e f g h i"} {
		if st, _ := owner.do("GET", "/api/search?q="+url.QueryEscape(q), nil); st != 400 {
			t.Errorf("q=%q = %d, want 400", q, st)
		}
	}
}

func TestSnippet(t *testing.T) {
	long := strings.Repeat("é ", 200) + "needle " + strings.Repeat("x ", 5)
	got := snippet(long, "needle")
	if !strings.Contains(got, "needle") || !strings.HasPrefix(got, "…") || len([]rune(got)) > snippetRunes+2 {
		t.Errorf("snippet = %q", got)
	}
}
