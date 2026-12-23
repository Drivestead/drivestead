import type { FuelLog } from "./types";

/** Columns of the fuel table that can be sorted. */
export type FuelSortKey = "date" | "odometer" | "trip" | "economy" | "total" | "volume" | "station";
export type SortDir = "asc" | "desc";
export interface FuelSort { key: FuelSortKey; dir: SortDir }

export const DEFAULT_FUEL_SORT: FuelSort = { key: "date", dir: "desc" };
const KEYS: FuelSortKey[] = ["date", "odometer", "trip", "economy", "total", "volume", "station"];
const STORAGE_KEY = "vet-fuel-sort";

/** Tapping the sorted column flips it; a new column starts with the most useful end first. */
export function nextSort(cur: FuelSort, key: FuelSortKey): FuelSort {
  if (cur.key === key) return { key, dir: cur.dir === "asc" ? "desc" : "asc" };
  return { key, dir: key === "station" ? "asc" : "desc" };
}

/** A fill-up with the distance driven since the one before it. */
export type FuelRow = FuelLog & { trip: number | null };

/**
 * Adds each fill-up's distance: the recorded trip, or else the odometer
 * difference from the previous fill-up. It is unknown after a missed one.
 * Takes the whole log, newest first, as the API returns it.
 */
export function withTrip(logs: readonly FuelLog[]): FuelRow[] {
  return logs.map((l, i) => {
    const prev = logs[i + 1]?.odometer;
    const driven = l.odometer != null && prev != null && !l.missed_previous && l.odometer > prev ? l.odometer - prev : null;
    return { ...l, trip: l.trip_distance ?? driven };
  });
}

const LITERS_PER_GALLON = 3.785411784;

/** The value a row sorts by, or null when it has none (those rows always go last). */
function value(l: FuelRow, key: FuelSortKey): number | string | null {
  switch (key) {
    case "date": return l.filled_at;
    case "odometer": return l.odometer;
    case "trip": return l.trip;
    case "economy": return l.economy ?? null;
    case "total": return l.total_cost_cents;
    // Compare in one unit, so a liter fill doesn't outrank a bigger gallon fill.
    case "volume": return l.volume_unit === "gal_us" ? l.volume * LITERS_PER_GALLON : l.volume;
    case "station": return [l.station, l.fuel_grade].filter(Boolean).join(" ") || null;
  }
}

function compare(a: number | string | null, b: number | string | null, dir: SortDir): number {
  if (a === null || b === null) return a === b ? 0 : a === null ? 1 : -1;
  const c = typeof a === "string" || typeof b === "string"
    ? String(a).localeCompare(String(b), undefined, { sensitivity: "base", numeric: true })
    : a - b;
  return dir === "asc" ? c : -c;
}

/** A sorted copy. Ties (and rows with no value) stay newest first. */
export function sortFuel<T extends FuelRow>(logs: readonly T[], sort: FuelSort): T[] {
  return [...logs].sort((a, b) =>
    compare(value(a, sort.key), value(b, sort.key), sort.dir)
    // Rows without an odometer reading show their trip on a phone; order by it.
    || (sort.key === "odometer" ? compare(a.trip, b.trip, sort.dir) : 0)
    || b.filled_at - a.filled_at || b.id - a.id);
}

/** The sort chosen on this device, or the default if none or unreadable. */
export function loadFuelSort(): FuelSort {
  try {
    const [key, dir] = (localStorage.getItem(STORAGE_KEY) ?? "").split(":");
    if (KEYS.includes(key as FuelSortKey) && (dir === "asc" || dir === "desc")) return { key: key as FuelSortKey, dir };
  } catch { /* storage can be blocked */ }
  return DEFAULT_FUEL_SORT;
}

export function saveFuelSort(s: FuelSort) {
  try { localStorage.setItem(STORAGE_KEY, `${s.key}:${s.dir}`); } catch { /* not essential */ }
}
