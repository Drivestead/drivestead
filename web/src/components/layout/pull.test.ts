import { describe, expect, it } from "vitest";
import { canRefresh, isPull, pullDistance, THRESHOLD } from "./pull";

describe("pullDistance", () => {
  it("follows the finger less and less, and never the wrong way", () => {
    expect(pullDistance(-20)).toBe(0);
    expect(pullDistance(20)).toBeGreaterThan(10);
    expect(pullDistance(200) - pullDistance(100)).toBeLessThan(pullDistance(100));
    expect(pullDistance(5000)).toBeLessThanOrEqual(190);
  });
  it("needs a deliberate pull to refresh, within a thumb's reach", () => {
    expect(pullDistance(80)).toBeLessThan(THRESHOLD);
    expect(pullDistance(240)).toBeGreaterThan(THRESHOLD);
  });
});

describe("isPull", () => {
  it("takes only a clearly downward move", () => {
    expect(isPull(2, 12)).toBe(true);
    expect(isPull(-10, 12)).toBe(false);
    expect(isPull(12, 4)).toBe(false);
    expect(isPull(0, -12)).toBe(false);
  });
});

describe("canRefresh", () => {
  it("covers the pages that show data", () => {
    for (const p of ["/", "/vehicles", "/vehicles/12", "/service", "/insights", "/reports"]) expect(canRefresh(p), p).toBe(true);
  });
  it("leaves out the pages with forms", () => {
    for (const p of ["/fuel/new", "/reports/new", "/reports/3", "/settings", "/admin", "/search"]) expect(canRefresh(p), p).toBe(false);
  });
});
