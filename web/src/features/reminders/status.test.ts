import { describe, expect, it } from "vitest";
import { dueText, estimateText } from "./status";
import type { Reminder, ReminderEstimate } from "@/lib/types";

const est = (o: Partial<ReminderEstimate> = {}): ReminderEstimate => ({
  due_date: "2027-01-01", days_remaining: 14, distance_remaining: 540, odometer: 34560, rate_per_day: 40,
  confidence: "high", readings: 17, span_days: 112, last_reading_date: "2026-12-16", ...o,
});

describe("estimateText", () => {
  it("always says it is an estimate", () => {
    expect(estimateText(est())).toMatch(/^due around .+ \(est\.\)$/);
  });
  it("flags low confidence as rough", () => {
    expect(estimateText(est({ confidence: "low" }))).toMatch(/\(rough est\.\)$/);
  });
  it("words a projected pass in the past", () => {
    expect(estimateText(est({ days_remaining: -3, distance_remaining: -120 }))).toMatch(/^likely passed around .+ \(est\.\)$/);
  });
});

describe("dueText", () => {
  it("keeps the recorded distance and adds the estimate", () => {
    const r = { distance_remaining: 620, days_remaining: null, odometer_unit: "mi", estimate: est() } as unknown as Reminder;
    const t = dueText(r);
    expect(t.startsWith("620 mi to go at last reading · due around")).toBe(true);
    expect(t.endsWith("(est.)")).toBe(true);
  });
});
