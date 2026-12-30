import * as React from "react";
import { Link } from "react-router";
import { distanceLabel, distanceWord, economyLabel, moneyAmount, num, shortNames } from "@/lib/format";
import { useReminders } from "@/lib/queries";
import type { Dashboard, User, Vehicle } from "@/lib/types";
import { cn } from "@/lib/utils";
import { Band } from "@/components/ui/misc";
import { Thumb } from "@/features/vehicles/Thumb";
import { BOX } from "@/components/ui/titled-box";
import { mostRecent } from "./recent";
import { ServiceRoad } from "./ServiceRoad";
import { TankBars } from "./TankBars";

const MOST = 2;

/** One vehicle's figures as text. Those it doesn't have yet are undefined. */
interface Row {
  v: Vehicle;
  name: string;
  odometer?: string;
  last?: string;
  average?: string;
  cost?: string;
  shared?: string;
  tanks: number[];
  averageOf: number | null;
}

/** The vehicles used last at a glance, in the style the user picked. */
export function HomeVehicles({ style, vehicles, d }: { style: User["home_vehicles"]; vehicles: Vehicle[]; d: Dashboard }) {
  const active = vehicles.filter((v) => !v.archived);
  if (!active.length) return null;
  const names = shortNames(active);
  const rows = mostRecent(active, d.vehicles, MOST).map((v): Row => {
    const st = d.vehicles.find((x) => x.vehicle_id === v.id);
    return {
      v,
      name: names.get(v.id) ?? "",
      odometer: v.current_odometer ? num(v.current_odometer) : undefined,
      last: st?.last_economy != null ? num(st.last_economy, 1) : undefined,
      average: st?.avg_economy != null ? num(st.avg_economy, 1) : undefined,
      cost: st?.total_cost_per_distance != null ? moneyAmount(st.total_cost_per_distance, d.units.currency) : undefined,
      shared: v.access === "owner" ? undefined : v.owner_username ? `Shared by ${v.owner_username}` : "Shared with you",
      tanks: st?.recent_economy ?? [],
      averageOf: st?.avg_economy ?? null,
    };
  });
  const all = active.length > MOST && (
    <Link to="/vehicles" className="inline-flex min-h-11 items-center text-sm font-medium underline underline-offset-4">All {active.length} vehicles</Link>
  );
  if (style === "road") return <Roads rows={rows} d={d} all={all} />;
  return (
    <div className={all ? "mb-1" : "mb-3 md:mb-5"}>
      {style === "table" ? <Table rows={rows} d={d} /> : (
        <div className={cn(BOX, "divide-y divide-input/40", rows.length > 1 && "lg:grid lg:grid-cols-2 lg:divide-x lg:divide-y-0")}>
          {rows.map((r) => (
            <Link key={r.v.id} to={`/vehicles/${r.v.id}`} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 hover:bg-accent/60 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring md:gap-x-5 md:px-5 md:py-3">
              {style === "photos" && <Thumb v={r.v} className="-ml-1 h-12 w-18 shrink-0 rounded-md md:h-20 md:w-32" iconClassName="size-6" />}
              <Name r={r} />
              {style === "bars" && <TankBars tanks={r.tanks} average={r.averageOf} unit={economyLabel(d.units.economy)} />}
              <Economy r={r} d={d} />
            </Link>
          ))}
        </div>
      )}
      {all}
    </div>
  );
}

const odometer = (r: Row) => (r.odometer ? `${r.odometer} ${distanceLabel(r.v.odometer_unit)}` : "No readings yet");

/** "33.3 avg, $0.18 a mile", as far as they are known. */
const rest = (r: Row, d: Dashboard) =>
  [r.average && `${r.average} avg`, r.cost && `${r.cost} a ${distanceWord(d.units.distance)}`].filter(Boolean).join(", ");

function Name({ r }: { r: Row }) {
  return (
    <div className="min-w-0 flex-1 basis-24">
      <h2 className="text-lg font-semibold leading-tight wrap-anywhere">{r.name}</h2>
      <p className={cn("tabular-nums", !r.odometer && "text-muted-foreground")}>{odometer(r)}</p>
      {r.shared && <p className="text-sm text-muted-foreground">{r.shared}</p>}
    </div>
  );
}

