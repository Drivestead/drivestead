import { todayISO } from "@/lib/format";
import type { ServiceType } from "@/lib/types";

/** Common services to offer when a vehicle is added. Names match the built-in service types. */
export const STARTERS = [
  { name: "Oil & filter change", months: 6, mi: 5000, km: 8000 },
  { name: "Tire rotation", months: 6, mi: 6000, km: 10000 },
  { name: "Inspection", months: 12, mi: 0, km: 0 },
] as const;

export type Starter = (typeof STARTERS)[number];

export function starterEvery(s: Starter, unit: "mi" | "km"): string {
  const d = s[unit];
  return d ? `every ${d.toLocaleString()} ${unit} or ${s.months} months` : `every ${s.months} months`;
}

function monthsAhead(from: string, months: number): string {
  const [y, m, d] = from.split("-").map(Number);
  const last = new Date(Date.UTC(y, m - 1 + months + 1, 0)).getUTCDate();
  return new Date(Date.UTC(y, m - 1 + months, Math.min(d, last))).toISOString().slice(0, 10);
}

/**
 * The schedule to create for one starter, counted from today. Mileage is used
 * only when today's reading is known, so nothing starts out past due.
 */
export function starterReminder(s: Starter, unit: "mi" | "km", odometer: number | null, types: ServiceType[], today = todayISO()) {
  const distance = s[unit];
  const byDistance = odometer != null && distance > 0;
  return {
    title: s.name,
    service_type_id: types.find((t) => !t.archived && t.name === s.name)?.id ?? null,
    due_mode: byDistance ? "either" : "date",
    due_odometer: byDistance ? odometer + distance : null,
    due_date: monthsAhead(today, s.months),
    interval_distance: byDistance ? distance : null,
    interval_months: s.months,
    notes: null,
    completed: false,
  };
}
