import * as React from "react";
import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { Link, Navigate, useSearchParams } from "react-router";
import { ChevronRight, CircleDot, Fuel, History, Receipt, TriangleAlert, Wrench, Zap } from "lucide-react";
import { get } from "@/lib/api";
import { money, vehicleTitle } from "@/lib/format";
import { useFuelDefaults, useVehicles } from "@/lib/queries";
import { useShown } from "@/lib/features";
import { cn } from "@/lib/utils";
import { useUser } from "@/features/auth/auth";
import { HiddenNote } from "@/components/HiddenNote";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/input";
import { EmptyState, ErrorBox, Field, Loading, PageHeader } from "@/components/ui/misc";
import { MileageChart } from "./MileageChart";
import { TYPE_LABEL, byMonth, noteText, timelinePath, when, wording, type TimelinePage as Page, type TimelineType } from "./model";

const ICON: Record<TimelineType, typeof Fuel> = { fuel: Fuel, service: Wrench, upgrades: Zap, expenses: Receipt, tires: CircleDot, issues: TriangleAlert };
const PAGE = 50;

const monthName = (m: string) => new Date(`${m}-15T12:00:00`).toLocaleDateString(undefined, { month: "long", year: "numeric" });

/** The timeline while Insights is hidden. Otherwise it is a tab there. */
export function TimelinePage() {
  const [params] = useSearchParams();
  if (useShown()("insights")) return <Navigate to={timelinePath(true, Number(params.get("vehicle")) || undefined)} replace />;
  return (
    <>
      <PageHeader title="Timeline" />
      <Timeline />
    </>
  );
}

/** Everything logged on one vehicle, newest first. The vehicle and the filter are in the address. */
export function Timeline() {
  const [params, setParams] = useSearchParams();
  const vehicles = useVehicles();
  const defaults = useFuelDefaults();
  if (vehicles.isLoading || defaults.isLoading) return <Loading />;
  if (vehicles.error) return <ErrorBox error={vehicles.error} />;
  const list = [...(vehicles.data ?? [])].sort((a, b) => Number(a.archived) - Number(b.archived));
  const preferred = [Number(params.get("vehicle")), defaults.data?.default_vehicle_id, defaults.data?.last_vehicle_id];
  const v = preferred.map((id) => list.find((x) => x.id === id)).find(Boolean) ?? list[0];
  if (!v) return <EmptyState icon={<History className="size-8" />} title="No vehicles yet">Add a vehicle to see its history here.</EmptyState>;
  const chosen = (params.get("types") ?? "").split(",").filter((t): t is TimelineType => t in TYPE_LABEL);
  const set = (key: string, value: string) => {
    const next = new URLSearchParams(params);
    if (value) next.set(key, value); else next.delete(key);
    setParams(next, { replace: true });
  };
  return (
    <>
      <HiddenNote feature="timeline" />
      <Field label="Vehicle" htmlFor="timeline_vehicle" className="mb-4 max-w-sm">
        <Select id="timeline_vehicle" value={v.id} onChange={(e) => set("vehicle", e.target.value)}>
          {list.map((x) => <option key={x.id} value={x.id}>{vehicleTitle(x)}{x.archived ? " (archived)" : ""}</option>)}
        </Select>
      </Field>
      <Entries vehicleId={v.id} chosen={chosen} onChoose={(t) => set("types", t.join(","))} />
    </>
  );
}

