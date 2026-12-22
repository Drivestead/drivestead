import type { Reminder } from "@/lib/types";

const rank = { overdue: 0, due: 1, upcoming: 2, ok: 3 } as const;

/** Days until the service is expected: the earlier of the calendar date and the mileage estimate. */
export function daysUntil(r: Reminder): number | null {
  const days = [r.days_remaining, r.estimate?.days_remaining].filter((d): d is number => d != null);
  return days.length ? Math.min(...days) : null;
}

/** The date to plan around: the mileage estimate when there is one (it is only sent when it comes first). */
export function expectedDate(r: Reminder): { date: string; days: number; estimated: boolean } | null {
  if (r.estimate) return { date: r.estimate.due_date, days: r.estimate.days_remaining, estimated: true };
  if (r.due_mode !== "distance" && r.due_date && r.days_remaining != null)
    return { date: r.due_date, days: r.days_remaining, estimated: false };
  return null;
}

/** Open before completed, worst status first, then soonest, then fewest miles left. */
export function byUrgency(a: Reminder, b: Reminder): number {
  const last = Number.MAX_SAFE_INTEGER;
  return Number(a.completed) - Number(b.completed)
    || rank[a.status] - rank[b.status]
    || (daysUntil(a) ?? last) - (daysUntil(b) ?? last)
    || (a.distance_remaining ?? last) - (b.distance_remaining ?? last);
}

export function nextService(reminders: Reminder[]): Reminder | undefined {
  return reminders.filter((r) => !r.completed).sort(byUrgency)[0];
}

/** Group by vehicle, keeping the order in which each vehicle first appears. */
export function groupByVehicle(sorted: Reminder[]): { vehicleId: number; name: string; items: Reminder[] }[] {
  const groups = new Map<number, { vehicleId: number; name: string; items: Reminder[] }>();
  for (const r of sorted) {
    const g = groups.get(r.vehicle_id) ?? { vehicleId: r.vehicle_id, name: r.vehicle_name, items: [] };
    g.items.push(r);
    groups.set(r.vehicle_id, g);
  }
  return [...groups.values()];
}
