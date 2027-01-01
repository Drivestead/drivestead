import { loadError } from "@/lib/loadError";
import { PageTitle } from "@/components/ui/page-title";
import * as React from "react";
import { Link } from "react-router";
import { Bar, BarChart, CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { BarChart3, CalendarClock, Car, FileClock, TriangleAlert } from "lucide-react";
import { APP_NAME } from "@/lib/brand";
import { useDashboard, useDocuments, useIssues, useReminders, useVehicles } from "@/lib/queries";
import { civilDate, economyLabel, moneyAmount, moneyTick, num, vehicleTitle } from "@/lib/format";
import { useShown } from "@/lib/features";
import { cn } from "@/lib/utils";
import type { Dashboard, Reminder } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/input";
import { EmptyState, ErrorBox, Loading, PageHeader } from "@/components/ui/misc";
import { useUser } from "@/features/auth/auth";
import { DueFacts } from "@/features/reminders/DueFacts";
import { StatusBadge, dueText } from "@/features/reminders/status";
import { byUrgency, nextService } from "@/features/reminders/schedule";
import { useInSight } from "@/features/vehicles/archived";
import { DocIcon, ExpiryBadge, docTitle } from "@/features/documents/shared";
import { ConnectedTo } from "./ConnectedTo";
import { economyAxis } from "./economyAxis";
import { TitledBox } from "@/components/ui/titled-box";
import { HomeVehicles } from "./HomeVehicles";
import { YearFuel, YearSpend } from "./YearSpend";

const monthLabel = (m: string) => {
  const [y, mo] = m.split("-").map(Number);
  return new Date(y, mo - 1, 1).toLocaleDateString(undefined, { month: "short" });
};

export function DashboardPage() {
  const vehicles = useVehicles();
  const { hide_archived: hideArchived, home_vehicles: style } = useUser();
  const [vid, setVid] = React.useState<number | undefined>();
  const dash = useDashboard(vid);
  // The vehicle filter is for the money. The vehicles and what needs doing cover every vehicle.
  const all = useDashboard();

  if (vehicles.isLoading) return <Loading />;
  if (!vehicles.data?.length) {
    return (
      <>
        <PageHeader title={`Welcome to ${APP_NAME}`} />
        <EmptyState icon={<Car className="size-8" />} title="Add your first vehicle to get started">
          <Button asChild className="mt-3"><Link to="/vehicles?new=1">Add vehicle</Link></Button>
        </EmptyState>
        <ConnectedTo />
      </>
    );
  }
  const filter = (
    <Select aria-label="Vehicle filter" className="w-56 max-w-full" value={vid ?? ""} onChange={(e) => setVid(e.target.value ? Number(e.target.value) : undefined)}>
      <option value="">All vehicles</option>
      {vehicles.data.filter((v) => !(hideArchived && v.archived)).map((v) => <option key={v.id} value={v.id}>{vehicleTitle(v)}</option>)}
    </Select>
  );
  return (
    <>
      <PageTitle className="sr-only">Home</PageTitle>
      {all.data && <HomeVehicles style={style} vehicles={vehicles.data} d={all.data} />}
      {loadError(all) ? <ErrorBox error={loadError(all)} /> : !all.data ? <Loading /> : (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3 md:gap-5 lg:grid-cols-2">
          <Attention reminders={[...all.data.reminders, ...all.data.tire_schedule].sort(byUrgency)} />
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 lg:col-span-full">
            <span aria-hidden className="text-sm font-medium">Costs and fuel for</span>{filter}
          </div>
          {dash.data ? <Figures d={dash.data} busy={dash.isPlaceholderData} /> : (
            <div className="lg:col-span-full">
              {loadError(dash) ? <><h2 className="mb-2 text-xl font-semibold">Spending</h2><ErrorBox error={loadError(dash)} /></> : <Loading />}
            </div>
          )}
        </div>
      )}
      <ConnectedTo />
    </>
  );
}

const panelLink = "-mx-2 rounded-md px-2 py-2 hover:bg-accent focus-visible:outline-2 focus-visible:outline-ring";

/** What needs doing: a box with the next service and others that are due, and one with papers about to expire. */
function Attention({ reminders: due }: { reminders: Reminder[] }) {
  const vehicles = useVehicles();
  const reminders = useReminders();
  const documents = useDocuments();
  const issues = useIssues();
  const shown = useShown();
  const active = new Set(vehicles.data?.filter((v) => !v.archived).map((v) => v.id));
  // Archived vehicles never have a next service here. The rest of theirs goes too, for those who asked.
  const inSight = useInSight();
  const next = nextService((reminders.data ?? []).filter((r) => active.has(r.vehicle_id)));
  // The next service comes first, so don't list it a second time.
  const others = due.filter((r) => r.id !== next?.id && inSight(r)).slice(0, 5);
  const rank = { overdue: 0, due: 1, upcoming: 2, ok: 3 } as const;
  const expiring = (shown("documents") && documents.data ? documents.data : [])
    .filter((x) => x.status !== "ok" && inSight(x))
    .sort((a, b) => rank[a.status] - rank[b.status] || (a.days_remaining ?? 0) - (b.days_remaining ?? 0))
    .slice(0, 5);
  // Only what was marked as pressing: the rest is on the vehicle.
  const pressing = (shown("issues") && issues.data ? issues.data : []).filter((x) => !x.fixed_on && x.priority === "high" && inSight(x)).slice(0, 5);
  if (!next && !others.length && !expiring.length && !pressing.length) return null;
  const service = !!next || others.length > 0;
  // Two to a row, and the last of an odd number takes the whole width.
  const boxes = [service, expiring.length > 0, pressing.length > 0];
  const wide = (i: number) => (boxes.filter(Boolean).length % 2 && !boxes.slice(i + 1).some(Boolean) ? "lg:col-span-full" : undefined);
  return (
    <>
      {service && (
        <TitledBox title={next ? "Next service" : "Service needed"} icon={CalendarClock} className={wide(0)}
          aside={<Link to="/service" className="inline-flex min-h-11 items-center text-sm font-medium underline underline-offset-4">View all</Link>}>
          {next && (
            <Link to={`/vehicles/${next.vehicle_id}?tab=${next.kind ?? "schedule"}`} className={cn(panelLink, "grid gap-2")}>
              <span className="flex flex-wrap items-start justify-between gap-x-3 gap-y-1">
                <span className="min-w-0">
                  <span className="block font-semibold wrap-anywhere">{next.title}</span>
                  <span className="block text-sm text-muted-foreground">{next.vehicle_name}</span>
                </span>
                <StatusBadge status={next.status} estimated={next.status_estimated} />
              </span>
              <DueFacts r={next} />
            </Link>
          )}
          {others.map((r) => (
            <Link key={r.id} to={`/vehicles/${r.vehicle_id}?tab=${r.kind ?? "schedule"}`} className={cn(panelLink, "flex flex-wrap items-center justify-between gap-x-3 gap-y-1")}>
              <span className="min-w-0">
                <span className="block font-medium wrap-anywhere">{r.title}</span>
                <span className="block text-sm text-muted-foreground">{r.vehicle_name}, {dueText(r)}</span>
              </span>
              <StatusBadge status={r.status} estimated={r.status_estimated} />
            </Link>
          ))}
        </TitledBox>
      )}
      {expiring.length > 0 && (
        <TitledBox title="Documents expiring" icon={FileClock} className={wide(1)}>
          {expiring.map((x) => (
            <Link key={x.id} to={`/vehicles/${x.vehicle_id}?tab=documents`} className={cn(panelLink, "flex flex-wrap items-center justify-between gap-x-3 gap-y-1")}>
              <span className="flex min-w-0 flex-1 basis-32 items-center gap-2">
                <DocIcon type={x.doc_type} className="size-4 shrink-0 text-muted-foreground" />
                <span className="min-w-0">
                  <span className="block truncate font-medium">{docTitle(x)}</span>
                  <span className="block truncate text-sm text-muted-foreground">{x.vehicle_name}</span>
                </span>
              </span>
              <ExpiryBadge status={x.status} days={x.days_remaining} expires={x.expires_on} />
            </Link>
          ))}
        </TitledBox>
      )}
      {pressing.length > 0 && (
        <TitledBox title="Open issues" note="High priority" icon={TriangleAlert} className={wide(2)}>
          {pressing.map((x) => (
            <Link key={x.id} to={`/vehicles/${x.vehicle_id}?tab=issues`} className={cn(panelLink, "block")}>
              <span className="block font-medium wrap-anywhere">{x.title}</span>
              <span className="block text-sm text-muted-foreground">{x.vehicle_name}, noticed {civilDate(x.noticed_on)}</span>
            </Link>
          ))}
        </TitledBox>
      )}
    </>
  );
}

/** The year's money and fuel, for the vehicle picked in the filter. */
function Figures({ d, busy }: { d: Dashboard; busy: boolean }) {
  const cur = d.units.currency;
  const el = economyLabel(d.units.economy);
  const [showTable, setShowTable] = React.useState(false);
  const months = d.months.map((m) => ({
    ...m,
    label: monthLabel(m.month),
    fuel: m.fuel_cents / 100,
    service: m.service_cents / 100,
    upgrades: m.upgrade_cents / 100,
    other: m.expense_cents / 100,
  }));
  const hasSpend = months.some((m) => m.fuel || m.service || m.upgrades || m.other);
  const econ = months.filter((m) => m.economy != null);
  const fmt = (v: number) => moneyAmount(v, cur, 0);

  const economy = econ.length >= 2 && (
    <div className="h-34 lg:h-48" role="img" aria-label={`Line chart of monthly fuel economy in ${el}`}>
      <ResponsiveContainer width="100%" height="100%">
        <LineChart data={months} margin={{ top: 4, right: 8, left: 0, bottom: 0 }}>
          <CartesianGrid vertical={false} stroke="var(--border)" />
          <XAxis dataKey="label" tickLine={false} axisLine={false} tick={{ fill: "var(--muted-foreground)", fontSize: 12 }} />
          <YAxis {...economyAxis(econ.map((m) => m.economy!))} tickFormatter={(v: number) => String(+v.toFixed(2))} width={40} tickLine={false} axisLine={false} tick={{ fill: "var(--muted-foreground)", fontSize: 12 }} />
          <Tooltip
            formatter={(v) => `${num(Number(v), 1)} ${el}`}
            labelFormatter={(_, p) => (p?.[0]?.payload?.month as string) ?? ""}
            contentStyle={{ background: "var(--card)", border: "1px solid var(--border)", borderRadius: 6, color: "var(--foreground)" }}
          />
          <Line type="linear" dataKey="economy" name={el} stroke="var(--chart-1)" strokeWidth={2} connectNulls
            dot={{ r: 4, fill: "var(--chart-1)", stroke: "var(--card)", strokeWidth: 2 }} activeDot={{ r: 6 }} />
        </LineChart>
      </ResponsiveContainer>
    </div>
  );

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3 md:gap-5 lg:col-span-full lg:grid-cols-2" aria-busy={busy}>
      <YearSpend d={d} className="lg:col-span-full" />
      <TitledBox title="Monthly cost" note="Last 12 months" icon={BarChart3}
        aside={hasSpend && <Button variant="ghost" size="sm" className="-mr-2" onClick={() => setShowTable(!showTable)}>{showTable ? "Show chart" : "Show table"}</Button>}>
        {!hasSpend ? (
          <p className="py-8 text-center text-sm text-muted-foreground">No spending recorded in the last 12 months.</p>
        ) : showTable ? (
          <div className="relative overflow-x-auto">
            <table className="w-full text-sm">
              <thead><tr className="text-left text-muted-foreground"><th className="py-1">Month</th><th className="text-right">Fuel</th><th className="text-right">Service</th><th className="text-right">Upgrades</th><th className="text-right">Other</th><th className="text-right">{el}</th></tr></thead>
              <tbody className="tabular-nums">
                {months.map((m) => (
                  <tr key={m.month} className="border-t">
                    <td className="py-1">{m.month}</td><td className="text-right">{fmt(m.fuel)}</td><td className="text-right">{fmt(m.service)}</td>
                    <td className="text-right">{fmt(m.upgrades)}</td><td className="text-right">{fmt(m.other)}</td><td className="text-right">{num(m.economy, 1)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          <>
            <div className="mb-2 flex flex-wrap gap-4 text-xs text-muted-foreground" aria-hidden>
              <span className="flex items-center gap-1.5"><span className="size-3 rounded-sm bg-chart-1" />Fuel</span>
              <span className="flex items-center gap-1.5"><span className="size-3 rounded-sm bg-chart-2" />Service</span>
              <span className="flex items-center gap-1.5"><span className="size-3 rounded-sm bg-chart-3" />Upgrades</span>
              <span className="flex items-center gap-1.5"><span className="size-3 rounded-sm bg-chart-4" />Other expenses</span>
            </div>
            <div className="h-42 lg:h-56" role="img" aria-label="Stacked bar chart of monthly fuel, service, upgrade and other expense cost">
              <ResponsiveContainer width="100%" height="100%">
                <BarChart data={months} margin={{ top: 4, right: 4, left: 0, bottom: 0 }}>
                  <CartesianGrid vertical={false} stroke="var(--border)" />
                  <XAxis dataKey="label" tickLine={false} axisLine={false} tick={{ fill: "var(--muted-foreground)", fontSize: 12 }} />
                  <YAxis tickFormatter={(v: number) => moneyTick(v, cur)} width={60} tickLine={false} axisLine={false} tick={{ fill: "var(--muted-foreground)", fontSize: 12 }} />
                  <Tooltip
                    cursor={{ fill: "var(--muted)" }}
                    formatter={(v) => fmt(Number(v))}
                    labelFormatter={(_, p) => (p?.[0]?.payload?.month as string) ?? ""}
                    contentStyle={{ background: "var(--card)", border: "1px solid var(--border)", borderRadius: 6, color: "var(--foreground)" }}
                  />
                  <Bar dataKey="fuel" name="Fuel" stackId="a" fill="var(--chart-1)" stroke="var(--card)" strokeWidth={2} maxBarSize={36} />
                  <Bar dataKey="service" name="Service" stackId="a" fill="var(--chart-2)" stroke="var(--card)" strokeWidth={2} maxBarSize={36} />
                  <Bar dataKey="upgrades" name="Upgrades" stackId="a" fill="var(--chart-3)" stroke="var(--card)" strokeWidth={2} maxBarSize={36} />
                  <Bar dataKey="other" name="Other expenses" stackId="a" fill="var(--chart-4)" stroke="var(--card)" strokeWidth={2} radius={[4, 4, 0, 0]} maxBarSize={36} />
                </BarChart>
              </ResponsiveContainer>
            </div>
          </>
        )}
      </TitledBox>
      <YearFuel d={d} chart={economy} />
    </div>
  );
}
