import { loadError } from "@/lib/loadError";
import * as React from "react";
import { Link, useNavigate, useSearchParams } from "react-router";
import { Car, ChevronRight, Plus } from "lucide-react";
import { useDashboard, useReminders, useVehicles } from "@/lib/queries";
import { distanceLabel, economyLabel, num, vehicleTitle } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { Vehicle } from "@/lib/types";
import { useUser } from "@/features/auth/auth";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Dialog } from "@/components/ui/dialog";
import { Badge, EmptyState, ErrorBox, Loading, PageHeader } from "@/components/ui/misc";
import { useViewMode, ViewToggle } from "@/components/ui/view-toggle";
import { Thumb } from "./Thumb";
import { StatusBadge } from "@/features/reminders/status";
import { VehicleForm } from "./VehicleForm";
import { SharedBadge } from "./VehicleDetailPage";

const VIEW_KEY = "vet-vehicles-view";

function odometerText(v: Vehicle) {
  return v.current_odometer ? `${num(v.current_odometer)} ${distanceLabel(v.odometer_unit)}` : "No readings yet";
}

function VehicleGrid({ vehicles }: { vehicles: Vehicle[] }) {
  const reminders = useReminders();
  /** The worst of what needs doing on a vehicle, if anything is due. */
  const late = (id: number) => {
    const open = (reminders.data ?? []).filter((r) => r.vehicle_id === id && !r.completed);
    return open.find((r) => r.status === "overdue") ?? open.find((r) => r.status === "due");
  };
  return (
    // auto-rows-fr makes every row as tall as the tallest one, so tiles stay the
    // same size when a long name or details line wraps.
    <div className="grid auto-rows-fr gap-x-6 gap-y-5 sm:grid-cols-2 lg:grid-cols-3">
      {vehicles.map((v) => {
        const faded = v.archived && "opacity-60";
        const due = !v.archived && late(v.id);
        return (
          <Link key={v.id} to={`/vehicles/${v.id}`} className="flex rounded-lg focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ring">
            <div className="group w-full">
              <div className="relative">
                <Thumb v={v} className={cn("aspect-[12/5] rounded-lg sm:aspect-[2/1]", faded)} iconClassName="size-12" />
                {/* Badges sit on the photo so they don't squeeze the name. They
                    are not faded with an archived tile, to stay readable. */}
                <div className="absolute inset-x-2 top-2 flex flex-col items-end gap-1 [&>*]:ring-1 [&>*]:ring-border">
                  {v.archived && <Badge variant="secondary">Archived</Badge>}
                  {due && <StatusBadge status={due.status} estimated={due.status_estimated} />}
                  <SharedBadge v={v} />
                </div>
              </div>
              <div className={cn("pt-2 wrap-anywhere", v.archived && "text-muted-foreground")}>
                <div className="text-lg font-semibold leading-tight group-hover:underline">{vehicleTitle(v)}</div>
                <div className="text-sm text-muted-foreground">
                  {v.plate ? `${v.plate}, ` : ""}{odometerText(v)}
                </div>
              </div>
            </div>
          </Link>
        );
      })}
    </div>
  );
}

