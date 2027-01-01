import * as React from "react";
import { Fuel, Wallet } from "lucide-react";
import { distanceLabel, distanceWord, economyLabel, money, moneyAmount, num, volumeLabel } from "@/lib/format";
import { useShown } from "@/lib/features";
import type { Dashboard } from "@/lib/types";
import { Split } from "@/components/SpendSplit";
import { Facts, TitledBox } from "@/components/ui/titled-box";

/** The last twelve months' spending: a total, one bar, four labelled amounts, and what that makes per mile. */
export function YearSpend({ d, className }: { d: Dashboard; className?: string }) {
  const y = d.last_12_months, cur = d.units.currency, word = distanceWord(d.units.distance);
  const shown = useShown();
  // A hidden kind with money in it stays, so the amounts still add up to the total.
  const parts = [
    { name: "Fuel", cents: y.fuel_cents, color: "var(--chart-1)" },
    { name: "Service", cents: y.service_cents, color: "var(--chart-2)" },
    { name: "Upgrades", cents: y.upgrade_cents, color: "var(--chart-3)" },
    { name: "Other", cents: y.expense_cents, color: "var(--chart-4)" },
  ].filter((p) => p.cents > 0 || (p.name === "Upgrades" ? shown("upgrades") : p.name !== "Other" || shown("expenses")));
  const estimated = y.distance_estimated || y.cost_estimated;
  const about = estimated ? "About " : "";
  return (
    <TitledBox title="Spent in the last 12 months" icon={Wallet} className={className}
      aside={<span className="text-xl font-semibold tabular-nums">{money(y.total_cents, cur)}</span>}>
      <div className="grid gap-3">
        <Split parts={parts} currency={cur} />
        <Facts className="border-t pt-2.5" items={[
          y.cost_per_distance != null && [`Cost per ${word}`, about + moneyAmount(y.cost_per_distance, cur, 3)],
          y.fuel_cost_per_distance != null && [`Fuel per ${word}`, about + moneyAmount(y.fuel_cost_per_distance, cur, 3)],
          y.distance > 0 && ["Driven", `${about}${num(y.distance)} ${distanceLabel(d.units.distance)}`],
        ]} />
        {estimated && <p className="text-sm text-muted-foreground">The distance is an estimate from readings before and after these 12 months began.</p>}
        {y.distance > 0 && y.no_fuel && <p className="text-sm text-muted-foreground">No fuel logged in the last 12 months.</p>}
      </div>
    </TitledBox>
  );
}

/** The same months' fill-ups, and the chart of fuel economy by month when there is enough for one. */
export function YearFuel({ d, chart, className }: { d: Dashboard; chart: React.ReactNode; className?: string }) {
  const y = d.last_12_months, unit = economyLabel(d.units.economy);
  if (!y.fill_ups && !chart && d.overall_economy == null) return null;
  return (
    <TitledBox title="Fuel, last 12 months" icon={Fuel} className={className}>
      <Facts items={[
        ["Fill-ups", num(y.fill_ups)],
        y.fill_ups > 0 && ["Bought", `${num(y.volume, 1)} ${volumeLabel(d.units.volume)}`],
        y.avg_price_per_unit != null && ["Average price", moneyAmount(y.avg_price_per_unit, d.units.currency, 3)],
      ]} />
      {(chart || d.overall_economy != null) && (
        <div className="mb-2 mt-2.5 flex flex-wrap justify-between gap-x-4 border-t pt-2.5 text-sm">
          {chart && <h3 className="font-medium">{unit} by month</h3>}
          {d.overall_economy != null && <p className="text-muted-foreground">All-time average: {num(d.overall_economy, 1)} {unit}</p>}
        </div>
      )}
      {chart}
    </TitledBox>
  );
}
