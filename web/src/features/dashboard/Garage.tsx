import { Link } from "react-router";
import { distanceLabel, distanceWord, economyLabel, moneyAmount, num, shortNames } from "@/lib/format";
import type { Dashboard, Vehicle } from "@/lib/types";
import { cn } from "@/lib/utils";
import { Band } from "@/components/ui/misc";
import { mostRecent } from "./recent";

const MOST = 2;
const BOX = "rounded-lg border border-input/60 bg-background/40 p-3 md:px-5 md:py-4";

/** The vehicles used last at a glance, with the odometer as the figure to read. */
export function Garage({ vehicles, d }: { vehicles: Vehicle[]; d: Dashboard }) {
  const active = vehicles.filter((v) => !v.archived);
  if (!active.length) return null;
  const names = shortNames(active);
  const shown = mostRecent(active, d.vehicles, MOST);
  return (
    <Band className="pb-5 pt-2 md:pb-7 md:pt-5">
      <div className="@container">
        {/* Side by side, or stacked when enlarged text leaves no room for two. */}
        <div className={cn("grid gap-3 md:gap-5", shown.length > 1 ? "@min-[16rem]:grid-cols-2" : "md:max-w-1/2")}>
          {shown.map((v) => {
            const st = d.vehicles.find((x) => x.vehicle_id === v.id);
            return (
              <div key={v.id} className={cn("min-w-0", BOX)}>
                <Link to={`/vehicles/${v.id}`} className="group block rounded-sm focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ring">
                  <h2 className="text-lg font-medium leading-tight wrap-anywhere group-hover:underline">{names.get(v.id)}</h2>
                  {v.current_odometer ? (
                    <p className="mt-1 text-[clamp(1.625rem,8.6vw,2.125rem)] font-semibold leading-none tabular-nums md:text-4xl md:leading-none">
                      {num(v.current_odometer)}
                      <span className="ml-1 text-base font-medium md:text-lg">{distanceLabel(v.odometer_unit)}</span>
                    </p>
                  ) : <p className="mt-2 text-muted-foreground">No readings yet</p>}
                  {st?.last_economy != null && (
                    <p className="mt-3 text-sm tabular-nums md:text-base">{num(st.last_economy, 1)} {economyLabel(d.units.economy)} last fill-up</p>
                  )}
                  {(st?.avg_economy != null || st?.total_cost_per_distance != null) && (
                    <p className="text-sm tabular-nums text-muted-foreground md:text-base">
                      {[
                        st.avg_economy != null && `${num(st.avg_economy, 1)} average`,
                        st.total_cost_per_distance != null && `${moneyAmount(st.total_cost_per_distance, d.units.currency)} a ${distanceWord(d.units.distance)}`,
                      ].filter(Boolean).join(", ")}
                    </p>
                  )}
                  {v.access !== "owner" && <p className="text-sm text-muted-foreground">{v.owner_username ? `Shared by ${v.owner_username}` : "Shared with you"}</p>}
                </Link>
              </div>
            );
          })}
        </div>
      </div>
      {active.length > MOST && (
        <Link to="/vehicles" className="mt-4 inline-flex min-h-11 items-center text-sm font-medium underline underline-offset-4">All {active.length} vehicles</Link>
      )}
    </Band>
  );
}
