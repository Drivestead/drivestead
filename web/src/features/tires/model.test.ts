import { describe, expect, it } from "vitest";
import { alike, fitLayout, fromUm, parseOffset, parseWheelSize, patternsFor, places, rimOf, rotated, toUm, treadUnit, warnings, type Position, type Tire } from "./model";

const tire = (id: number, position: Position | null, more: Partial<Tire> = {}): Tire => ({
  id, set_id: 1, brand: "B", model: null, size: "205/55R16", date_code: null, directional: false, new_depth_um: null, replace_at_um: 3175,
  age_check_years: 6, wheel_id: null, bought_service_id: null, price_cents: null, cost_cents: null, retired_on: null, position, last_position: position,
  distance: 0, first_on: null, first_odometer: null, off_on: null, readings: 0, tread: null, ...more,
});
const four = (more: (p: Position) => Partial<Tire> = () => ({})) =>
  new Map((["front_left", "front_right", "rear_left", "rear_right"] as const).map((p, i) => [p as Position, tire(i + 1, p, more(p))]));

describe("tread units", () => {
  it("give back what was typed", () => {
    for (const unit of ["mi", "km"]) {
      const u = treadUnit(unit);
      for (let n = 0; n <= u.max; n += u.step) expect(fromUm(toUm(n, u), u)).toBe(n);
    }
  });
});

describe("rotation patterns", () => {
  it("depend on the tires", () => {
    expect(patternsFor(four()).patterns).toEqual(["straight", "forward", "rearward", "x"]);
    expect(patternsFor(four(() => ({ directional: true }))).patterns).toEqual(["straight"]);
    const rear = (p: Position) => p.startsWith("rear");
    expect(patternsFor(four((p) => ({ size: rear(p) ? "285/35R19" : "255/40R19" }))).patterns).toEqual(["side"]);
    expect(patternsFor(four((p) => ({ size: rear(p) ? "285/35R19" : "255/40R19", directional: true }))).patterns).toEqual([]);
    // The same tires on wider rear wheels are staggered too.
    const w = (id: number, width: number) => ({ id, brand: "W", model: null, diameter_hundredths: 1900, width_hundredths: width, offset_mm: null, bolt_pattern: null, finish: null, upgrade_id: null, upgrade_name: null, photo_id: null, created_by: null, logged_by: "", can_edit: true });
    expect(patternsFor(four((p) => ({ wheel_id: rear(p) ? 2 : 1 })), [w(1, 900), w(2, 1000)]).patterns).toEqual(["side"]);
    const three = four(); three.delete("rear_left");
    expect(patternsFor(three).patterns).toEqual([]);
  });
  it("move each tire once", () => {
    const now = { front_left: 1, front_right: 2, rear_left: 3, rear_right: 4, spare: 5 };
    expect(rotated(now, "straight")).toEqual({ front_left: 3, front_right: 4, rear_left: 1, rear_right: 2, spare: 5 });
    expect(rotated(now, "forward")).toEqual({ front_left: 4, front_right: 3, rear_left: 1, rear_right: 2, spare: 5 });
    expect(rotated(now, "rearward")).toEqual({ front_left: 3, front_right: 4, rear_left: 2, rear_right: 1, spare: 5 });
    expect(rotated(now, "x")).toEqual({ front_left: 4, front_right: 3, rear_left: 2, rear_right: 1, spare: 5 });
    expect(rotated(now, "side")).toEqual({ front_left: 2, front_right: 1, rear_left: 4, rear_right: 3, spare: 5 });
  });
  it("warn about a layout set by hand", () => {
    const ts = [...four((p) => ({ directional: true, size: p.startsWith("rear") ? "b" : "a" })).values()];
    expect(warnings({ front_left: 1, front_right: 2, rear_left: 3, rear_right: 4 }, ts)).toEqual([]);
    expect(warnings({ front_left: 3, front_right: 2, rear_left: 1, rear_right: 4 }, ts)).toHaveLength(2);
    expect(warnings({ front_left: 2, front_right: 1 }, ts)).toEqual(["A tire that only rolls one way would change sides."]);
  });
});

describe("text people type", () => {
  it("wheel sizes", () => {
    expect(parseWheelSize("19 x 9.5")).toEqual({ diameter: 1900, width: 950 });
    expect(parseWheelSize('17×7,5"')).toEqual({ diameter: 1700, width: 750 });
    expect(parseWheelSize("18")).toEqual({ diameter: 1800, width: null });
    expect(parseWheelSize("")).toEqual({ diameter: null, width: null });
    expect(parseWheelSize("big")).toBeUndefined();
  });
  it("offsets", () => {
    expect([parseOffset("+45"), parseOffset("ET35"), parseOffset("-12 mm"), parseOffset(""), parseOffset("deep")]).toEqual([45, 35, -12, null, undefined]);
  });
  it("rim diameters", () => {
    expect(["215/55R16", "245/40ZR19", "33x12.50R15LT", "P265/70R17 XL", "whatever"].map(rimOf)).toEqual([16, 19, 15, 17, null]);
  });
});

it("groups tires that can be edited together, and names their places", () => {
  const ts = [...four((p) => ({ size: p.startsWith("rear") ? "b" : "a" })).values()];
  expect(alike(ts).map((g) => places(g.map((t) => t.position)))).toEqual(["Both front", "Both rear"]);
  expect(places(["front_left", "spare"])).toBe("Front left and spare");
  expect(places([...four().keys()])).toBe("All four");
});

it("puts stored tires back where they were", () => {
  expect(fitLayout([tire(1, null, { last_position: "rear_left" }), tire(2, null), tire(3, null)])).toEqual({ rear_left: 1, front_left: 2, front_right: 3 });
});
