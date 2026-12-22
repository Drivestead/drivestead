package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"
)

type expenseList struct {
	Access   string `json:"access"`
	Expenses []struct {
		ID           int64  `json:"id"`
		CategoryName string `json:"category_name"`
		ExpenseDate  string `json:"expense_date"`
		AmountCents  int64  `json:"amount_cents"`
		RecurrenceID *int64 `json:"recurrence_id"`
		Recurring    bool   `json:"recurring"`
		CreatedBy    *int64 `json:"created_by"`
		LoggedBy     string `json:"logged_by"`
		CanEdit      bool   `json:"can_edit"`
	} `json:"expenses"`
	Categories []struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Shared bool   `json:"shared"`
	} `json:"categories"`
	Recurrences []struct {
		ID       int64   `json:"id"`
		NextDate *string `json:"next_date"`
	} `json:"recurrences"`
}

func (c *client) expenses(vehicleID int64) expenseList {
	c.h.t.Helper()
	st, b := c.do("GET", fmt.Sprintf("/api/vehicles/%d/expenses", vehicleID), nil)
	if st != 200 {
		c.h.t.Fatalf("list expenses: %d %s", st, b)
	}
	var out expenseList
	if err := json.Unmarshal(b, &out); err != nil {
		c.h.t.Fatal(err)
	}
	return out
}

func (l expenseList) category(t *testing.T, name string) int64 {
	t.Helper()
	for _, c := range l.Categories {
		if c.Name == name {
			return c.ID
		}
	}
	t.Fatalf("category %q not offered", name)
	return 0
}

func pinNow(h *harness, ts string) {
	tm, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		h.t.Fatal(err)
	}
	h.srv.now = func() time.Time { return tm }
}

