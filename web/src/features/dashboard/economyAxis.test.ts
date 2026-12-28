import { describe, expect, it } from "vitest";
import { economyAxis } from "./economyAxis";

describe("economyAxis", () => {
  it("uses whole numbers around averages that are nearly the same", () => {
    expect(economyAxis([29.9999962, 29.9999971, 30.0000012])).toEqual({ domain: [28, 32], ticks: [28, 29, 30, 31, 32] });
    expect(economyAxis([30, 30]).ticks).toEqual([29, 30, 31]);
    expect(economyAxis([0.2, 0.4]).ticks).toEqual([0, 1, 2]);
  });
  it("leaves a real spread to the chart", () => {
    expect(economyAxis([24, 31])).toEqual({ domain: ["auto", "auto"] });
  });
});
