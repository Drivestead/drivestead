import * as React from "react";
import { Link } from "react-router";
import { ChevronDown } from "lucide-react";
import type { Reminder, Vehicle } from "@/lib/types";
import { Thumb } from "@/features/vehicles/Thumb";
import { EstimateNote, StatusBadge } from "./status";

/**
 * One vehicle's services in a box, under a filled strip with its photo and
 * name. The strip folds the box, and says what needs doing when it is folded.
 */
export function VehicleBox({ name, vehicleId, vehicle, items, projected, children }: {
  name: string; vehicleId: number; vehicle?: Vehicle; items: Reminder[]; projected?: Reminder; children: React.ReactNode;
}) {
  const open = items.filter((r) => !r.completed); // the most urgent first
  const needed = open.filter((r) => r.status !== "ok").length;
  const total = `${open.length} ${open.length === 1 ? "service" : "services"}`;
  return (
    // On phones the box reaches into the page's margin, so the services keep their width.
    <details open className="group rounded-lg border border-input/60 max-sm:-mx-2">
      <summary className="flex list-none items-center gap-3 rounded-t-[calc(var(--radius-lg)-1px)] bg-muted p-3 focus-visible:outline-2 focus-visible:outline-ring group-not-open:rounded-b-[calc(var(--radius-lg)-1px)] md:gap-4 md:px-5 [&::-webkit-details-marker]:hidden">
        <Thumb v={vehicle} className="aspect-video w-16 shrink-0 self-start rounded-md bg-background/60 md:w-24" iconClassName="size-6" />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-baseline justify-between gap-x-4">
            <h2 className="text-xl font-semibold leading-tight wrap-anywhere md:text-2xl">{name}</h2>
            <span className="flex flex-wrap items-center gap-x-2 text-sm text-muted-foreground">
              {needed > 0 && <StatusBadge status={open[0].status} estimated={open[0].status_estimated} />}
              {needed > 0 && open.length > 1 ? `${needed} of ${total}` : total}
            </span>
          </div>
          {projected && <div className="mt-1"><EstimateNote r={projected} /></div>}
        </div>
        <ChevronDown className="size-5 shrink-0 text-muted-foreground group-open:rotate-180" aria-hidden />
      </summary>
      <div className="px-3 pb-1 md:px-5">
        {children}
        <div className="flex flex-wrap gap-x-5">
          <Link to={`/vehicles/${vehicleId}?tab=schedule`} className="inline-flex min-h-11 items-center text-sm font-medium underline underline-offset-4">Open {name}</Link>
          <Link to={`/vehicles/${vehicleId}?tab=service`} className="inline-flex min-h-11 items-center text-sm font-medium underline underline-offset-4">Past service</Link>
        </div>
      </div>
    </details>
  );
}
