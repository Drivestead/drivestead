import { describe, expect, it } from "vitest";
import { byMonth, noteText, timelinePath, wording, type TimelineEntry } from "./model";

const u = { odometer_unit: "mi", economy_unit: "mpg_us" } as const;
const entry = (over: Partial<TimelineEntry>): TimelineEntry => ({
  type: "service", kind: "", id: 1, date: "2026-03-01", odometer: null, title: "Oil", detail: "", cost_cents: null, volume: null, volume_unit: "",
  economy: null, lowest_um: null, priority: "", open: false, notes: [], ...over,
});

describe("wording", () => {
  it("names what happened", () => {
    expect(wording(entry({ type: "fuel", volume: 10.5, volume_unit: "gal_us", economy: 30, detail: "Shell" }), u).detail).toBe("10.50 gal, 30.0 MPG, Shell");
    expect(wording(entry({ type: "fuel", volume: 10.5, volume_unit: "gal_us" }), u).detail).toBe("10.50 gal");
    expect(wording(entry({ type: "upgrades", kind: "removed", title: "Bar", detail: "Lighting" }), u)).toEqual({ title: "Bar", detail: "Upgrade removed, Lighting" });
    expect(wording(entry({ type: "issues", kind: "noticed", priority: "high", open: true }), u).detail).toBe("Issue noticed, high priority, still open");
    expect(wording(entry({ type: "issues", kind: "noticed", priority: "normal" }), u).detail).toBe("Issue noticed");
    expect(wording(entry({ type: "issues", kind: "fixed", detail: "Alignment" }), u).detail).toBe("Issue fixed with Alignment");
    expect(wording(entry({ type: "tires", kind: "measured", detail: "Summer", lowest_um: 6350 }), u)).toEqual({ title: "Tires: tread measured", detail: "Summer, lowest 8/32\"" });
  });
  it("words what a service included", () => {
    expect(noteText({ type: "issues", kind: "fixed", detail: "Leak" })).toBe("Fixed: Leak");
    expect(noteText({ type: "tires", kind: "rotated", detail: "Front to back" })).toBe("Tires rotated: Front to back");
  });
});

it("groups by month in the order given", () => {
  const got = byMonth([entry({ date: "2026-03-09" }), entry({ date: "2026-03-01" }), entry({ date: "2025-12-31" })]);
  expect(got.map((m) => [m.month, m.entries.length])).toEqual([["2026-03", 2], ["2025-12", 1]]);
});

it("finds the page", () => {
  expect(timelinePath(true, 3)).toBe("/insights?tab=timeline&vehicle=3");
  expect(timelinePath(true)).toBe("/insights?tab=timeline");
  expect(timelinePath(false, 3)).toBe("/timeline?vehicle=3");
  expect(timelinePath(false)).toBe("/timeline");
});
