import { civilDate, num } from "@/lib/format";
import type { Reminder } from "@/lib/types";
import { expectedDate } from "./schedule";
import { reasonText } from "./status";

const plural = (n: number, word: string) => `${num(n)} ${word}${n === 1 ? "" : "s"}`;
const inDays = (d: number) => (d === 0 ? "today" : d > 0 ? `in ${plural(d, "day")}` : `${plural(-d, "day")} ago`);

/** What the tiles and the list both say about a scheduled service: when it is due, when to expect it, how often it repeats. */
export function scheduleFacts(r: Reminder): {
  due: { value: string; notes: string[] };
  /** Missing once the service is done. */
  expected?: { label: string; value: string; note?: string };
  repeats: string;
} {
  const u = r.odometer_unit;
  const byMileage = r.due_mode !== "date" && r.due_odometer != null;
  const byDate = r.due_mode !== "distance" && !!r.due_date;
  const left = r.completed ? null : r.distance_remaining;
  const notes: string[] = [];
  if (r.kind === "tires" && byMileage) notes.push("estimated from the tread");
  if (byMileage && byDate) notes.push(`or ${civilDate(r.due_date)}`);
  if (left != null) {
    const at = r.estimate || r.estimate_unavailable === "stale" ? " at last reading" : "";
    notes.push(`${num(Math.abs(left))} ${u} ${left >= 0 ? "left" : "over"}${at}`);
  }
  const repeats = [
    r.interval_distance && `${num(r.interval_distance)} ${u}`,
    r.interval_months && plural(r.interval_months, "month"),
  ].filter(Boolean).join(" or ");
  return {
    due: { value: byMileage ? `${num(r.due_odometer)} ${u}` : byDate ? civilDate(r.due_date) : "—", notes },
    expected: r.completed ? undefined : expectation(r, left),
    repeats: r.kind === "tires" ? "With each set" : repeats ? `Every ${repeats}` : "One time",
  };
}

function expectation(r: Reminder, left: number | null | undefined) {
  const e = expectedDate(r);
  if (e) {
    const passed = e.days < 0 && e.estimated ? "likely passed " : "";
    const rough = e.estimated && r.estimate?.confidence === "low" ? ", rough estimate" : "";
    return { label: e.estimated ? "Expected (est.)" : "Expected", value: civilDate(e.date), note: passed + inDays(e.days) + rough };
  }
  if (left != null && left <= 0) return { label: "Expected", value: "Now", note: "mileage reached" };
  return {
    label: "Expected", value: "—",
    note: r.estimate_unavailable ? `No estimate: ${reasonText[r.estimate_unavailable] ?? "not enough data"}` : undefined,
  };
}
