import { describe, expect, it } from "vitest";
import {
  expenseBody, fillUpBody, recurrenceBody, reminderBody, reminderWindows, serviceBody, upgradeBody, vehicleBody, warrantyBody,
} from "./payloads";

// What each form sends for numbers typed with commas, and that unreadable text
// stops the form instead of being sent as nothing.

const part = { name: "Filter", brand: "", part_number: "", quantity: "2", unit_cost: "1,100.25" };
const service = {
  service_date: "2026-01-01", odometer: "16,300", performed_by: "diy" as const, shop_name: "", cost: "1,234.50",
  notes: "", parts: [part], complete_reminders: true, kind: "maintenance" as const,
};
const expense = { expense_date: "2026-01-01", amount: "1,200", odometer: "16,300", vendor: "", notes: "", repeat: "", end_date: "" };
const upgrade = {
  category: "c", name: "n", brand: "", part_number: "", cost: "2,000", status: "removed",
  install_date: "2026-01-01", install_odometer: "1,000", removed_date: "2026-02-01", removed_odometer: "2,000", notes: "",
};
const reminder = {
  title: "t", service_type_id: "", due_mode: "either", due_odometer: "60,000", due_date: "2027-01-01",
  interval_distance: "5,000", interval_months: "6", notes: "",
};
const vehicle = {
  year: "2019", make: "Sample", model: "Pickup", trim: "", vin: "", plate: "", odometer_unit: "mi",
  purchase_date: "", purchase_price: "28,500", purchase_odometer: "1,200", notes: "", archived: false,
};
const fill = {
  odometer: "16,250", trip_distance: "1,050", volume: "12,5", price_per_unit: "3,459", total_cost: "1,043.24",
  volume_unit: "gal_us", is_full: true, missed_previous: false, unusual_tank: false, station: "", fuel_grade: "", notes: "",
};

describe("form payloads", () => {
  it("fill-up", () => {
    const r = fillUpBody(fill, 100);
    expect(r.errors).toEqual({});
    expect(r.body).toMatchObject({ filled_at: 100, odometer: 16250, trip_distance: 1050, volume: 12.5, price_per_unit: 3.459, total_cost: 1043.24 });
    expect(Object.keys(fillUpBody({ ...fill, odometer: "16k", volume: "ten" }, 0).errors)).toEqual(["odometer", "volume"]);
  });
  it("service and parts", () => {
    const r = serviceBody(service, 7);
    expect(r.errors).toEqual({});
    expect(r.body).toMatchObject({ service_type_id: 7, odometer: 16300, cost_cents: 123450 });
    expect(r.body.parts[0]).toMatchObject({ quantity: 2, unit_cost_cents: 110025 });
    const bad = serviceBody({ ...service, cost: "12..0", odometer: "x", parts: [{ ...part, unit_cost: "?" }] }, 7);
    expect(Object.keys(bad.errors).sort()).toEqual(["cost", "odometer", "parts.0.unit_cost"]);
    expect(serviceBody({ ...service, cost: "", odometer: "", parts: [] }, 7).body).toMatchObject({ cost_cents: 0, odometer: null });
    expect(r.body.repair).toBe(false);
    expect(serviceBody({ ...service, kind: "repair" }, 7).body.repair).toBe(true);
  });
  it("expense and repeating expense", () => {
    expect(expenseBody(expense, 3, false).body).toMatchObject({ amount_cents: 120000, odometer: 16300 });
    expect(expenseBody({ ...expense, repeat: "12" }, 3, true).body).toMatchObject({ amount_cents: 120000, interval_months: 12, start_date: "2026-01-01" });
    expect(Object.keys(expenseBody({ ...expense, amount: "" }, 3, false).errors)).toEqual(["amount"]);
    expect(Object.keys(expenseBody({ ...expense, amount: "about 5" }, 3, false).errors)).toEqual(["amount"]);
    const rec = { category_id: "3", amount: "1,200", end_date: "", vendor: "", notes: "" };
    expect(recurrenceBody(rec).body.amount_cents).toBe(120000);
    expect(recurrenceBody({ ...rec, amount: "x" }).errors.amount).toBeDefined();
  });
  it("upgrade", () => {
    expect(upgradeBody(upgrade).body).toMatchObject({ cost_cents: 200000, install_odometer: 1000, removed_odometer: 2000 });
    expect(upgradeBody({ ...upgrade, cost: "" }).body.cost_cents).toBeNull();
    expect(Object.keys(upgradeBody({ ...upgrade, cost: "x", removed_odometer: "x" }).errors)).toEqual(["cost", "removed_odometer"]);
    // Hidden fields don't block the form.
    expect(upgradeBody({ ...upgrade, status: "planned", install_odometer: "x" }).errors).toEqual({});
  });
  it("scheduled service", () => {
    expect(reminderBody(reminder, false).body).toMatchObject({ due_odometer: 60000, interval_distance: 5000, interval_months: 6 });
    expect(reminderBody({ ...reminder, interval_distance: "x" }, false).errors.interval_distance).toBeDefined();
    expect(reminderBody({ ...reminder, due_mode: "date", due_odometer: "x" }, false).errors).toEqual({});
  });
  it("warranty", () => {
    const w = { covers: "", name: "n", end_date: "", end_odometer: "60,000", notes: "" };
    expect(warrantyBody(w).body.end_odometer).toBe(60000);
    expect(warrantyBody({ ...w, end_odometer: "sixty" }).errors.end_odometer).toBeDefined();
  });
  it("vehicle", () => {
    expect(vehicleBody(vehicle).body).toMatchObject({ purchase_price_cents: 2850000, purchase_odometer: 1200 });
    expect(vehicleBody({ ...vehicle, purchase_price: "x" }).errors.purchase_price).toBeDefined();
  });
  it("service reminder windows", () => {
    const v = { reminder_lead_distance: "1,000", reminder_lead_days: "30", reminder_overdue_distance: "", reminder_overdue_days: "x" };
    const r = reminderWindows(v);
    expect(r.body).toMatchObject({ reminder_lead_distance: 1000, reminder_lead_days: 30, reminder_overdue_distance: 0 });
    expect(Object.keys(r.errors)).toEqual(["reminder_overdue_days"]);
  });
});
