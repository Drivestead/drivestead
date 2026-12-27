import { Link } from "react-router";
import { distanceLabel, distanceWord, economyLabel, moneyAmount, num, shortNames } from "@/lib/format";
import type { Dashboard, Vehicle } from "@/lib/types";
import { cn } from "@/lib/utils";
import { Band } from "@/components/ui/misc";

const MOST = 6;

/** Every vehicle at a glance, with its odometer as the figure to read. */
export function Garage({ vehicles, d }: { vehicles: Vehicle[]; d: Dashboard }) {
  const active = vehicles.filter((v) => !v.archived);
  if (!active.length) return null;
  const names = shortNames(active);
  const shown = active.slice(0, MOST);
  const wide = shown.length < 3; // room for the largest figures on a computer
  return (
    <Band className="pb-5 pt-2 md:pb-9 md:pt-7">
      <div className={cn("grid gap-x-4 gap-y-6 md:gap-x-10 md:gap-y-9", shown.length > 1 && "grid-pair sm:grid-cols-2", !wide && "lg:grid-cols-3")}>
        {shown.map((v) => {
          const st = d.vehicles.find((x) => x.vehicle_id === v.id);
          return (
            <Link key={v.id} to={`/vehicles/${v.id}`} className="group block min-w-0 rounded-sm focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ring">
              <h2 className="text-lg font-medium leading-tight wrap-anywhere group-hover:underline md:text-2xl">{names.get(v.id)}</h2>
              {v.current_odometer ? (
                <p className={cn("mt-1 text-[clamp(1.625rem,8.6vw,2.125rem)] font-semibold leading-none tabular-nums md:mt-2", wide ? "md:text-7xl" : "md:text-5xl")}>
                  {num(v.current_odometer)}
                  <span className={cn("ml-1 text-base font-medium md:ml-2", wide ? "md:text-3xl" : "md:text-2xl")}>{distanceLabel(v.odometer_unit)}</span>
                </p>
              ) : <p className="mt-2 text-muted-foreground">No readings yet</p>}
              {st?.last_economy != null && (
                <p className="mt-3 text-sm tabular-nums md:mt-4 md:text-lg">{num(st.last_economy, 1)} {economyLabel(d.units.economy)} last fill-up</p>
              )}
              {(st?.avg_economy != null || st?.total_cost_per_distance != null) && (
                <p className="text-sm tabular-nums text-muted-foreground md:text-lg">
                  {[
                    st.avg_economy != null && `${num(st.avg_economy, 1)} average`,
                    st.total_cost_per_distance != null && `${moneyAmount(st.total_cost_per_distance, d.units.currency)} a ${distanceWord(d.units.distance)}`,
                  ].filter(Boolean).join(", ")}
                </p>
              )}
              {v.access !== "owner" && <p className="text-sm text-muted-foreground">{v.owner_username ? `Shared by ${v.owner_username}` : "Shared with you"}</p>}
            </Link>
          );
        })}
      </div>
      {active.length > MOST && (
        <Link to="/vehicles" className="mt-4 inline-flex min-h-11 items-center text-sm font-medium underline underline-offset-4">All {active.length} vehicles</Link>
      )}
    </Band>
  );
}
