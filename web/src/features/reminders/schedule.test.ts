import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { byUrgency, expectedDate, groupByVehicle, nextService, oldReading } from "./schedule";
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

const rough = (days: number, last = "2026-09-01"): ReminderEstimate => ({ ...est(days), confidence: "low", last_reading_date: last });

beforeEach(() => { vi.useFakeTimers({ now: new Date("2026-12-15T12:00:00") }); });
afterEach(() => { vi.useRealTimers(); });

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

describe("rough estimates", () => {
  const first = (...l: Reminder[]) => [nextService(l)?.id, nextService([...l].reverse())?.id];
  it("don't come before a better estimate or a real date", () => {
    expect(first(rem({ id: 1, estimate: rough(-2) }), rem({ id: 2, estimate: est(25) }))).toEqual([2, 2]);
    expect(first(rem({ id: 1, estimate: rough(-2) }), rem({ id: 2, estimate: { ...est(25), confidence: "medium" } }))).toEqual([2, 2]);
    expect(first(rem({ id: 1, estimate: rough(-2) }), rem({ id: 2, days_remaining: 200 }))).toEqual([2, 2]);
  });
  it("leave the service's own calendar date in place", () => {
    expect(first(rem({ id: 1, days_remaining: 20, estimate: rough(3) }), rem({ id: 2, estimate: est(25) }))).toEqual([1, 1]);
    expect(first(rem({ id: 1, days_remaining: 30, estimate: rough(3) }), rem({ id: 2, estimate: est(25) }))).toEqual([2, 2]);
  });
  it("don't hold back a worse status", () => {
    expect(first(rem({ id: 1, status: "upcoming", estimate: rough(5) }), rem({ id: 2, estimate: est(2) }))).toEqual([1, 1]);
  });
  it("go soonest first among themselves, before services with no date", () => {
    const list = [rem({ id: 1, distance_remaining: 5 }), rem({ id: 2, estimate: rough(9) }), rem({ id: 3, estimate: rough(4) })];
    expect(list.sort(byUrgency).map((r) => r.id)).toEqual([3, 2, 1]);
  });
});

describe("oldReading", () => {
  it("gives the last reading when a newer one would help", () => {
    expect(oldReading(rem({ estimate: rough(4) }))).toBe("2026-09-01");
    expect(oldReading(rem({ estimate_unavailable: "stale", last_reading_date: "2026-07-29" }))).toBe("2026-07-29");
  });
  it("is quiet for a recent reading, a good estimate, another reason or a completed service", () => {
    expect(oldReading(rem({ estimate: rough(4, "2026-12-01") }))).toBeNull();
    expect(oldReading(rem({ estimate: { ...est(4), last_reading_date: "2026-10-20" } }))).toBeNull();
    expect(oldReading(rem({ estimate_unavailable: "too_few" }))).toBeNull();
    expect(oldReading(rem({ completed: true, estimate: rough(4) }))).toBeNull();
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
