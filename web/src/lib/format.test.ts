import { describe, expect, it } from "vitest";
import { duration, economyOf, moneyTick, shortNames, centsToInput, vehicleTitle, last12From } from "./format";

describe("format helpers", () => {
  it("shows cents in an input", () => {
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
  it("shortens vehicle names only while they stay distinct", () => {
    const civic = (id: number, year: number) => ({ id, year, make: "Honda", model: "Civic", trim: null });
    const tacoma = { id: 3, year: 2018, make: "Toyota", model: "Tacoma", trim: "SR5" };
    expect([...shortNames([civic(1, 2020), tacoma]).values()]).toEqual(["Honda Civic", "Toyota Tacoma"]);
    expect([...shortNames([civic(1, 2020), civic(2, 2012), tacoma]).values()]).toEqual(["2020 Honda Civic", "2012 Honda Civic", "Toyota Tacoma"]);
  });
  it("works out fuel economy in each unit", () => {
    expect(economyOf(300, "mi", 10, "gal_us", "mpg_us")).toBeCloseTo(30);
    expect(economyOf(500, "km", 40, "l", "l_100km")).toBeCloseTo(8);
    expect(economyOf(500, "km", 40, "l", "km_l")).toBeCloseTo(12.5);
    // Mixed units: 100 miles on 5 gallons is 11.76 L/100km.
    expect(economyOf(100, "mi", 5, "gal_us", "l_100km")).toBeCloseTo(11.76, 2);
  });
  it("shortens large amounts on a chart's axis", () => {
    const tick = (n: number) => moneyTick(n, "USD").replace("US", "");
    expect(tick(750)).toBe("$750");
    expect(tick(9999)).toBe("$9,999");
    expect(tick(350_000)).toBe("$350K");
    expect(tick(1_400_000)).toBe("$1.4M");
  });
});

describe("last12From", () => {
  it("starts eleven months back, on the first", () => {
    expect(last12From("2027-01-01")).toBe("2026-02-01");
    expect(last12From("2026-12-31")).toBe("2026-01-01");
    expect(last12From("2027-03-15")).toBe("2026-04-01");
  });
});