func TestExpensesCRUDAndIsolation(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	bob := h.user("bob", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Mazda", "model": "MX-5", "odometer_unit": "mi"})

	l := alice.expenses(veh)
	if l.Access != "owner" || len(l.Categories) != len(defaultExpenseCategories) {
		t.Fatalf("new account: access %q, %d categories", l.Access, len(l.Categories))
	}
	ins := l.category(t, "Insurance")
	id := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/expenses", veh), map[string]any{
		"category_id": ins, "expense_date": "2026-03-01", "amount_cents": 61250, "vendor": "Acme Mutual", "odometer": 12000})
	l = alice.expenses(veh)
	if len(l.Expenses) != 1 || l.Expenses[0].AmountCents != 61250 || !l.Expenses[0].CanEdit || l.Expenses[0].LoggedBy != "alice" {
		t.Fatalf("after create: %+v", l.Expenses)
	}
	// The expense odometer counts as a reading.
	_, b := alice.do("GET", fmt.Sprintf("/api/vehicles/%d", veh), nil)
	if !strings.Contains(string(b), `"current_odometer":12000`) {
		t.Errorf("expense odometer not used as current odometer: %s", b)
	}

	// Validation.
	for name, body := range map[string]map[string]any{
		"no date":       {"category_id": ins, "amount_cents": 1},
		"bad date":      {"category_id": ins, "expense_date": "03/01/2026", "amount_cents": 1},
		"negative":      {"category_id": ins, "expense_date": "2026-03-01", "amount_cents": -5},
		"no category":   {"expense_date": "2026-03-01", "amount_cents": 1},
		"huge odometer": {"category_id": ins, "expense_date": "2026-03-01", "amount_cents": 1, "odometer": 99_000_000},
	} {
		if st, b := alice.do("POST", fmt.Sprintf("/api/vehicles/%d/expenses", veh), body); st != 422 {
			t.Errorf("%s: %d %s", name, st, b)
		}
	}

	// Bob's categories can't be used on Alice's entries, and vice versa.
	bobVeh := bob.mustID("POST", "/api/vehicles", map[string]any{"make": "Ford", "model": "F-150", "odometer_unit": "mi"})
	bobIns := bob.expenses(bobVeh).category(t, "Insurance")
	if st, _ := alice.do("POST", fmt.Sprintf("/api/vehicles/%d/expenses", veh), map[string]any{
		"category_id": bobIns, "expense_date": "2026-03-01", "amount_cents": 1}); st != 422 {
		t.Errorf("foreign category accepted: %d", st)
	}

	// Every foreign ID behaves like a missing one.
	if st, _ := bob.do("GET", fmt.Sprintf("/api/vehicles/%d/expenses", veh), nil); st != 404 {
		t.Errorf("bob listed alice's expenses: %d", st)
	}
	if st, _ := bob.do("POST", fmt.Sprintf("/api/vehicles/%d/expenses", veh), map[string]any{
		"category_id": bobIns, "expense_date": "2026-03-01", "amount_cents": 1}); st != 404 {
		t.Errorf("bob added to alice's vehicle: %d", st)
	}
	if st, _ := bob.do("PUT", fmt.Sprintf("/api/expenses/%d", id), map[string]any{
		"category_id": bobIns, "expense_date": "2026-03-01", "amount_cents": 1}); st != 404 {
		t.Errorf("bob edited alice's expense: %d", st)
	}
	if st, _ := bob.do("DELETE", fmt.Sprintf("/api/expenses/%d", id), nil); st != 404 {
		t.Errorf("bob deleted alice's expense: %d", st)
	}
	if st, _ := bob.do("POST", fmt.Sprintf("/api/vehicles/%d/expense-recurrences", veh), map[string]any{
		"category_id": bobIns, "amount_cents": 1, "interval_months": 1, "start_date": "2026-01-01"}); st != 404 {
		t.Errorf("bob added a recurrence to alice's vehicle: %d", st)
	}
	if st, _ := bob.do("PUT", fmt.Sprintf("/api/expense-categories/%d", ins), map[string]any{"name": "x"}); st != 404 {
		t.Errorf("bob renamed alice's category: %d", st)
	}

	// Archived categories stay on old entries but can't be picked for new ones.
	if st, b := alice.do("PUT", fmt.Sprintf("/api/expense-categories/%d", ins), map[string]any{"name": "Insurance", "archived": true}); st != 200 {
		t.Fatalf("archive: %d %s", st, b)
	}
	if st, _ := alice.do("POST", fmt.Sprintf("/api/vehicles/%d/expenses", veh), map[string]any{
		"category_id": ins, "expense_date": "2026-04-01", "amount_cents": 1}); st != 422 {
		t.Errorf("archived category accepted for a new entry: %d", st)
	}
	if st, b := alice.do("PUT", fmt.Sprintf("/api/expenses/%d", id), map[string]any{
		"category_id": ins, "expense_date": "2026-03-02", "amount_cents": 60000}); st != 200 {
		t.Errorf("editing an entry in an archived category: %d %s", st, b)
	}
	// Categories in use can't be deleted out from under entries; names are unique.
	if st, _ := alice.do("POST", "/api/expense-categories", map[string]any{"name": "tolls"}); st != 422 {
		t.Errorf("duplicate category (case-insensitive) accepted: %d", st)
	}

	if st, _ := alice.do("DELETE", fmt.Sprintf("/api/expenses/%d", id), nil); st != 204 {
		t.Errorf("delete: %d", st)
	}
	if n := len(alice.expenses(veh).Expenses); n != 0 {
		t.Errorf("%d expenses left after delete", n)
	}
}

