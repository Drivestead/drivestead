import { describe, expect, it } from "vitest";
import type { Reminder } from "@/lib/types";
import { roadTo } from "./road";

const service = (over: Partial<Reminder>) =>
  ({ id: 1, vehicle_id: 1, completed: false, due_mode: "distance", distance_remaining: 1000, interval_distance: 5000, odometer_unit: "mi", ...over }) as Reminder;

describe("roadTo", () => {
  it("puts the car as far along as the distance since the last service", () => {
    expect(roadTo([service({})], 1)).toMatchObject({ left: 1000, at: 0.8 });
    expect(roadTo([service({ distance_remaining: 5000 })], 1)?.at).toBe(0);
  });
  it("takes the vehicle's nearest open service by mileage", () => {
    const list = [
      service({ id: 1, distance_remaining: 3000 }),
      service({ id: 2, distance_remaining: 400, due_mode: "either" }),
      service({ id: 3, distance_remaining: 10, completed: true }),
      service({ id: 4, distance_remaining: 5, vehicle_id: 2 }),
      service({ id: 5, distance_remaining: null, due_mode: "date" }),
    ];
    expect(roadTo(list, 1)?.next.id).toBe(2);
  });
  it("stays on the road when a service is past due or far off", () => {
    expect(roadTo([service({ distance_remaining: -300 })], 1)).toMatchObject({ left: -300, at: 1 });
    expect(roadTo([service({ distance_remaining: 9000 })], 1)?.at).toBe(0);
  });
  it("measures a service that doesn't repeat against a fixed stretch", () => {
    expect(roadTo([service({ interval_distance: null, distance_remaining: 1250 })], 1)?.at).toBe(0.75);
    expect(roadTo([service({ interval_distance: null, distance_remaining: 2000, odometer_unit: "km" })], 1)?.at).toBe(0.75);
  });
  it("has no road without a service by mileage", () => {
    expect(roadTo([], 1)).toBeUndefined();
    expect(roadTo([service({ due_mode: "date", distance_remaining: null })], 1)).toBeUndefined();
  });
});
