import { distanceLabel, economyLabel, moneyAmount, num, volumeLabel } from "@/lib/format";
import type { Frequency, MetricKind, PeriodKind, Report, ReportInput, ReportResult } from "@/lib/types";

type Units = ReportResult["units"];

/** One metric value with its unit, matching the email (internal/report/render.go). */
export function formatValue(kind: MetricKind, v: number | null | undefined, u: Units): string {
  if (v == null) return "n/a";
  const dl = distanceLabel(u.distance);
  const vl = volumeLabel(u.volume);
  switch (kind) {
    case "distance": return `${num(v, 0)} ${dl}`;
    case "volume": return `${num(v, 1)} ${vl}`;
    case "economy": return `${num(v, 1)} ${economyLabel(u.economy)}`;
    case "money": return moneyAmount(v, u.currency, 2);
    case "price_per_volume": return `${moneyAmount(v, u.currency, 3)}/${vl}`;
    case "cost_per_distance": return `${moneyAmount(v, u.currency, 3)}/${dl}`;
    default: return num(v, 0);
  }
}

/** Signed percentage change, or "" when there is nothing to compare. */
export function change(cur: number | null | undefined, prev: number | null | undefined): string {
  if (cur == null || prev == null) return "";
  if (prev === 0) return cur === 0 ? "0%" : "";
  const pct = ((cur - prev) / Math.abs(prev)) * 100;
  if (Math.abs(pct) < 0.5) return "0%";
  return `${pct > 0 ? "+" : ""}${pct.toFixed(0)}%`;
}

export const periodLabels: Record<PeriodKind, string> = {
  previous_month: "Previous month",
  previous_week: "Previous week (Mon to Sun)",
  previous_quarter: "Previous quarter",
  previous_year: "Previous year",
  month_to_date: "Month to date",
  year_to_date: "Year to date",
  last_n_days: "Last N days",
};

export const frequencyLabels: Record<Frequency, string> = {
  none: "Don't send automatically",
  weekly: "Weekly",
  monthly: "Monthly",
  quarterly: "Quarterly (Jan, Apr, Jul, Oct)",
  yearly: "Yearly (January)",
};

export const weekdays = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];

export function ordinal(n: number): string {
  const s = ["th", "st", "nd", "rd"];
  const v = n % 100;
  return n + (s[(v - 20) % 10] || s[v] || s[0]);
}

export function hourLabel(h: number): string {
  return new Date(2000, 0, 1, h).toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
}

/** "Monthly on the 1st at 7:00 AM", "On demand only", ... */
export function scheduleText(r: Pick<ReportInput, "frequency" | "day_of_week" | "day_of_month" | "send_hour" | "enabled">): string {
  if (r.frequency === "none") return "On demand only";
  const at = `at ${hourLabel(r.send_hour)}`;
  const dom = r.day_of_month === 0 ? "the last day" : `the ${ordinal(r.day_of_month ?? 1)}`;
  let s: string;
  switch (r.frequency) {
    case "weekly": s = `Every ${weekdays[r.day_of_week ?? 1]} ${at}`; break;
    case "monthly": s = `Monthly on ${dom} ${at}`; break;
    case "quarterly": s = `Quarterly on ${dom} ${at}`; break;
    default: s = `Every January on ${dom} ${at}`;
  }
  return r.enabled ? s : `${s} (paused)`;
}

export function periodText(r: Pick<ReportInput, "period_kind" | "period_days">): string {
  if (r.period_kind === "last_n_days") return `Last ${r.period_days ?? "N"} days`;
  return periodLabels[r.period_kind];
}

/** Starting point for a new report: the owner's own example. */
export const monthlyPreset: ReportInput = {
  name: "Monthly summary",
  metrics: ["distance", "fuel_economy", "fuel_spend", "total_spend"],
  vehicle_scope: "all",
  vehicle_ids: [],
  period_kind: "previous_month",
  period_days: null,
  compare_previous: true,
  per_vehicle: true,
  frequency: "monthly",
  day_of_week: null,
  day_of_month: 1,
  send_hour: 7,
  attach_csv: false,
  enabled: true,
};

export function toInput(r: Report): ReportInput {
  const { name, metrics, vehicle_scope, vehicle_ids, period_kind, period_days, compare_previous, per_vehicle,
    frequency, day_of_week, day_of_month, send_hour, attach_csv, enabled } = r;
  return { name, metrics, vehicle_scope, vehicle_ids, period_kind, period_days, compare_previous, per_vehicle,
    frequency, day_of_week, day_of_month, send_hour, attach_csv, enabled };
}
