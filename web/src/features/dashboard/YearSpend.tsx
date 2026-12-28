import * as React from "react";
import { distanceLabel, distanceWord, economyLabel, money, moneyAmount, num, volumeLabel } from "@/lib/format";
import { useShown } from "@/lib/features";
import type { Dashboard } from "@/lib/types";
import { ErrorBox } from "@/components/ui/misc";

/** The year's spending: a total, one bar, and four labelled amounts. Without figures the filter still stands, to try another vehicle. */
export function YearSpend({ d, error, filter }: { d?: Dashboard; error?: unknown; filter: React.ReactNode }) {
  return (
    <section>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-xl font-semibold">{d ? `${money(d.ytd.total_cents, d.units.currency)} spent in ${d.ytd.year}` : "Spending"}</h2>
        {filter}
      </div>
      {d ? <Figures d={d} /> : <div className="mt-4"><ErrorBox error={error} /></div>}
    </section>
  );
}

function Figures({ d }: { d: Dashboard }) {
  const y = d.ytd, cur = d.units.currency, per = `a ${distanceWord(d.units.distance)}`;
  const distance = `${num(y.distance)} ${distanceLabel(d.units.distance)}`;
  const shown = useShown();
  // A hidden kind with money in it stays, so the amounts still add up to the total.
  const parts = [
    { name: "Fuel", cents: y.fuel_cents, color: "var(--chart-1)" },
    { name: "Service", cents: y.service_cents, color: "var(--chart-2)" },
    { name: "Upgrades", cents: y.upgrade_cents, color: "var(--chart-3)" },
    { name: "Other", cents: y.expense_cents, color: "var(--chart-4)" },
  ].filter((p) => p.cents > 0 || (p.name === "Upgrades" ? shown("upgrades") : p.name !== "Other" || shown("expenses")));
  const about = y.distance_estimated || y.cost_estimated;
  return (
    <>
      <div className="mt-2 grid gap-1 text-muted-foreground">
        {y.cost_per_distance != null ? (
          <p>
            That's {about && "about "}{moneyAmount(y.cost_per_distance, cur, 3)} {per} over {distance}
            {y.fuel_cost_per_distance != null && <>, or {moneyAmount(y.fuel_cost_per_distance, cur, 3)} for fuel alone</>}.
          </p>
        ) : y.distance > 0 && <p>{about && "About "}{distance} driven{y.no_fuel && `, with no fuel logged in ${y.year}`}.</p>}
        {y.fill_ups > 0 && (
          <p>
            {num(y.fill_ups)} {y.fill_ups === 1 ? "fill-up" : "fill-ups"}, {num(y.volume, 1)} {volumeLabel(d.units.volume)}
            {y.avg_price_per_unit != null && <> at {moneyAmount(y.avg_price_per_unit, cur, 3)} on average</>}.
            {d.overall_economy != null && <> All-time average: {num(d.overall_economy, 1)} {economyLabel(d.units.economy)}.</>}
          </p>
        )}
        {about && <p className="text-sm">The distance is an estimate from readings before and after January 1.</p>}
      </div>
      {y.total_cents > 0 && (
        <div className="mt-4 flex h-8 gap-0.5 overflow-hidden rounded-sm" aria-hidden>
          {parts.filter((p) => p.cents > 0).map((p) => <div key={p.name} style={{ flexGrow: p.cents, background: p.color }} />)}
        </div>
      )}
      <dl className="mt-3 grid-pair grid gap-x-6 gap-y-2 sm:grid-cols-4">
        {parts.map((p) => (
          <div key={p.name}>
            <dt className="flex items-center gap-2 text-sm text-muted-foreground">
              <span aria-hidden className="size-2.5 rounded-[2px]" style={{ background: p.color }} />{p.name}
            </dt>
            <dd className="text-lg font-semibold tabular-nums">{money(p.cents, cur)}</dd>
          </div>
        ))}
      </dl>
    </>
  );
}