func TestRecurringExpenses(t *testing.T) {
	h := newHarness(t)
	pinNow(h, "2026-04-15T12:00:00Z")
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Honda", "model": "Civic", "odometer_unit": "mi"})
	loan := alice.expenses(veh).category(t, "Loan payment")

	if st, _ := alice.do("POST", fmt.Sprintf("/api/vehicles/%d/expense-recurrences", veh), map[string]any{
		"category_id": loan, "amount_cents": 100, "interval_months": 2, "start_date": "2026-01-31"}); st != 422 {
		t.Errorf("2-month interval accepted: %d", st)
	}
	if st, _ := alice.do("POST", fmt.Sprintf("/api/vehicles/%d/expense-recurrences", veh), map[string]any{
		"category_id": loan, "amount_cents": 100, "interval_months": 1, "start_date": "1901-01-01"}); st != 422 {
		t.Errorf("start date before 1970 accepted: %d", st)
	}
	// Monthly from Jan 31: Jan 31, Feb 28, Mar 31 are due by Apr 15.
	rid := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/expense-recurrences", veh), map[string]any{
		"category_id": loan, "amount_cents": 35000, "interval_months": 1, "start_date": "2026-01-31", "vendor": "Credit Union"})
	l := alice.expenses(veh)
	dates := []string{}
	for _, e := range l.Expenses {
		dates = append(dates, e.ExpenseDate)
		if !e.Recurring || e.RecurrenceID == nil || *e.RecurrenceID != rid {
			t.Errorf("generated entry not linked: %+v", e)
		}
	}
	if strings.Join(dates, ",") != "2026-03-31,2026-02-28,2026-01-31" {
		t.Fatalf("occurrences = %v", dates)
	}
	if len(l.Recurrences) != 1 || l.Recurrences[0].NextDate == nil || *l.Recurrences[0].NextDate != "2026-04-30" {
		t.Fatalf("recurrence next date: %+v", l.Recurrences)
	}

	// A deleted occurrence is not re-created; re-running is idempotent.
	if st, _ := alice.do("DELETE", fmt.Sprintf("/api/expenses/%d", l.Expenses[1].ID), nil); st != 204 {
		t.Fatal("delete occurrence")
	}
	ctx := context.Background()
	for range 2 {
		if err := h.srv.generateRecurringExpenses(ctx, 0); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(alice.expenses(veh).Expenses); n != 2 {
		t.Fatalf("after delete + regenerate: %d entries, want 2", n)
	}

	// Time passes: May 1 makes Apr 30 due.
	pinNow(h, "2026-05-01T12:00:00Z")
	alice = h.login("alice") // sessions idle out after 7 days
	if err := h.srv.generateRecurringExpenses(ctx, 0); err != nil {
		t.Fatal(err)
	}
	l = alice.expenses(veh)
	if len(l.Expenses) != 3 || l.Expenses[0].ExpenseDate != "2026-04-30" {
		t.Fatalf("after a month: %+v", l.Expenses)
	}

	// An end date stops it; the recurrence then reports no next date.
	if st, b := alice.do("PUT", fmt.Sprintf("/api/expense-recurrences/%d", rid), map[string]any{
		"category_id": loan, "amount_cents": 35000, "end_date": "2026-05-15"}); st != 200 {
		t.Fatalf("set end date: %d %s", st, b)
	}
	pinNow(h, "2026-09-01T12:00:00Z")
	alice = h.login("alice") // the old session idled out
	if err := h.srv.generateRecurringExpenses(ctx, 0); err != nil {
		t.Fatal(err)
	}
	l = alice.expenses(veh)
	if len(l.Expenses) != 3 || l.Recurrences[0].NextDate != nil {
		t.Fatalf("after end date: %d entries, next %v", len(l.Expenses), l.Recurrences[0].NextDate)
	}

	// Deleting the recurrence keeps the entries it made.
	if st, _ := alice.do("DELETE", fmt.Sprintf("/api/expense-recurrences/%d", rid), nil); st != 204 {
		t.Fatal("delete recurrence")
	}
	l = alice.expenses(veh)
	if len(l.Expenses) != 3 || len(l.Recurrences) != 0 || l.Expenses[0].RecurrenceID != nil || !l.Expenses[0].Recurring {
		t.Fatalf("after deleting recurrence: %+v / %+v", l.Expenses, l.Recurrences)
	}
}

// The owner's time zone decides when an occurrence is due.
func TestRecurringExpensesUseOwnerTimezone(t *testing.T) {
	h := newHarness(t)
	pinNow(h, "2026-06-01T03:00:00Z") // still May 31 in Los Angeles
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	if _, err := h.srv.db.Write.Exec(`UPDATE users SET timezone = 'America/Los_Angeles' WHERE username = 'alice'`); err != nil {
		t.Fatal(err)
	}
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Kia", "model": "Soul", "odometer_unit": "mi"})
	ins := alice.expenses(veh).category(t, "Insurance")
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/expense-recurrences", veh), map[string]any{
		"category_id": ins, "amount_cents": 9000, "interval_months": 1, "start_date": "2026-06-01"})
	if n := len(alice.expenses(veh).Expenses); n != 0 {
		t.Fatalf("occurrence created before it was due locally: %d", n)
	}
	pinNow(h, "2026-06-01T08:00:00Z")
	if err := h.srv.generateRecurringExpenses(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	if n := len(alice.expenses(veh).Expenses); n != 1 {
		t.Fatalf("occurrence not created once due: %d", n)
	}
}