function Entries({ vehicleId, chosen, onChoose }: { vehicleId: number; chosen: TimelineType[]; onChoose: (t: TimelineType[]) => void }) {
  const { currency } = useUser();
  const types = chosen.join(",");
  const want = React.useRef(0); // how far the list must go to show a marker's entry
  const [picked, setPicked] = React.useState<{ indexes: number[]; types: string } | null>(null);
  const list = React.useRef<HTMLDivElement>(null);
  const q = useInfiniteQuery({
    queryKey: ["timeline", vehicleId, types],
    queryFn: ({ pageParam }) => get<Page>(`api/vehicles/${vehicleId}/timeline?limit=${Math.min(200, Math.max(PAGE, want.current - pageParam))}&offset=${pageParam}${types && `&types=${types}`}`),
    initialPageParam: 0,
    getNextPageParam: (last, pages) => {
      const n = pages.reduce((a, p) => a + p.entries.length, 0);
      return last.entries.length && n < last.total ? n : undefined;
    },
    placeholderData: keepPreviousData,
    staleTime: 0,
  });
  const loaded = q.data?.pages.reduce((a, p) => a + p.entries.length, 0) ?? 0;
  const { hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage } = q;
  // Load up to the first entry of the marker, then go to it.
  React.useEffect(() => {
    if (!picked || picked.types !== types) return;
    const first = Math.min(...picked.indexes);
    if (first >= loaded) {
      if (hasNextPage && !isFetchingNextPage && !isFetchNextPageError) void fetchNextPage();
      return;
    }
    const link = list.current?.querySelector<HTMLElement>(`[data-entry="${first}"]`);
    link?.focus({ preventScroll: true });
    link?.scrollIntoView({ block: "center" });
  }, [picked, types, loaded, hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage]);
  if (q.isLoading) return <Loading />;
  if (q.error || !q.data) return <ErrorBox error={q.error} />;
  const first = q.data.pages[0], entries = q.data.pages.flatMap((p) => p.entries);
  const place = new Map(entries.map((e, i) => [e, i]));
  const marked = new Set(picked?.types === types ? picked.indexes : []);
  const pick = (indexes: number[]) => {
    want.current = Math.max(...indexes) + 1;
    setPicked({ indexes, types });
  };
  const on = chosen.filter((t) => first.types.includes(t));
  const toggle = (t: TimelineType) => {
    const next = on.includes(t) ? on.filter((x) => x !== t) : first.types.filter((x) => x === t || on.includes(x));
    onChoose(next.length === first.types.length ? [] : next);
  };
  return (
    <>
      <div role="group" aria-label="Show" className="mb-4 flex flex-wrap gap-2">
        <Chip on={on.length === 0} onClick={() => onChoose([])}>All</Chip>
        {first.types.map((t) => <Chip key={t} on={on.includes(t)} onClick={() => toggle(t)}>{TYPE_LABEL[t]}</Chip>)}
      </div>
      <p role="status" className="sr-only">{first.total} {first.total === 1 ? "entry" : "entries"}</p>
      {first.chart && <MileageChart key={`${vehicleId}${types}`} chart={first.chart} units={first} currency={currency} onPick={pick} />}
      {entries.length === 0 ? (
        <EmptyState icon={<History className="size-8" />} title="Nothing here yet">{on.length ? "Choose All to see everything on this vehicle." : "Fill-ups, services and other records show up here once they are logged."}</EmptyState>
      ) : (
        <div ref={list} className={cn("grid max-w-3xl gap-6", q.isPlaceholderData && "opacity-60")}>
          {byMonth(entries).map((m) => (
            <section key={m.month}>
              <h2 className="mb-1 text-lg font-semibold">{monthName(m.month)}</h2>
              <ul className="ml-[1.125rem] border-l">
                {m.entries.map((e) => {
                  const Icon = ICON[e.type], text = wording(e, first);
                  return (
                    <li key={`${e.type}${e.kind}${e.id}${e.date}${e.odometer}${e.detail}`} className="-ml-[1.125rem]">
                      <Link to={`/vehicles/${vehicleId}?tab=${e.type}`} data-entry={place.get(e)}
                        className={cn("group flex items-start gap-3 rounded-md py-2 focus-visible:outline-2 focus-visible:outline-ring", marked.has(place.get(e)!) && "bg-accent pr-2")}>
                        <span className="grid size-9 shrink-0 place-items-center rounded-full border bg-secondary"><Icon className="size-4" aria-hidden /></span>
                        <span className="flex min-w-0 flex-1 flex-wrap items-baseline justify-between gap-x-4">
                          <span className="min-w-0 flex-[1_1_10rem] wrap-anywhere">
                            <span className="block font-medium underline-offset-4 group-hover:underline">{text.title}</span>
                            {text.detail && <span className="block text-sm text-muted-foreground">{text.detail}</span>}
                            {e.notes.map((n, i) => <span key={i} className="block text-sm">{noteText(n)}</span>)}
                            <span className="block text-sm text-muted-foreground tabular-nums">{when(e, first)}</span>
                          </span>
                          {!!e.cost_cents && <span className="font-semibold tabular-nums">{money(e.cost_cents, currency)}</span>}
                        </span>
                      </Link>
                    </li>
                  );
                })}
              </ul>
            </section>
          ))}
          {q.hasNextPage && <Button variant="outline" className="justify-self-start" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>
            {q.isFetchingNextPage ? "Loading…" : `Show more (${first.total - entries.length} left)`}</Button>}
        </div>
      )}
    </>
  );
}

function Chip({ on, onClick, children }: { on: boolean; onClick: () => void; children: React.ReactNode }) {
  return (
    <button type="button" aria-pressed={on} onClick={onClick}
      className={cn("min-h-11 rounded-full border px-4 text-sm font-medium focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
        on ? "border-primary bg-primary text-primary-foreground" : "border-input hover:bg-accent")}>{children}</button>
  );
}

/** The way there from a vehicle's overview. */
export function TimelineLink({ vehicleId, className }: { vehicleId: number; className?: string }) {
  const shown = useShown();
  if (!shown("timeline")) return null;
  return (
    <Link to={timelinePath(shown("insights"), vehicleId)} className={cn("flex min-h-12 items-center gap-2.5 hover:bg-accent focus-visible:outline-2 focus-visible:outline-ring", className)}>
      <History className="size-5 shrink-0" aria-hidden />
      <span className="min-w-0"><span className="text-xl font-semibold">Timeline</span> <span className="ml-1 text-sm text-muted-foreground">Everything in date order</span></span>
      <ChevronRight className="ml-auto size-5 shrink-0" aria-hidden />
    </Link>
  );
}
