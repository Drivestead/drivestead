import { todayISO } from "@/lib/format";
import type { Reminder } from "@/lib/types";

const rank = { overdue: 0, due: 1, upcoming: 2, ok: 3 } as const;

const isRough = (r: Reminder) => r.estimate?.confidence === "low";

/** Days until the service is expected: the earlier of the calendar date and the mileage estimate, unless that is a rough one. */
function firmDays(r: Reminder): number | null {
  const days = [r.days_remaining, isRough(r) ? null : r.estimate?.days_remaining].filter((d): d is number => d != null);
  return days.length ? Math.min(...days) : null;
}

/** The last odometer reading, if a newer one would bring an estimate back or make a rough one better. */
export function oldReading(r: Reminder): string | null {
  if (r.completed) return null;
  if (r.estimate_unavailable === "stale") return r.last_reading_date ?? null;
  const last = isRough(r) ? r.estimate!.last_reading_date : null;
  return last && (Date.parse(todayISO()) - Date.parse(last)) / 864e5 > 30 ? last : null;
}

/** The date to plan around: the mileage estimate when there is one (it is only sent when it comes first). */
export function expectedDate(r: Reminder): { date: string; days: number; estimated: boolean } | null {
  if (r.estimate) return { date: r.estimate.due_date, days: r.estimate.days_remaining, estimated: true };
  if (r.due_mode !== "distance" && r.due_date && r.days_remaining != null)
    return { date: r.due_date, days: r.days_remaining, estimated: false };
  return null;
}

/**
 * Open before completed, worst status first, then soonest, then fewest miles
 * left. A rough estimate never comes before a real date or a better estimate,
 * just as it never changes a status.
 */
export function byUrgency(a: Reminder, b: Reminder): number {
  const last = Number.MAX_SAFE_INTEGER;
  return Number(a.completed) - Number(b.completed)
    || rank[a.status] - rank[b.status]
    || (firmDays(a) ?? last) - (firmDays(b) ?? last)
    || (a.estimate?.days_remaining ?? last) - (b.estimate?.days_remaining ?? last)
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
