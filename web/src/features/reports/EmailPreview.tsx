import type { ReportBar, ReportLayout } from "@/lib/types";
import { cn } from "@/lib/utils";

/**
 * A report as its email shows it. The server picks and words everything
 * (internal/report/html.go); this only draws it, in the app's own colors.
 */
export function EmailPreview({ view }: { view: ReportLayout }) {
  return (
    <div className="grid gap-5 text-sm">
      <div>
        <div className="text-lg font-semibold">{view.name}</div>
        <div className="text-muted-foreground">
          {view.period}
          {view.previous && <> · compared with {view.previous}</>}
        </div>
      </div>
      {view.no_vehicles && <p className="text-muted-foreground">This report has no vehicles.</p>}
      {view.tiles.length > 0 && (
        <div className="grid grid-cols-2 gap-2">
          {view.tiles.flat().map((t) => (
            <div key={t.label} className="min-w-0 rounded-lg border p-3">
              <div className="text-xs text-muted-foreground">{t.label}</div>
              <div className="break-words text-xl font-semibold tabular-nums">{t.value}</div>
              {t.note && <div className="text-xs text-muted-foreground">{t.note}</div>}
            </div>
          ))}
        </div>
      )}
      {(view.due.length > 0 || view.nothing_due) && (
        <Part title="Needs attention">
          {view.nothing_due && <p>Nothing is due.</p>}
          <ul className="grid gap-2">
            {view.due.map((d, i) => (
              <li key={i}>
                {d.badge && (
                  <span className={cn("mr-2 inline-block rounded px-1.5 py-0.5 text-xs font-semibold", d.late ? "bg-destructive/15" : "bg-warning/25")}>
                    {d.badge}
                  </span>
                )}
                {d.text}
              </li>
            ))}
          </ul>
        </Part>
      )}
      {view.money.length > 0 && <Part title="Where the money went"><Bars bars={view.money} /></Part>}
      {view.charts.map((c) => (
        <Part key={c.title} title={c.title}>
          <ol className="flex items-end">
            {c.columns.map((col, i) => (
              <li key={i} className="flex min-w-0 flex-1 flex-col items-center" aria-label={`${col.name}: ${col.full}`}>
                <span className={cn("whitespace-nowrap pb-1 text-[11px]", col.current ? "font-semibold" : "text-muted-foreground")}>{col.label}</span>
                <span aria-hidden className="w-[70%] rounded-t"
                  style={{ height: col.height, background: col.current ? "var(--chart-1)" : "var(--chart-previous)" }} />
                <span aria-hidden className="w-full border-t pt-1 text-center text-[11px] text-muted-foreground">{col.name}</span>
              </li>
            ))}
          </ol>
          {c.sparse && <p className="mt-1.5 text-xs text-muted-foreground">Trends fill in as you add more records.</p>}
        </Part>
      ))}
      {view.vehicles.length > 0 && <Part title="By vehicle"><Bars bars={view.vehicles} /></Part>}
      {view.sections.map((s) => (
        <Part key={s.name} title={s.name}>
          <table className="w-full">
            <tbody>
              {s.rows.map((r) => (
                <tr key={r.label} className="border-b last:border-0">
                  <td className="py-1.5 pr-2 text-muted-foreground">{r.label}</td>
                  <td className="whitespace-nowrap py-1.5 text-right font-medium tabular-nums">{r.value}</td>
                  {view.compare && (
                    <td className="py-1.5 pl-2 text-right text-xs text-muted-foreground tabular-nums">
                      {r.previous && <>was {r.previous}</>}
                      {r.change && <> ({r.change})</>}
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </Part>
      ))}
      {view.estimate && <p className="text-xs text-muted-foreground">{view.estimate}</p>}
    </div>
  );
}

function Part({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section>
      <h3 className="mb-2 font-semibold">{title}</h3>
      {children}
    </section>
  );
}

function Bars({ bars }: { bars: ReportBar[] }) {
  return (
    <ul className="grid gap-3">
      {bars.map((b, i) => (
        <li key={i}>
          <div className="flex justify-between gap-3">
            <span className="min-w-0 break-words">{b.label}</span>
            <span className="shrink-0 font-medium tabular-nums">{b.value}</span>
          </div>
          {b.percent > 0 && (
            <div aria-hidden className="mt-1 h-2.5 rounded bg-muted">
              <div className="h-full rounded-r" style={{ width: `${b.percent}%`, background: "var(--chart-1)" }} />
            </div>
          )}
          {b.sub && <div className="mt-0.5 text-xs text-muted-foreground">{b.sub}</div>}
        </li>
      ))}
    </ul>
  );
}
