import { AlertTriangle } from "lucide-react";
import { civilDate } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { ReportResult, ReportSection } from "@/lib/types";
import { change, formatValue } from "./reportFormat";

/** Renders a generated report (a live preview or a stored run). */
export function ReportView({ result, className }: { result: ReportResult; className?: string }) {
  const compare = !!result.previous_label;
  const sections: ReportSection[] = [result.total, ...result.vehicles];
  return (
    <div className={cn("grid gap-4", className)}>
      <div>
        <div className="text-xs font-medium uppercase tracking-wide text-muted-foreground">{result.name || "Untitled report"}</div>
        <div className="text-lg font-semibold">{result.period_label}</div>
        <div className="text-sm text-muted-foreground">
          {civilDate(result.period_start)} to {civilDate(result.period_end)}
          {compare && <> · compared with {result.previous_label}</>}
        </div>
      </div>
      {result.vehicle_count === 0 && (
        <p className="flex items-center gap-2 text-sm text-muted-foreground"><AlertTriangle className="size-4" /> No vehicles in this report.</p>
      )}
      {sections.map((s) => (
        <div key={s.vehicle_id ?? "total"}>
          <h3 className="mb-1 text-sm font-semibold">{s.name}</h3>
          <table className="w-full text-sm">
            <tbody>
              {result.metrics.map((m) => {
                if (!(m.key in s.values)) return null;
                const v = s.values[m.key];
                const p = compare && !m.snapshot ? s.previous?.[m.key] : undefined;
                const ch = p !== undefined ? change(v, p) : "";
                return (
                  <tr key={m.key} className="border-b last:border-0">
                    <td className="py-1.5 pr-2 text-muted-foreground" title={m.help || undefined}>{m.label}</td>
                    <td className="whitespace-nowrap py-1.5 text-right font-medium tabular-nums">{s.estimated?.includes(m.key) && "~"}{formatValue(m.kind, v, result.units)}
                      {v == null && s.no_fuel && m.kind === "cost_per_distance" && <div className="text-xs font-normal text-muted-foreground">No fuel logged</div>}
                    </td>
                    {compare && (
                      <td className="hidden py-1.5 pl-3 text-right text-xs text-muted-foreground tabular-nums sm:table-cell">
                        {p !== undefined && <>was {s.previous_estimated?.includes(m.key) && "~"}{formatValue(m.kind, p, result.units)}</>}
                      </td>
                    )}
                    {compare && (
                      <td className="w-14 py-1.5 pl-2 text-right text-xs font-medium tabular-nums">{ch}</td>
                    )}
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      ))}
      {sections.some((s) => s.estimated?.length || s.previous_estimated?.length) && (
        <p className="text-xs text-muted-foreground">~ Estimated: miles between two odometer readings are spread evenly over the time between them.</p>
      )}
      {result.attention.length > 0 && (
        <div>
          <h3 className="mb-1 text-sm font-semibold">Scheduled services needing attention</h3>
          <ul className="list-inside text-sm text-muted-foreground">
            {result.attention.map((a, i) => <li key={i}>{a}</li>)}
          </ul>
        </div>
      )}
    </div>
  );
}
