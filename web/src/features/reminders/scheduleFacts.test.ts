import { describe, expect, it } from "vitest";
import type { Reminder } from "@/lib/types";
import { scheduleFacts } from "./scheduleFacts";

const service = (over: Partial<Reminder>) =>
  ({ completed: false, due_mode: "distance", due_odometer: 52636, distance_remaining: 420, interval_distance: 5000, odometer_unit: "mi", ...over }) as Reminder;

describe("scheduleFacts", () => {
  it("gives both limits, what is left, the estimate and both intervals", () => {
    const f = scheduleFacts(service({
      due_mode: "either", due_date: "2027-03-11", days_remaining: 71, interval_months: 6,
      estimate: { due_date: "2027-01-13", days_remaining: 14, confidence: "low" } as Reminder["estimate"],
    }));
    expect(f.due.value).toBe("52,636 mi");
    expect(f.due.notes).toEqual([expect.stringMatching(/^or .*2027/), "420 mi left at last reading"]);
    expect(f.expected).toMatchObject({ label: "Expected (est.)", note: "in 14 days, rough estimate" });
    expect(f.repeats).toBe("Every 5,000 mi or 6 months");
  });
  it("says when the mileage is reached", () => {
    const f = scheduleFacts(service({ distance_remaining: -300 }));
    expect(f.due.notes).toEqual(["300 mi over"]);
    expect(f.expected).toMatchObject({ value: "Now", note: "mileage reached" });
  });
  it("gives the reason when there is no estimate", () => {
    expect(scheduleFacts(service({ estimate_unavailable: "stale" })).expected).toMatchObject({ value: "—", note: "No estimate: no recent mileage" });
  });
  it("expects nothing of a finished one-time service", () => {
    const f = scheduleFacts(service({ completed: true, interval_distance: null }));
    expect(f.expected).toBeUndefined();
    expect(f.due.notes).toEqual([]);
    expect(f.repeats).toBe("One time");
  });
});
