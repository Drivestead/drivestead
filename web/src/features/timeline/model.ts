import { civilDate, distanceLabel, economyLabel, num, volumeLabel } from "@/lib/format";
import { CHANGED, treadText, treadUnit, type TireEvent } from "@/features/tires/model";

export type TimelineType = "fuel" | "service" | "upgrades" | "expenses" | "tires" | "issues";

export interface TimelineNote { type: "tires" | "issues"; kind: string; detail: string }

export interface TimelineEntry {
  type: TimelineType; kind: string; id: number; date: string; odometer: number | null; title: string; detail: string; cost_cents: number | null;
  volume: number | null; volume_unit: string; economy: number | null; lowest_um: number | null; priority: string; open: boolean; notes: TimelineNote[];
}

export type Mark = "service" | "upgrades" | "tires" | "issues";

/** An entry drawn on the chart. index is its place in the whole list. */
export interface TimelineMarker {
  index: number; mark: Mark; type: TimelineType; kind: string; date: string; odometer: number | null; title: string; cost_cents: number | null;
}

export interface TimelineChart { mileage: { date: string; odometer: number }[]; markers: TimelineMarker[] }

export interface TimelinePage {
  types: TimelineType[]; entries: TimelineEntry[]; total: number; odometer_unit: "mi" | "km"; economy_unit: string; chart: TimelineChart | null;
}

export const TYPE_LABEL: Record<TimelineType, string> = {
  fuel: "Fill-ups", service: "Service", upgrades: "Upgrades", expenses: "Expenses", tires: "Tires", issues: "Issues",
};

type Units = Pick<TimelinePage, "odometer_unit" | "economy_unit">;

const tireWord = (kind: string) => CHANGED[kind as TireEvent["kind"]] ?? "Changed";
const list = (...parts: (string | false | null | undefined)[]) => parts.filter(Boolean).join(", ");

/** The heading of an entry and the line under it. */
export function wording(e: Pick<TimelineEntry, "type" | "kind" | "title"> & Partial<TimelineEntry>, u: Units): { title: string; detail: string } {
  switch (e.type) {
    case "fuel":
      return { title: "Fill-up", detail: list(e.volume != null && `${num(e.volume, 2)} ${volumeLabel(e.volume_unit ?? "")}`,
        e.economy != null && `${num(e.economy, 1)} ${economyLabel(u.economy_unit)}`, e.detail) };
    case "upgrades":
      return { title: e.title, detail: `${e.kind === "removed" ? "Upgrade removed" : "Upgrade installed"}${e.detail ? `, ${e.detail}` : ""}` };
    case "tires":
      return { title: `Tires: ${tireWord(e.kind).toLowerCase()}`, detail: list(e.detail, e.lowest_um != null && `lowest ${treadText(e.lowest_um, treadUnit(u.odometer_unit))}`) };
    case "issues":
      return { title: e.title, detail: e.kind === "fixed" ? `Issue fixed${e.detail ? ` with ${e.detail}` : ""}`
        : list("Issue noticed", e.priority !== "normal" && `${e.priority} priority`, e.open && "still open") };
    default:
      return { title: e.title, detail: list(e.type === "service" && e.kind === "repair" && "Repair", e.detail) };
  }
}

export const noteText = (n: TimelineNote) =>
  n.type === "issues" ? `Fixed: ${n.detail}` : `Tires ${tireWord(n.kind).toLowerCase()}: ${n.detail}`;

export const when = (e: Pick<TimelineEntry, "date" | "odometer">, u: Units) =>
  `${civilDate(e.date)}${e.odometer != null ? ` at ${num(e.odometer)} ${distanceLabel(u.odometer_unit)}` : ""}`;

// --- the chart ---

const DAY = 86_400_000;
/** A civil date as a number of days, for the chart's scale. */
export const dayOf = (date: string) => Date.parse(`${date}T00:00:00Z`) / DAY;

/** The mileage on a day, on the straight line between the readings around it. */
export function mileageOn(line: { day: number; odometer: number }[], day: number): number {
  const i = line.findIndex((p) => p.day >= day);
  if (i < 0) return line[line.length - 1].odometer;
  if (i === 0 || line[i].day === day) return line[i].odometer;
  const a = line[i - 1], b = line[i];
  return a.odometer + ((b.odometer - a.odometer) * (day - a.day)) / (b.day - a.day);
}

/** Dates to label on a time axis with room for `most` of them: years, or months on a shorter one. */
export function dateTicks(from: number, to: number, most: number): { day: number; label: string }[] {
  const all = (step: number) => {
    const out: { day: number; label: string }[] = [], first = new Date(from * DAY);
    for (let m = Math.ceil((first.getUTCFullYear() * 12 + first.getUTCMonth()) / step) * step; ; m += step) {
      const at = new Date(Date.UTC(Math.floor(m / 12), m % 12, 1)), day = at.getTime() / DAY;
      if (day > to) return out;
      if (day >= from) out.push({ day, label: step >= 12 ? String(at.getUTCFullYear())
        : at.toLocaleDateString(undefined, { month: "short", timeZone: "UTC", ...(at.getUTCMonth() === 0 ? { year: "numeric" } : {}) }) });
    }
  };
  for (const step of [1, 2, 3, 6, 12, 24, 60, 120]) {
    const t = all(step);
    if (t.length <= most) return t;
  }
  return all(240);
}

/** Round numbers around the mileage, about five of them. */
export function mileageTicks(min: number, max: number): number[] {
  const raw = Math.max(1, (max - min) / 4), pow = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 2.5, 5, 10].map((n) => n * pow).find((n) => n >= raw)!;
  const out = [];
  for (let n = Math.floor(min / step) * step; ; n += step) {
    out.push(n);
    if (n >= max) return out.length > 1 ? out : [n, n + step];
  }
}

/** Joins markers that would overlap, so that each group can be told apart and tapped. */
export function groupMarkers<T extends { x: number; y: number }>(points: T[], apart: number): T[][] {
  const out: T[][] = [];
  for (const p of [...points].sort((a, b) => a.x - b.x)) {
    const first = out[out.length - 1]?.[0];
    if (first && Math.hypot(p.x - first.x, p.y - first.y) < apart) out[out.length - 1].push(p);
    else out.push([p]);
  }
  return out;
}

/** Splits entries, newest first, into months. */
export function byMonth(entries: TimelineEntry[]): { month: string; entries: TimelineEntry[] }[] {
  const out: { month: string; entries: TimelineEntry[] }[] = [];
  for (const e of entries) {
    const month = e.date.slice(0, 7);
    if (out[out.length - 1]?.month !== month) out.push({ month, entries: [] });
    out[out.length - 1].entries.push(e);
  }
  return out;
}

/** Where the timeline is: a tab on Insights, or a page of its own while an admin hides Insights. */
export function timelinePath(insightsShown: boolean, vehicleId?: number): string {
  const vehicle = vehicleId ? `vehicle=${vehicleId}` : "";
  return insightsShown ? `/insights?${["tab=timeline", vehicle].filter(Boolean).join("&")}` : `/timeline${vehicle && `?${vehicle}`}`;
}
