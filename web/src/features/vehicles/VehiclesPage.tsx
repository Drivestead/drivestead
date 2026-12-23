import * as React from "react";
import { Link, useNavigate, useSearchParams } from "react-router";
import { Car, ChevronRight, LayoutGrid, List, Plus } from "lucide-react";
import { useDashboard, useVehicles } from "@/lib/queries";
import { apiUrl } from "@/lib/api";
import { distanceLabel, economyLabel, num, vehicleTitle } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { Vehicle } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Dialog } from "@/components/ui/dialog";
import { Badge, EmptyState, ErrorBox, Loading, PageHeader } from "@/components/ui/misc";
import { VehicleForm } from "./VehicleForm";
import { SharedBadge } from "./VehicleDetailPage";

type ViewMode = "grid" | "list";
const VIEW_KEY = "vet-vehicles-view";

/** The layout choice is a per-browser preference, like the theme. */
function readView(): ViewMode {
  try {
    return localStorage.getItem(VIEW_KEY) === "list" ? "list" : "grid";
  } catch {
    return "grid"; // storage blocked (e.g. some private modes)
  }
}

function useViewMode() {
  const [view, setView] = React.useState<ViewMode>(readView);
  const update = React.useCallback((v: ViewMode) => {
    setView(v);
    try {
      localStorage.setItem(VIEW_KEY, v);
    } catch {
      /* not persisted; the choice still applies for this visit */
    }
  }, []);
  return [view, update] as const;
}

function odometerText(v: Vehicle) {
  return v.current_odometer ? `${num(v.current_odometer)} ${distanceLabel(v.odometer_unit)}` : "No readings yet";
}

function Thumb({ v, className, iconClassName }: { v: Vehicle; className?: string; iconClassName?: string }) {
  return (
    <div className={cn("flex items-center justify-center overflow-hidden bg-muted", className)}>
      {v.cover_attachment_id ? (
        <img src={apiUrl(`api/attachments/${v.cover_attachment_id}/thumb`)} alt="" className="size-full object-cover" loading="lazy" />
      ) : (
        <Car className={cn("text-muted-foreground", iconClassName)} aria-hidden="true" />
      )}
    </div>
  );
}

function ViewToggle({ view, onChange }: { view: ViewMode; onChange: (v: ViewMode) => void }) {
  const opts = [
    { value: "grid" as const, label: "Grid view", Icon: LayoutGrid },
    { value: "list" as const, label: "List view", Icon: List },
  ];
  return (
    // The outline is a ring (box-shadow), not a border, and the buttons fill the
    // group edge to edge: on touch screens the global 44px min-height makes the
    // buttons taller, and the group now grows with them instead of overflowing.
    <div role="group" aria-label="Vehicle layout" className="inline-flex overflow-hidden rounded-md bg-card ring-1 ring-input ring-inset">
      {opts.map(({ value, label, Icon }) => (
        <button
          key={value}
          type="button"
          aria-pressed={view === value}
          aria-label={label}
          title={label}
          onClick={() => onChange(value)}
          className={cn(
            "inline-flex h-10 w-10 items-center justify-center text-muted-foreground transition-colors pointer-coarse:w-11",
            "hover:bg-accent hover:text-accent-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring",
            view === value && "bg-primary/15 text-primary hover:bg-primary/15 hover:text-primary",
          )}
        >
          <Icon className="size-4" aria-hidden="true" />
        </button>
      ))}
    </div>
  );
}

function VehicleGrid({ vehicles }: { vehicles: Vehicle[] }) {
  return (
    // auto-rows-fr makes every row as tall as the tallest one, so tiles stay the
    // same size when a long name or details line wraps.
    <div className="grid auto-rows-fr gap-3 sm:grid-cols-2 lg:grid-cols-3">
      {vehicles.map((v) => {
        const faded = v.archived && "opacity-60";
        return (
          <Link key={v.id} to={`/vehicles/${v.id}`} className="flex">
            <Card className="w-full overflow-hidden transition-shadow hover:shadow-md">
              <div className="relative">
                <Thumb v={v} className={cn("aspect-[16/9]", faded)} iconClassName="size-12" />
                {/* Badges sit on the photo so they don't squeeze the name. They
                    are not faded with an archived tile, to stay readable. */}
                <div className="absolute inset-x-2 top-2 flex flex-col items-end gap-1 [&>*]:shadow [&>*]:ring-1 [&>*]:ring-border">
                  {v.archived && <Badge variant="secondary">Archived</Badge>}
                  <SharedBadge v={v} />
                </div>
              </div>
              <div className={cn("p-3 wrap-anywhere", faded)}>
                <div className="font-semibold">{vehicleTitle(v)}</div>
                <div className="text-sm text-muted-foreground">
                  {v.plate ? `${v.plate} · ` : ""}{odometerText(v)}
                </div>
              </div>
            </Card>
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
    <Card className="overflow-hidden">
      <ul className="divide-y">
        {vehicles.map((v) => {
          const avg = econ.get(v.id);
          const avgText = avg != null ? `${num(avg, 1)} ${econUnit}` : "—";
          return (
            <li key={v.id}>
              <Link
                to={`/vehicles/${v.id}`}
                className={cn(
                  "flex items-center gap-3 px-3 py-2.5 transition-colors hover:bg-accent/60 focus-visible:bg-accent/60 focus-visible:outline-none",
                  v.archived && "opacity-60",
                )}
              >
                <Thumb v={v} className="aspect-video w-16 shrink-0 rounded-md sm:w-20" iconClassName="size-6" />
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
                      {v.plate ? " · " : ""}{odometerText(v)}{avg != null ? ` · ${avgText}` : ""}
                      {v.access !== "owner" && ` · ${v.access === "log" ? "Shared, can log" : "Shared, view only"}`}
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
  const [view, setView] = useViewMode();
  const navigate = useNavigate();
  const close = () => { setOpen(false); if (params.has("new")) setParams({}, { replace: true }); };
  const hasVehicles = !!vehicles.data?.length;

  return (
    <>
      <PageHeader
        title="Vehicles"
        actions={
          <>
            {hasVehicles && <ViewToggle view={view} onChange={setView} />}
            <Button onClick={() => setOpen(true)}><Plus /> Add vehicle</Button>
          </>
        }
      />
      {vehicles.isLoading ? <Loading /> : vehicles.error ? <ErrorBox error={vehicles.error} /> : !hasVehicles ? (
        <EmptyState icon={<Car className="size-8" />} title="No vehicles yet">Add one to start logging fill-ups.</EmptyState>
      ) : view === "list" ? (
        <VehicleList vehicles={vehicles.data!} />
      ) : (
        <VehicleGrid vehicles={vehicles.data!} />
      )}
      <Dialog open={open} onClose={close} title="Add vehicle">
        <VehicleForm onSaved={(v) => { close(); navigate(`/vehicles/${v.id}`); }} />
      </Dialog>
    </>
  );
}