function VehicleList({ vehicles }: { vehicles: Vehicle[] }) {
  // Average economy comes from the dashboard stats (shared cache with the home page).
  // The list still renders while it loads or if it fails; the column just shows "—".
  const dash = useDashboard();
  const econ = new Map(dash.data?.vehicles.map((s) => [s.vehicle_id, s.avg_economy]) ?? []);
  const econUnit = dash.data ? economyLabel(dash.data.units.economy) : "";

  return (
    <Card>
      <ul className="divide-y">
        {vehicles.map((v) => {
          const avg = econ.get(v.id);
          const avgText = avg != null ? `${num(avg, 1)} ${econUnit}` : "—";
          return (
            <li key={v.id}>
              <Link
                to={`/vehicles/${v.id}`}
                className={cn(
                  "flex items-center -mx-2 gap-3 rounded-md px-2 py-2.5 transition-colors hover:bg-accent/60 focus-visible:outline-2 focus-visible:outline-ring",
                  v.archived && "text-muted-foreground",
                )}
              >
                <Thumb v={v} className={cn("aspect-video w-16 shrink-0 rounded-md sm:w-20", v.archived && "opacity-60")} iconClassName="size-6" />
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    <span className="truncate font-semibold">{vehicleTitle(v)}</span>
                    {v.archived && <Badge variant="secondary">Archived</Badge>}
                    <span className="hidden sm:inline"><SharedBadge v={v} /></span>
                  </div>
                  {/* Phone: details stack under the title. Wider screens: they move to columns. */}
                  <div className="truncate text-sm text-muted-foreground">
                    {v.plate && <span>{v.plate}</span>}
                    <span className="sm:hidden">
                      {v.plate ? ", " : ""}{odometerText(v)}{avg != null ? `, ${avgText}` : ""}
                      {v.access !== "owner" && `, ${v.access === "log" ? "Shared, can log" : "Shared, view only"}`}
                    </span>
                    {!v.plate && <span className="hidden sm:inline">No plate</span>}
                  </div>
                </div>
                <dl className="hidden shrink-0 gap-6 text-right text-sm sm:flex">
                  <div className="w-32">
                    <dt className="text-xs text-muted-foreground">Odometer</dt>
                    <dd className="font-medium tabular-nums">{odometerText(v)}</dd>
                  </div>
                  <div className="w-28">
                    <dt className="text-xs text-muted-foreground">Avg economy</dt>
                    <dd className="font-medium tabular-nums">{avgText}</dd>
                  </div>
                </dl>
                <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
              </Link>
            </li>
          );
        })}
      </ul>
    </Card>
  );
}

export function VehiclesPage() {
  const vehicles = useVehicles();
  const [params, setParams] = useSearchParams();
  const [open, setOpen] = React.useState(params.get("new") === "1");
  const [view, setView] = useViewMode(VIEW_KEY);
  const navigate = useNavigate();
  const close = () => { setOpen(false); if (params.has("new")) setParams({}, { replace: true }); };
  const hasVehicles = !!vehicles.data?.length;
  // For those who asked: archived vehicles wait under a closed line at the end.
  const apart = useUser().hide_archived;
  const archived = apart ? vehicles.data?.filter((v) => v.archived) ?? [] : [];
  const listed = apart ? vehicles.data?.filter((v) => !v.archived) ?? [] : vehicles.data ?? [];
  const show = (list: Vehicle[]) => (view === "list" ? <VehicleList vehicles={list} /> : <VehicleGrid vehicles={list} />);

  return (
    <>
      <PageHeader
        title="Vehicles"
        actions={
          <>
            {hasVehicles && <ViewToggle label="Vehicle layout" view={view} onChange={setView} />}
            <Button onClick={() => setOpen(true)}><Plus /> Add vehicle</Button>
          </>
        }
      />
      {vehicles.isLoading ? <Loading /> : loadError(vehicles) ? <ErrorBox error={loadError(vehicles)} /> : !hasVehicles ? (
        <EmptyState icon={<Car className="size-8" />} title="No vehicles yet">Add one to start logging fill-ups.</EmptyState>
      ) : (
        <>
          {listed.length > 0 && show(listed)}
          {archived.length > 0 && (
            <details className={cn(listed.length > 0 && "mt-6 border-t")}>
              <summary className="rounded-sm py-3 text-lg font-semibold focus-visible:outline-2 focus-visible:outline-ring">Archived ({archived.length})</summary>
              <div className="pt-1">{show(archived)}</div>
            </details>
          )}
        </>
      )}
      <Dialog open={open} onClose={close} title="Add vehicle">
        <VehicleForm onSaved={(v) => { close(); navigate(`/vehicles/${v.id}`); }} />
      </Dialog>
    </>
  );
}
