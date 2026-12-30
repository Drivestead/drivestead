import type { Reminder } from "@/lib/types";

/** How far ahead the road starts for a service that doesn't repeat by distance. */
const AHEAD = { mi: 5000, km: 8000 };

export interface Road {
  /** The nearest service by mileage. */
  next: Reminder;
  /** The distance left at the last reading; negative once it is past due. */
  left: number;
  /** How far along the road the car is, from 0 to 1. */
  at: number;
}

/** The road to a vehicle's next service by mileage, or undefined when none is scheduled that way. */
export function roadTo(reminders: readonly Reminder[], vehicleId: number): Road | undefined {
  let best: Road | undefined;
  for (const r of reminders) {
    if (r.vehicle_id !== vehicleId || r.completed || r.due_mode === "date" || r.distance_remaining == null) continue;
    const left = r.distance_remaining;
    if (best && best.left <= left) continue;
    const length = r.interval_distance || AHEAD[r.odometer_unit];
    best = { next: r, left, at: Math.min(1, Math.max(0, 1 - left / length)) };
  }
  return best;
}
