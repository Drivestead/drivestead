import { describe, expect, it } from "vitest";
import { change, formatValue, ordinal, periodText, scheduleText } from "./reportFormat";

const units = { distance: "mi", volume: "gal_us", economy: "mpg_us", currency: "USD" };

describe("report formatting", () => {
  it("formats changes like the email", () => {
    expect(change(112, 100)).toBe("+12%");
    expect(change(90, 100)).toBe("-10%");
    expect(change(5, 0)).toBe("");
    expect(change(0, 0)).toBe("0%");
    expect(change(null, 3)).toBe("");
  });
  it("formats values with units", () => {
    expect(formatValue("money", null, units)).toBe("n/a");
    expect(formatValue("distance", 1234.4, units)).toMatch(/1.?234 mi/);
    expect(formatValue("economy", 27.44, units)).toMatch(/27.4 MPG/);
  });
  it("describes schedules and periods", () => {
    expect(ordinal(1)).toBe("1st");
    expect(ordinal(22)).toBe("22nd");
    expect(ordinal(13)).toBe("13th");
    const base = { day_of_week: null, day_of_month: 1, send_hour: 7, enabled: true };
    expect(scheduleText({ ...base, frequency: "monthly" })).toMatch(/^Monthly on the 1st at /);
    expect(scheduleText({ ...base, frequency: "monthly", day_of_month: 0 })).toMatch(/the last day/);
    expect(scheduleText({ ...base, frequency: "weekly", day_of_week: 1 })).toMatch(/^Every Monday/);
    expect(scheduleText({ ...base, frequency: "none" })).toBe("On demand only");
    expect(scheduleText({ ...base, frequency: "monthly", enabled: false })).toMatch(/\(paused\)$/);
    expect(periodText({ period_kind: "last_n_days", period_days: 30 })).toBe("Last 30 days");
  });
});
