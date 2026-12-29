import { describe, expect, it } from "vitest";
import { numberReader, parseNumber, type NumberKind } from "./numbers";

describe("parseNumber", () => {
  const cases: [string, NumberKind, number | null | undefined][] = [
    // money
    ["1,200", "money", 1200], ["1,234.50", "money", 1234.5], ["12,50", "money", 12.5], ["12,5", "money", 12.5],
    ["1.234,56", "money", 1234.56], ["1 234,56", "money", 1234.56], ["19.99", "money", 19.99], [".5", "money", 0.5],
    ["1,234,567", "money", 1234567], ["0,500", "money", undefined], ["12,34,5", "money", undefined],
    // price per unit and volume: a lone comma is a decimal comma
    ["3,459", "decimal", 3.459], ["3.459", "decimal", 3.459], ["41,250", "decimal", 41.25], ["1,234.5", "decimal", 1234.5],
    // trip distance
    ["1,250", "distance", 1250], ["312,4", "distance", 312.4], ["312.4", "distance", 312.4],
    // odometer and counts
    ["16,300", "whole", 16300], ["16.300", "whole", 16300], ["1,234,567", "whole", 1234567], ["16 300", "whole", 16300],
    ["16\u00a0300", "whole", 16300], ["16300.6", "whole", 16301], ["42150", "whole", 42150],
    // empty and unreadable are different things
    ["", "money", null], ["  ", "whole", null],
    ["abc", "money", undefined], ["$45", "money", undefined], ["1e3", "whole", undefined], ["1,23,456", "whole", undefined],
    ["12 50", "money", undefined], ["16k", "whole", undefined], ["1.2.3", "decimal", undefined],
  ];
  it.each(cases)("reads %j as %s: %s", (text, kind, want) => {
    expect(parseNumber(text, kind)).toBe(want);
  });

  it("notes unreadable fields by name and leaves empty ones alone", () => {
    const n = numberReader();
    expect(n.get("odometer", "x", "whole")).toBeNull();
    expect(n.cents("cost", "")).toBeNull();
    expect(n.cents("price", "1,234.50")).toBe(123450);
    expect(Object.keys(n.errors)).toEqual(["odometer"]);
  });
});
