import { describe, expect, it } from "vitest";
import { mostRecent } from "./recent";

const garage = [{ id: 1 }, { id: 2 }, { id: 3 }, { id: 4 }];
const pick = (last: Record<number, number | null>) =>
  mostRecent(garage, Object.entries(last).map(([id, at]) => ({ vehicle_id: Number(id), last_entry_at: at })), 2).map((v) => v.id);

describe("mostRecent", () => {
  it("picks the two with the newest entries, in the garage's order", () => {
    expect(pick({ 1: 10, 2: 40, 3: 5, 4: 50 })).toEqual([2, 4]);
    expect(pick({ 1: 10, 2: 50, 3: 5, 4: 40 })).toEqual([2, 4]);
  });
  it("keeps the garage's order for ties and vehicles without entries", () => {
    expect(pick({ 1: 7, 2: 7, 3: 7, 4: 7 })).toEqual([1, 2]);
    expect(pick({ 1: null, 2: null, 3: null, 4: 3 })).toEqual([1, 4]);
    expect(pick({})).toEqual([1, 2]);
  });
  it("shows a single vehicle", () => {
    expect(mostRecent([{ id: 9 }], [], 2)).toEqual([{ id: 9 }]);
  });
});