function Economy({ r, d }: { r: Row; d: Dashboard }) {
  return (
    <div className="ml-auto text-right tabular-nums">
      {r.last && <p className="font-semibold"><span className="sr-only">Last fill-up: </span>{r.last} {economyLabel(d.units.economy)}</p>}
      <p className="text-sm text-muted-foreground">{rest(r, d)}</p>
    </div>
  );
}

function Roads({ rows, d, all }: { rows: Row[]; d: Dashboard; all: React.ReactNode }) {
  const reminders = useReminders();
  return (
    <Band className="pb-3 md:pb-5 md:pt-2">
      <div className={cn("grid gap-2", rows.length > 1 && "lg:grid-cols-2 lg:items-end lg:gap-10")}>
        {rows.map((r, i) => (
          <Link key={r.v.id} to={`/vehicles/${r.v.id}`} className="block min-w-0 rounded-sm focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring">
            <div className="flex flex-wrap items-baseline justify-between gap-x-3 tabular-nums">
              <div className="flex min-w-0 flex-wrap items-baseline gap-x-2">
                <h2 className="text-lg font-semibold leading-tight wrap-anywhere">{r.name}</h2>
                <p className={r.odometer ? undefined : "text-muted-foreground"}>{odometer(r)}</p>
                {r.shared && <p className="text-sm text-muted-foreground">{r.shared}</p>}
              </div>
              {r.last && <p className="text-lg font-semibold leading-tight"><span className="sr-only">Last fill-up: </span>{r.last} {economyLabel(d.units.economy)}</p>}
            </div>
            <ServiceRoad reminders={reminders.data} vehicleId={r.v.id} second={i % 2 === 1}>
              <p className="text-muted-foreground">{rest(r, d)}</p>
            </ServiceRoad>
          </Link>
        ))}
      </div>
      {all}
    </Band>
  );
}

function Table({ rows, d }: { rows: Row[]; d: Dashboard }) {
  const el = economyLabel(d.units.economy);
  const cell = "px-1.5 py-2 last:pr-3 md:px-5 md:last:pr-5";
  // Readings are in each vehicle's own unit, so it's only in the heading when they agree.
  const units = new Set(rows.map((r) => r.v.odometer_unit));
  const unit = units.size === 1 ? rows[0].v.odometer_unit : null;
  return (
    <div className={cn(BOX, "overflow-x-auto")}>
      <table className="w-full text-right tabular-nums">
        <thead className="bg-secondary text-sm leading-tight">
          <tr>
            <th scope="col" className="py-1.5 pl-3 text-left font-medium md:pl-5">Vehicle</th>
            {[unit === "mi" ? "Miles" : unit === "km" ? "Km" : "Odometer", `Last ${el}`, `Avg ${el}`, `Cost per ${distanceWord(d.units.distance)}`].map((h) => (
              <th key={h} scope="col" className={cn(cell, "py-1.5 font-medium")}>{h}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.v.id} className="border-t border-input/40">
              <th scope="row" className="min-w-26 pl-3 text-left font-semibold leading-tight md:pl-5">
                <Link to={`/vehicles/${r.v.id}`} className="flex min-h-11 flex-col justify-center py-1 underline-offset-4 wrap-anywhere hover:underline focus-visible:outline-2 focus-visible:outline-ring">
                  {r.name}
                  {r.shared && <span className="text-sm font-normal text-muted-foreground">{r.shared}</span>}
                </Link>
              </th>
              <td className={cn(cell, "whitespace-nowrap font-semibold")}>{r.odometer ? unit ? r.odometer : odometer(r) : "–"}</td>
              <td className={cn(cell, "font-semibold")}>{r.last ?? "–"}</td>
              <td className={cell}>{r.average ?? "–"}</td>
              <td className={cell}>{r.cost ?? "–"}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
