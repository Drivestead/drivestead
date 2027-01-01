import { describe, expect, it } from "vitest";
import { STARTERS, starterEvery, starterReminder } from "./starterSchedule";

const [oil, , inspection] = STARTERS;

describe("starting schedule", () => {
  it("counts from today and today's reading", () => {
    expect(starterReminder(oil, "mi", 40_000, [], "2027-01-01")).toMatchObject({ due_mode: "either", due_odometer: 45_000, due_date: "2027-07-01", interval_distance: 5000 });
  });
  it("goes by date when the reading is unknown or the service has no mileage", () => {
    expect(starterReminder(oil, "km", null, [], "2027-08-31")).toMatchObject({ due_mode: "date", due_odometer: null, interval_distance: null, due_date: "2028-02-29" });
    expect(starterReminder(inspection, "mi", 10, [], "2027-01-15")).toMatchObject({ due_mode: "date", due_date: "2028-01-15" });
  });
  it("says how often", () => expect(starterEvery(inspection, "mi")).toBe("every 12 months"));
});
