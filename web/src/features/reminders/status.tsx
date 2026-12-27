import { AlertTriangle, TrendingUp } from "lucide-react";
import { civilDate, num } from "@/lib/format";
import type { Reminder, ReminderEstimate } from "@/lib/types";
import { Badge } from "@/components/ui/misc";
import { oldReading } from "./schedule";

export function StatusBadge({ status, estimated }: { status: Reminder["status"]; estimated?: boolean }) {
  const map = {
    ok: { v: "success", t: "OK" },
    upcoming: { v: "warning", t: "Approaching" },
    due: { v: "destructive", t: "Due" },
    overdue: { v: "destructive", t: "Past due" },
  } as const;
  const m = map[status];
  const est = estimated && status !== "ok";
  return (
    <Badge
      variant={m.v}
      className="whitespace-nowrap"
      title={est ? "Estimated from your recent driving, not a recorded odometer reading" : undefined}
    >
      {status !== "ok" && <AlertTriangle className="mr-1 size-3.5" aria-hidden />}
      {m.t}
      {est && <span className="ml-1 font-normal">(est.)</span>}
    </Badge>
  );
}

/** Short "due around" text for a projection, e.g. "due around Jan 3 (est.)". */
export function estimateText(e: ReminderEstimate): string {
  const when = civilDate(e.due_date);
  const tag = e.confidence === "low" ? "rough est." : "est.";
  return e.days_remaining >= 0 ? `due around ${when} (${tag})` : `likely passed around ${when} (${tag})`;
}

export function dueText(r: Reminder) {
  const parts: string[] = [];
  if (r.distance_remaining != null) {
    // With an estimate alongside, make clear this figure is from the last real reading.
    const at = r.estimate || r.estimate_unavailable === "stale" ? " at last reading" : "";
    parts.push(r.distance_remaining >= 0 ? `${num(r.distance_remaining)} ${r.odometer_unit} to go${at}` : `${num(-r.distance_remaining)} ${r.odometer_unit} over`);
  }
  if (r.days_remaining != null)
    parts.push(r.days_remaining >= 0 ? `in ${r.days_remaining} days` : `${-r.days_remaining} days late`);
  if (r.estimate) parts.push(estimateText(r.estimate));
  return parts.join(", ");
}

export const reasonText: Record<string, string> = {
  archived: "the vehicle is archived",
  too_few: "it needs at least two odometer readings",
  short_history: "only a short history of readings",
  stale: "no recent mileage",
  not_driven: "no distance was logged recently",
  few_readings: "based on only a few readings",
  irregular: "long gaps between readings, so the rate may not hold",
  aging_readings: "the last reading was a while ago",
};

/** Asks for a newer odometer reading when the last one is too old for a good estimate, or for any. */
export function readingPrompt(r: Reminder): string | null {
  const last = oldReading(r);
  return last && `No mileage logged since ${civilDate(last)}. Add a reading to see ${r.estimate ? "a better" : "an estimated"} date.`;
}

/**
 * One muted line explaining a vehicle's mileage projection: the estimated
 * odometer, the driving rate and how confident it is. It is the same for every
 * schedule on a vehicle, so lists show it once per vehicle.
 */
export function EstimateNote({ r }: { r: Reminder }) {
  const e = r.estimate;
  const prompt = readingPrompt(r);
  if (!e) return prompt && <p className="text-xs text-muted-foreground">{prompt}</p>;
  const u = r.odometer_unit;
  const basis = `${e.readings} readings over ${e.span_days} days, last on ${civilDate(e.last_reading_date)}`;
  return (
    <div className="flex items-start gap-1 text-xs text-muted-foreground" title={basis}>
      <TrendingUp className="mt-0.5 size-3 shrink-0" aria-hidden />
      <span>
        About {num(e.odometer)} {u} today at {num(e.rate_per_day, e.rate_per_day < 10 ? 1 : 0)} {u}/day,{" "}
        <span className={e.confidence === "low" ? "font-medium" : undefined}>{e.confidence} confidence</span>
        {e.reason && reasonText[e.reason] ? ` (${reasonText[e.reason]})` : ""}
        {prompt && `. ${prompt}`}
        <span className="sr-only">. Basis: {basis}.</span>
      </span>
    </div>
  );
}
