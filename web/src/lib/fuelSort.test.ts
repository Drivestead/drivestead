import { describe, expect, it } from "vitest";
import { DEFAULT_FUEL_SORT, nextSort, sortFuel, type FuelSort } from "./fuelSort";
import type { FuelLog } from "./types";

const log = (id: number, o: Partial<FuelLog>): FuelLog => ({
  id, filled_at: id * 1000, odometer: null, trip_distance: null, volume: 10, volume_unit: "gal_us",
  total_cost_cents: 1000, economy: null, station: null, fuel_grade: null, ...o,
} as FuelLog);
const ids = (logs: FuelLog[], sort: FuelSort) => sortFuel(logs, sort).map((l) => l.id);

describe("sortFuel", () => {
  const logs = [
    log(1, { odometer: 100, economy: 30, total_cost_cents: 500, station: "shell" }),
    log(2, { odometer: 300, economy: null, total_cost_cents: 900, station: null }),
    log(3, { odometer: 200, economy: 25, total_cost_cents: 500, station: "Costco" }),
  ];
  it("shows newest first by default and can flip", () => {
    expect(ids(logs, DEFAULT_FUEL_SORT)).toEqual([3, 2, 1]);
    expect(ids(logs, { key: "date", dir: "asc" })).toEqual([1, 2, 3]);
  });
  it("sorts numbers both ways and keeps blanks last", () => {
    expect(ids(logs, { key: "economy", dir: "desc" })).toEqual([1, 3, 2]);
    expect(ids(logs, { key: "economy", dir: "asc" })).toEqual([3, 1, 2]);
    expect(ids(logs, { key: "odometer", dir: "asc" })).toEqual([1, 3, 2]);
  });
  it("breaks ties newest first", () => {
    expect(ids(logs, { key: "total", dir: "asc" })).toEqual([3, 1, 2]);
  });
  it("sorts stations without regard to case", () => {
    expect(ids(logs, { key: "station", dir: "asc" })).toEqual([3, 1, 2]);
  });
  it("compares volume across units", () => {
    const v = [log(1, { volume: 40, volume_unit: "l" }), log(2, { volume: 12, volume_unit: "gal_us" })];
    expect(ids(v, { key: "volume", dir: "desc" })).toEqual([2, 1]);
  });
  it("orders trip-mode rows by trip distance", () => {
    const t = [log(1, { trip_distance: 300 }), log(2, { trip_distance: 100 })];
    expect(ids(t, { key: "odometer", dir: "desc" })).toEqual([1, 2]);
  });
  it("does not change the input", () => {
    sortFuel(logs, { key: "total", dir: "desc" });
    expect(logs.map((l) => l.id)).toEqual([1, 2, 3]);
  });
});

describe("nextSort", () => {
  it("flips the same column and starts a new one at a sensible end", () => {
    expect(nextSort({ key: "date", dir: "desc" }, "date")).toEqual({ key: "date", dir: "asc" });
    expect(nextSort({ key: "date", dir: "asc" }, "total")).toEqual({ key: "total", dir: "desc" });
    expect(nextSort({ key: "date", dir: "asc" }, "station")).toEqual({ key: "station", dir: "asc" });
  });
});