func TestNextOccurrence(t *testing.T) {
	for _, c := range []struct {
		start    string
		interval int64
		cur      string
		want     string
	}{
		{"2026-01-31", 1, "2026-01-31", "2026-02-28"},
		{"2026-01-31", 1, "2026-02-28", "2026-03-31"}, // no drift after a short month
		{"2026-01-31", 1, "2026-03-31", "2026-04-30"},
		{"2028-01-31", 1, "2028-01-31", "2028-02-29"}, // leap year
		{"2026-08-31", 6, "2026-08-31", "2027-02-28"},
		{"2026-11-15", 3, "2026-11-15", "2027-02-15"},
		{"2024-02-29", 12, "2024-02-29", "2025-02-28"},
		{"2024-02-29", 12, "2027-02-28", "2028-02-29"},
	} {
		got, err := nextOccurrence(c.start, c.interval, c.cur)
		if err != nil || got != c.want {
			t.Errorf("nextOccurrence(%s, %d, %s) = %s, %v; want %s", c.start, c.interval, c.cur, got, err, c.want)
		}
	}
}

func TestDashboardIncludesExpenses(t *testing.T) {
	h := newHarness(t)
	pinNow(h, "2026-06-15T12:00:00Z")
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Toyota", "model": "Tacoma", "odometer_unit": "mi"})
	june1 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).Unix()
	for i, odo := range []int{20_000, 20_300} {
		alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/fuel", veh), map[string]any{
			"filled_at": june1 + int64(i)*86_400, "odometer": odo, "volume": f(10), "price_per_unit": f(3),
			"volume_unit": "gal_us", "is_full": true})
	}
	tolls := alice.expenses(veh).category(t, "Tolls")
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/expenses", veh), map[string]any{
		"category_id": tolls, "expense_date": "2026-06-02", "amount_cents": 3000})

	_, b := alice.do("GET", "/api/dashboard", nil)
	var d struct {
		YTD struct {
			Expense   int64    `json:"expense_cents"`
			Total     int64    `json:"total_cents"`
			CostPerMi *float64 `json:"cost_per_distance"`
		} `json:"ytd"`
		Vehicles []struct {
			Total    *float64 `json:"total_cost_per_distance"`
			Expense  int64    `json:"expense_cents"`
			AllCents int64    `json:"total_cents"`
		} `json:"vehicles"`
		Months []struct {
			Month   string `json:"month"`
			Expense int64  `json:"expense_cents"`
		} `json:"months"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	if d.YTD.Expense != 3000 || d.YTD.Total != 9000 {
		t.Errorf("ytd = %+v", d.YTD)
	}
	// ($60 fuel + $30 tolls) over 300 mi.
	if d.YTD.CostPerMi == nil || math.Abs(*d.YTD.CostPerMi-0.3) > 1e-9 {
		t.Errorf("ytd cost per mile = %v, want 0.3", d.YTD.CostPerMi)
	}
	if len(d.Vehicles) != 1 || d.Vehicles[0].Total == nil || math.Abs(*d.Vehicles[0].Total-0.3) > 1e-9 ||
		d.Vehicles[0].Expense != 3000 || d.Vehicles[0].AllCents != 9000 {
		t.Errorf("vehicle = %+v", d.Vehicles)
	}
	last := d.Months[len(d.Months)-1]
	if last.Month != "2026-06" || last.Expense != 3000 {
		t.Errorf("june bucket = %+v", last)
	}
}

// Sharers see and log only the categories the owner marked shared, and
// change only what they added.
func TestSharedExpenseAccess(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser) // owner
	bob := h.user("bob", RoleUser)     // log access
	carol := h.user("carol", RoleUser) // view access
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Volvo", "model": "V60", "odometer_unit": "mi"})
	for name, level := range map[string]string{"bob": "log", "carol": "view"} {
		admin.setAccess(h.userID(name), map[string]any{"mode": "specific", "grants": []map[string]any{{"vehicle_id": veh, "level": level}}})
	}

	own := alice.expenses(veh)
	ins, tolls := own.category(t, "Insurance"), own.category(t, "Tolls")
	insID := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/expenses", veh), map[string]any{
		"category_id": ins, "expense_date": "2026-03-01", "amount_cents": 50000, "vendor": "SecretInsurer"})
	aliceToll := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/expenses", veh), map[string]any{
		"category_id": tolls, "expense_date": "2026-03-02", "amount_cents": 450})
	path := fmt.Sprintf("/api/vehicles/%d/attachments", veh)
	receipt := func(c *client, expense int64) (int, int64) {
		st, b := c.uploadTo(path, map[string]string{"kind": "receipt", "expense_id": fmt.Sprint(expense)}, pngBytes(t))
		var out struct {
			ID int64 `json:"id"`
		}
		json.Unmarshal(b, &out)
		return st, out.ID
	}
	_, insReceipt := receipt(alice, insID)

	// Bob sees only shared categories, and no recurrences.
	bl := bob.expenses(veh)
	if bl.Access != "log" || len(bl.Expenses) != 1 || bl.Expenses[0].ID != aliceToll || bl.Expenses[0].CanEdit {
		t.Fatalf("bob's view: %+v", bl)
	}
	for _, c := range bl.Categories {
		if !c.Shared {
			t.Errorf("bob offered private category %q", c.Name)
		}
	}
	// Bob can log a toll but not insurance.
	bobToll := bob.mustID("POST", fmt.Sprintf("/api/vehicles/%d/expenses", veh), map[string]any{
		"category_id": tolls, "expense_date": "2026-03-03", "amount_cents": 225})
	if st, _ := bob.do("POST", fmt.Sprintf("/api/vehicles/%d/expenses", veh), map[string]any{
		"category_id": ins, "expense_date": "2026-03-03", "amount_cents": 1}); st != 422 {
		t.Errorf("bob logged insurance: %d", st)
	}
	// Bob changes his own entry, not Alice's; her insurance does not exist for him.
	if st, b := bob.do("PUT", fmt.Sprintf("/api/expenses/%d", bobToll), map[string]any{
		"category_id": tolls, "expense_date": "2026-03-03", "amount_cents": 250}); st != 200 {
		t.Errorf("bob edit own: %d %s", st, b)
	}
	if st, _ := bob.do("PUT", fmt.Sprintf("/api/expenses/%d", bobToll), map[string]any{
		"category_id": ins, "expense_date": "2026-03-03", "amount_cents": 250}); st != 422 {
		t.Errorf("bob moved his entry into a private category: %d", st)
	}
	if st, _ := bob.do("DELETE", fmt.Sprintf("/api/expenses/%d", aliceToll), nil); st != 403 {
		t.Errorf("bob deleted alice's toll: %d", st)
	}
	for _, m := range []string{"PUT", "DELETE"} {
		if st, _ := bob.do(m, fmt.Sprintf("/api/expenses/%d", insID), map[string]any{
			"category_id": tolls, "expense_date": "2026-03-01", "amount_cents": 1}); st != 404 {
			t.Errorf("bob %s on alice's insurance: %d (want 404)", m, st)
		}
	}

	// Receipts on private expenses are invisible to sharers, by list, file,
	// thumbnail, delete and upload.
	for name, c := range map[string]*client{"bob": bob, "carol": carol} {
		for _, q := range []string{"", fmt.Sprintf("?expense_id=%d", insID)} {
			if _, b := c.do("GET", path+q, nil); strings.Contains(string(b), fmt.Sprintf(`"id":%d,`, insReceipt)) {
				t.Errorf("%s list%s shows the private receipt: %s", name, q, b)
			}
		}
		for _, p := range []string{"/api/attachments/%d/file", "/api/attachments/%d/thumb"} {
			if st, _ := c.do("GET", fmt.Sprintf(p, insReceipt), nil); st != 404 {
				t.Errorf("%s fetched private receipt %s: %d", name, p, st)
			}
		}
		if st, _ := c.do("DELETE", fmt.Sprintf("/api/attachments/%d", insReceipt), nil); st != 404 {
			t.Errorf("%s delete private receipt: %d", name, st)
		}
	}
	if st, _ := receipt(bob, insID); st != 404 {
		t.Errorf("bob attached to private expense: %d", st)
	}
	if st, _ := receipt(bob, aliceToll); st != 403 {
		t.Errorf("bob attached to alice's toll: %d", st)
	}
	st, bobReceipt := receipt(bob, bobToll)
	if st != 201 {
		t.Fatalf("bob receipt on own toll: %d", st)
	}
	if st, _ := carol.do("GET", fmt.Sprintf("/api/attachments/%d/file", bobReceipt), nil); st != 200 {
		t.Errorf("carol can't see a shared-category receipt: %d", st)
	}

	// Carol can look but not add.
	cl := carol.expenses(veh)
	if cl.Access != "view" || len(cl.Expenses) != 2 {
		t.Errorf("carol's view: %+v", cl)
	}
	if st, _ := carol.do("POST", fmt.Sprintf("/api/vehicles/%d/expenses", veh), map[string]any{
		"category_id": tolls, "expense_date": "2026-03-03", "amount_cents": 1}); st != 403 {
		t.Errorf("view-only user added an expense: %d", st)
	}

	// Aggregates and exports leave private categories out for sharers.
	for _, p := range []string{"/api/dashboard", "/api/export/expenses"} {
		_, b := bob.do("GET", p, nil)
		if strings.Contains(string(b), "SecretInsurer") || strings.Contains(string(b), "50000") {
			t.Errorf("bob %s leaks insurance: %s", p, b)
		}
	}
	var d struct {
		Vehicles []struct {
			Expense int64 `json:"expense_cents"`
		} `json:"vehicles"`
	}
	_, b := bob.do("GET", "/api/dashboard", nil)
	json.Unmarshal(b, &d)
	if len(d.Vehicles) != 1 || d.Vehicles[0].Expense != 700 {
		t.Errorf("bob's dashboard expenses: %s", b)
	}

	// Alice sees everything, including who added what, and can change it.
	al := alice.expenses(veh)
	if len(al.Expenses) != 3 {
		t.Fatalf("alice sees %d", len(al.Expenses))
	}
	for _, e := range al.Expenses {
		want := "alice"
		if e.ID == bobToll {
			want = "bob"
		}
		if !e.CanEdit || e.LoggedBy != want {
			t.Errorf("alice's view of %d: %+v", e.ID, e)
		}
	}
	// Making a category private hides it, and its receipts, at once.
	if st, _ := alice.do("PUT", fmt.Sprintf("/api/expense-categories/%d", tolls), map[string]any{"name": "Tolls", "shared": false}); st != 200 {
		t.Fatal("unshare category")
	}
	if n := len(bob.expenses(veh).Expenses); n != 0 {
		t.Errorf("bob still sees %d entries in an unshared category", n)
	}
	if st, _ := bob.do("DELETE", fmt.Sprintf("/api/expenses/%d", bobToll), nil); st != 404 {
		t.Errorf("bob deleted his entry in an unshared category: %d", st)
	}
	if st, _ := bob.do("GET", fmt.Sprintf("/api/attachments/%d/file", bobReceipt), nil); st != 404 {
		t.Errorf("bob fetched a receipt in an unshared category: %d", st)
	}
}

func (c *client) uploadTo(path string, fields map[string]string, data []byte) (int, []byte) {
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

func TestExpenseReceipts(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	bob := h.user("bob", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "BMW", "model": "330i", "odometer_unit": "mi"})
	veh2 := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "BMW", "model": "X3", "odometer_unit": "mi"})
	wash := alice.expenses(veh).category(t, "Car wash")
	exp := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/expenses", veh), map[string]any{
		"category_id": wash, "expense_date": "2026-03-01", "amount_cents": 1500})
	bobVeh := bob.mustID("POST", "/api/vehicles", map[string]any{"make": "Audi", "model": "A4", "odometer_unit": "mi"})

	path := fmt.Sprintf("/api/vehicles/%d/attachments", veh)
	st, b := alice.uploadTo(path, map[string]string{"kind": "receipt", "expense_id": fmt.Sprint(exp)}, pngBytes(t))
	if st != 201 {
		t.Fatalf("upload: %d %s", st, b)
	}
	var att struct {
		ID        int64  `json:"id"`
		ExpenseID *int64 `json:"expense_id"`
	}
	json.Unmarshal(b, &att)
	if att.ExpenseID == nil || *att.ExpenseID != exp {
		t.Fatalf("attachment not linked: %s", b)
	}
	// Wrong vehicle, other user's expense, two parents.
	if st, _ := alice.uploadTo(fmt.Sprintf("/api/vehicles/%d/attachments", veh2), map[string]string{"kind": "receipt", "expense_id": fmt.Sprint(exp)}, pngBytes(t)); st != 404 {
		t.Errorf("receipt attached via another vehicle: %d", st)
	}
	if st, _ := bob.uploadTo(fmt.Sprintf("/api/vehicles/%d/attachments", bobVeh), map[string]string{"kind": "receipt", "expense_id": fmt.Sprint(exp)}, pngBytes(t)); st != 404 {
		t.Errorf("bob attached to alice's expense: %d", st)
	}
	if st, _ := alice.uploadTo(path, map[string]string{"kind": "receipt", "expense_id": fmt.Sprint(exp), "upgrade_id": "1"}, pngBytes(t)); st != 400 {
		t.Errorf("two parents accepted: %d", st)
	}
	// The database refuses a mismatched link even if a handler bug allowed one.
	if _, err := h.srv.db.Write.Exec(`UPDATE attachments SET vehicle_id = ? WHERE id = ?`, veh2, att.ID); err == nil {
		t.Error("trigger allowed an expense receipt on another vehicle")
	}
	if _, err := h.srv.db.Write.Exec(`UPDATE attachments SET is_cover = 1 WHERE id = ?`, att.ID); err == nil {
		t.Error("trigger allowed an expense receipt as cover")
	}
	if st, _ := alice.do("POST", fmt.Sprintf("/api/attachments/%d/cover", att.ID), map[string]any{}); st != 400 {
		t.Errorf("expense receipt set as cover: %d", st)
	}
	_, b = alice.do("GET", fmt.Sprintf("%s?expense_id=%d", path, exp), nil)
	if !strings.Contains(string(b), fmt.Sprintf(`"id":%d`, att.ID)) {
		t.Errorf("expense filter: %s", b)
	}
	// Deleting the expense deletes its receipt.
	if st, _ := alice.do("DELETE", fmt.Sprintf("/api/expenses/%d", exp), nil); st != 204 {
		t.Fatal("delete expense")
	}
	if st, _ := alice.do("GET", fmt.Sprintf("/api/attachments/%d/file", att.ID), nil); st != 404 {
		t.Errorf("receipt survived its expense: %d", st)
	}
}

func TestExpenseCSVExport(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	bob := h.user("bob", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Jeep", "model": "Wrangler", "odometer_unit": "mi"})
	park := alice.expenses(veh).category(t, "Parking")
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/expenses", veh), map[string]any{
		"category_id": park, "expense_date": "2026-03-01", "amount_cents": 1205, "vendor": "=HYPERLINK(\"x\")"})
	st, b := alice.do("GET", "/api/export/expenses", nil)
	if st != 200 {
		t.Fatalf("export: %d", st)
	}
	out := string(b)
	if !strings.HasPrefix(out, "id,vehicle_id,vehicle,date,category,amount") || !strings.Contains(out, ",2026-03-01,Parking,12.05,") {
		t.Errorf("csv:\n%s", out)
	}
	if !strings.Contains(out, `'=HYPERLINK`) {
		t.Errorf("formula not neutralised:\n%s", out)
	}
	_, b = bob.do("GET", "/api/export/expenses", nil)
	if strings.Count(string(b), "\n") != 1 {
		t.Errorf("bob's export has alice's rows:\n%s", b)
	}
}
