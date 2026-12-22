import { describe, expect, it } from "vitest";
import { byUrgency, expectedDate, groupByVehicle, nextService } from "./schedule";
import type { Reminder, ReminderEstimate } from "@/lib/types";

const rem = (o: Partial<Reminder>): Reminder => ({
  id: 1, vehicle_id: 1, vehicle_name: "Car", title: "t", service_type_id: null, due_mode: "either",
  due_odometer: null, due_date: null, interval_distance: null, interval_months: null, completed: false,
  notes: null, status: "ok", distance_remaining: null, days_remaining: null, odometer_unit: "mi",
  status_estimated: false, estimate: null, ...o,
});
const est = (days: number): ReminderEstimate => ({
  due_date: "2027-01-22", days_remaining: days, distance_remaining: 100, odometer: 1000, rate_per_day: 10,
  confidence: "high", readings: 5, span_days: 50, last_reading_date: "2026-12-01",
});

describe("nextService", () => {
  it("puts the worst status first, then the soonest, ignoring completed", () => {
    const list = [
      rem({ id: 1, days_remaining: 10 }),
      rem({ id: 2, status: "due", days_remaining: 0 }),
      rem({ id: 3, completed: true, status: "overdue" }),
    ];
    expect(nextService(list)?.id).toBe(2);
  });
  it("compares the mileage estimate with calendar dates", () => {
    expect(nextService([rem({ id: 1, days_remaining: 40 }), rem({ id: 2, estimate: est(12) })])?.id).toBe(2);
  });
  it("sorts items with no date after dated ones", () => {
    expect([rem({ id: 1, distance_remaining: 5 }), rem({ id: 2, days_remaining: 300 })].sort(byUrgency)[0].id).toBe(2);
  });
});

describe("expectedDate", () => {
  it("prefers the mileage estimate and says it is one", () => {
    expect(expectedDate(rem({ due_date: "2027-02-26", days_remaining: 60, estimate: est(20) })))
      .toEqual({ date: "2027-01-22", days: 20, estimated: true });
  });
  it("falls back to the calendar date, or nothing for mileage-only", () => {
    expect(expectedDate(rem({ due_date: "2027-02-26", days_remaining: 60 }))?.estimated).toBe(false);
    expect(expectedDate(rem({ due_mode: "distance" }))).toBeNull();
  });
});

describe("groupByVehicle", () => {
  it("keeps the order of each vehicle's most urgent item", () => {
    const g = groupByVehicle([rem({ vehicle_id: 2 }), rem({ vehicle_id: 1 }), rem({ vehicle_id: 2 })]);
    expect(g.map((x) => [x.vehicleId, x.items.length])).toEqual([[2, 2], [1, 1]]);
  });
});
