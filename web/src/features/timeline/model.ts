import { civilDate, distanceLabel, economyLabel, num, volumeLabel } from "@/lib/format";
import { CHANGED, treadText, treadUnit, type TireEvent } from "@/features/tires/model";

export type TimelineType = "fuel" | "service" | "upgrades" | "expenses" | "tires" | "issues";

export interface TimelineNote { type: "tires" | "issues"; kind: string; detail: string }

export interface TimelineEntry {
  type: TimelineType; kind: string; id: number; date: string; odometer: number | null; title: string; detail: string; cost_cents: number | null;
  volume: number | null; volume_unit: string; economy: number | null; lowest_um: number | null; priority: string; open: boolean; notes: TimelineNote[];
}

export interface TimelinePage { types: TimelineType[]; entries: TimelineEntry[]; total: number; odometer_unit: "mi" | "km"; economy_unit: string }

export const TYPE_LABEL: Record<TimelineType, string> = {
  fuel: "Fill-ups", service: "Service", upgrades: "Upgrades", expenses: "Expenses", tires: "Tires", issues: "Issues",
};

type Units = Pick<TimelinePage, "odometer_unit" | "economy_unit">;

const tireWord = (kind: string) => CHANGED[kind as TireEvent["kind"]] ?? "Changed";
const list = (...parts: (string | false | null | undefined)[]) => parts.filter(Boolean).join(", ");

/** The heading of an entry and the line under it. */
export function wording(e: TimelineEntry, u: Units): { title: string; detail: string } {
  switch (e.type) {
    case "fuel":
      return { title: "Fill-up", detail: list(e.volume != null && `${num(e.volume, 2)} ${volumeLabel(e.volume_unit)}`,
        e.economy != null && `${num(e.economy, 1)} ${economyLabel(u.economy_unit)}`, e.detail) };
    case "upgrades":
      return { title: e.title, detail: `${e.kind === "removed" ? "Upgrade removed" : "Upgrade installed"}${e.detail ? `, ${e.detail}` : ""}` };
    case "tires":
      return { title: `Tires: ${tireWord(e.kind).toLowerCase()}`, detail: list(e.detail, e.lowest_um != null && `lowest ${treadText(e.lowest_um, treadUnit(u.odometer_unit))}`) };
    case "issues":
      return { title: e.title, detail: e.kind === "fixed" ? `Issue fixed${e.detail ? ` with ${e.detail}` : ""}`
        : list("Issue noticed", e.priority !== "normal" && `${e.priority} priority`, e.open && "still open") };
    default:
      return { title: e.title, detail: e.detail };
  }
}

export const noteText = (n: TimelineNote) =>
  n.type === "issues" ? `Fixed: ${n.detail}` : `Tires ${tireWord(n.kind).toLowerCase()}: ${n.detail}`;

export const when = (e: TimelineEntry, u: Units) =>
  `${civilDate(e.date)}${e.odometer != null ? ` at ${num(e.odometer)} ${distanceLabel(u.odometer_unit)}` : ""}`;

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
