import type { User } from "./types";

export const distanceLabel = (u: string) => (u === "km" ? "km" : "mi");
export const volumeLabel = (u: string) => (u === "l" ? "L" : "gal");
export const economyLabel = (u: string) => ({ mpg_us: "MPG", l_100km: "L/100km", km_l: "km/L" })[u] ?? u;

// Building a formatter costs far more than using it, and a long fuel log formats
// thousands of figures, so each kind is built once.
const formatters = new Map<string, Intl.NumberFormat>();
function formatter(options: Intl.NumberFormatOptions): Intl.NumberFormat {
  const key = JSON.stringify(options);
  let f = formatters.get(key);
  if (!f) formatters.set(key, f = new Intl.NumberFormat(undefined, options));
  return f;
}

export function money(cents: number | null | undefined, currency = "USD"): string {
  if (cents == null) return "—";
  return formatter({ style: "currency", currency }).format(cents / 100);
}

export function moneyAmount(amount: number | null | undefined, currency = "USD", digits = 2): string {
  if (amount == null || !Number.isFinite(amount)) return "—";
  return formatter({
    style: "currency", currency, minimumFractionDigits: digits, maximumFractionDigits: digits,
  }).format(amount);
}

/** An amount for a chart's axis, shortened from 10,000 so it fits: "$350K". */
export function moneyTick(amount: number, currency = "USD"): string {
  if (Math.abs(amount) < 10_000) return moneyAmount(amount, currency, 0);
  return formatter({ style: "currency", currency, notation: "compact", minimumFractionDigits: 0, maximumFractionDigits: 1 }).format(amount);
}

export function num(n: number | null | undefined, digits = 0): string {
  if (n == null || !Number.isFinite(n)) return "—";
  return formatter({ minimumFractionDigits: digits, maximumFractionDigits: digits }).format(n);
}

export function bytes(n: number | null | undefined): string {
  if (n == null) return "—";
  const u = ["B", "KB", "MB", "GB", "TB"];
  let i = 0; let v = n;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return `${v.toFixed(i === 0 ? 0 : 1)} ${u[i]}`;
}

export function dateTime(unix: number): string {
  return new Date(unix * 1000).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
}

/** "10 minutes", "1 minute", "45 seconds": a length of time, rounded up to whole minutes from a minute on. */
export function duration(seconds: number): string {
  if (seconds < 60) { const n = Math.max(0, Math.ceil(seconds)); return `${n} ${n === 1 ? "second" : "seconds"}`; }
  const m = Math.ceil(seconds / 60);
  return `${m} ${m === 1 ? "minute" : "minutes"}`;
}

/** Clock time (e.g. "11:12 PM") for a moment given in ms since the epoch. */
export function clockTime(ms: number): string {
  return new Date(ms).toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
}

export function date(unix: number): string {
  return new Date(unix * 1000).toLocaleDateString(undefined, { dateStyle: "medium" });
}

export function civilDate(s: string | null): string {
  if (!s) return "—";
  const [y, m, d] = s.split("-").map(Number);
  return new Date(y, m - 1, d).toLocaleDateString(undefined, { dateStyle: "medium" });
}

export function todayISO(): string {
  const d = new Date();
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

/** Value for <input type="datetime-local"> in local time. */
export function toLocalInput(unix: number): string {
  const d = new Date(unix * 1000);
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

export function fromLocalInput(v: string): number {
  return Math.floor(new Date(v).getTime() / 1000);
}

export function vehicleTitle(v: { year: number | null; make: string; model: string; trim?: string | null }) {
  return [v.year, v.make, v.model, v.trim].filter(Boolean).join(" ");
}

export const costPerDistanceLabel = (u: Pick<User, "distance_unit">) => `per ${distanceLabel(u.distance_unit)}`;

/** Parse a decimal string ("36.4", "36,40") to a number, or undefined if empty/invalid. */
export function parseDecimal(s: string | undefined | null): number | undefined {
  if (s == null) return undefined;
  const t = String(s).trim().replace(",", ".");
  if (t === "") return undefined;
  const n = Number(t);
  return Number.isFinite(n) ? n : undefined;
}

export const toCents = (s: string | undefined | null) => {
  const n = parseDecimal(s);
  return n === undefined ? undefined : Math.round(n * 100);
};

export const centsToInput = (c: number | null | undefined) => (c == null ? "" : (c / 100).toFixed(2));

export const distanceWord = (u: string) => (u === "km" ? "kilometer" : "mile");

/**
 * "Honda Civic" for each vehicle. Where two would read the same, the year and
 * trim are added, so they can always be told apart.
 */
export function shortNames(vehicles: readonly { id: number; year: number | null; make: string; model: string; trim?: string | null }[]): Map<number, string> {
  const short = (v: { make: string; model: string }) => `${v.make} ${v.model}`.trim();
  const seen = new Map<string, number>();
  for (const v of vehicles) seen.set(short(v), (seen.get(short(v)) ?? 0) + 1);
  return new Map(vehicles.map((v) => [v.id, short(v) && seen.get(short(v)) === 1 ? short(v) : vehicleTitle(v)]));
}

const KM_PER_MILE = 1.609344, LITERS_PER_GALLON = 3.785411784;

/** Fuel economy in the given unit, for the hint shown while a fill-up is typed. The server works out the saved figure. */
export function economyOf(distance: number, distanceUnit: string, volume: number, volumeUnit: string, unit: string): number {
  const km = distanceUnit === "km" ? distance : distance * KM_PER_MILE;
  const liters = volumeUnit === "l" ? volume : volume * LITERS_PER_GALLON;
  if (unit === "l_100km") return (liters / km) * 100;
  if (unit === "km_l") return km / liters;
  return km / KM_PER_MILE / (liters / LITERS_PER_GALLON);
}
