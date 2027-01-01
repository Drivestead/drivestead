import { moneyAmount } from "@/lib/format";
import type { ReportMetric, ReportResult, ReportSection } from "@/lib/types";
import { change, formatValue } from "@/features/reports/reportFormat";

/**
 * Whether anything happened in the period compared with. Without records its
 * totals come out as zeros, which are not figures to compare against.
 */
export function hasEarlier(s: ReportSection): boolean {
  return Object.values(s.previous ?? {}).some((v) => v != null && v !== 0);
}

/** A change in words, so that it doesn't rest on an arrow or a color. */
export function comparison(m: ReportMetric, s: ReportSection, units: ReportResult["units"]): string {
  if (!s.previous) return "";
  const p = hasEarlier(s) ? s.previous[m.key] : null;
  if (p == null) return "No earlier figure";
  const was = `${s.previous_estimated?.includes(m.key) ? "~" : ""}${formatValue(m.kind, p, units)}`;
  const ch = change(s.values[m.key], p);
  if (ch === "") return `was ${was}`;
  if (ch === "0%") return `No change from ${was}`;
  return ch.startsWith("+") ? `▲ up ${ch.slice(1)} from ${was}` : `▼ down ${ch.slice(1)} from ${was}`;
}

const parts = [["fuel_spend", "Fuel"], ["maintenance_spend", "Maintenance"], ["repair_spend", "Repairs"], ["upgrade_spend", "Upgrades"], ["other_spend", "Other expenses"]] as const;

/** The period's spending by kind, biggest first, leaving out what had none either time. */
export function spendParts(s: ReportSection): { label: string; value: number; previous: number | null }[] {
  return parts
    .map(([key, label]) => ({ label, value: s.values[key] ?? 0, previous: hasEarlier(s) ? s.previous?.[key] ?? null : null }))
    .filter((r) => r.value > 0 || (r.previous ?? 0) > 0)
    .sort((a, b) => b.value - a.value);
}

/** Bar length against the longest; anything above zero stays visible. */
export function barPercent(v: number, top: number): number {
  return v > 0 && top > 0 ? Math.max(2, Math.round((v / top) * 100)) : 0;
}

/** "9¢ cheaper" for dollar-like currencies, the amount for the rest. */
export function priceGap(gap: number, currency: string): string {
  const size = Math.abs(gap);
  if (size < 0.005) return "About the same";
  const inCents = ["USD", "CAD", "AUD", "NZD"].includes(currency.toUpperCase()) && size < 1;
  return `${inCents ? `${Math.round(size * 100)}¢` : moneyAmount(size, currency, 3)} ${gap < 0 ? "cheaper" : "more"}`;
}

/** "2026-03" as "Mar 2026". */
export function monthLabel(month: string): string {
  const [y, m] = month.split("-").map(Number);
  return new Date(y, m - 1, 1).toLocaleDateString("en-US", { month: "short", year: "numeric" });
}
