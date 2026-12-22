import { describe, expect, it } from "vitest";
import { duration, parseDecimal, toCents, centsToInput, vehicleTitle } from "./format";

describe("format helpers", () => {
  it("parses decimals with comma or dot", () => {
    expect(parseDecimal("3.459")).toBe(3.459);
    expect(parseDecimal("3,459")).toBe(3.459);
    expect(parseDecimal("")).toBeUndefined();
    expect(parseDecimal("abc")).toBeUndefined();
  });
  it("converts to integer cents without float drift", () => {
    expect(toCents("19.99")).toBe(1999);
    expect(toCents("0.1")).toBe(10);
    expect(centsToInput(1999)).toBe("19.99");
  });
  it("builds vehicle titles", () => {
    expect(vehicleTitle({ year: 2019, make: "Toyota", model: "Tacoma", trim: "TRD" })).toBe("2019 Toyota Tacoma TRD");
    expect(vehicleTitle({ year: null, make: "Ford", model: "F-150" })).toBe("Ford F-150");
  });
  it("describes lengths of time", () => {
    expect(duration(600)).toBe("10 minutes");
    expect(duration(60)).toBe("1 minute");
    expect(duration(61)).toBe("2 minutes");
    expect(duration(45)).toBe("45 seconds");
    expect(duration(1)).toBe("1 second");
  });
});
