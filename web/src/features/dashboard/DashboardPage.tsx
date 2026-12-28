import * as React from "react";
import { Link } from "react-router";
import { Bar, BarChart, CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { Car } from "lucide-react";
import { APP_NAME } from "@/lib/brand";
import { useDashboard, useDocuments, useReminders, useVehicles } from "@/lib/queries";
import { economyLabel, moneyAmount, moneyTick, num, vehicleTitle } from "@/lib/format";
import { useShown } from "@/lib/features";
import { cn } from "@/lib/utils";
import type { Dashboard, Reminder } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Select } from "@/components/ui/input";
import { EmptyState, ErrorBox, Loading, PageHeader } from "@/components/ui/misc";
import { useUser } from "@/features/auth/auth";
import { DueFacts } from "@/features/reminders/DueFacts";
import { StatusBadge, dueText } from "@/features/reminders/status";
import { nextService } from "@/features/reminders/schedule";
import { DocIcon, ExpiryBadge, docTitle } from "@/features/documents/shared";
import { ConnectedTo } from "./ConnectedTo";
import { economyAxis } from "./economyAxis";
import { Garage } from "./Garage";
import { YearSpend } from "./YearSpend";

const monthLabel = (m: string) => {
  const [y, mo] = m.split("-").map(Number);
  return new Date(y, mo - 1, 1).toLocaleDateString(undefined, { month: "short" });
};

export function DashboardPage() {
  const vehicles = useVehicles();
  const hideArchived = useUser().hide_archived;
  const [vid, setVid] = React.useState<number | undefined>();
  const dash = useDashboard(vid);
  // The vehicle filter is for the money. The band and what needs doing cover every vehicle.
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
      <h1 className="sr-only">Home</h1>
      {all.data && <Garage vehicles={vehicles.data} d={all.data} />}
      {all.error ? <ErrorBox error={all.error} /> : !all.data ? <Loading /> : (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-10">
          <Attention reminders={all.data.reminders} />
          {dash.data || dash.error ? (
            <div className="grid grid-cols-[minmax(0,1fr)] gap-10" aria-busy={dash.isPlaceholderData}>
              <YearSpend d={dash.data} error={dash.error} filter={filter} />
              {dash.data && <Charts d={dash.data} />}
            </div>
          ) : <Loading />}
        </div>
      )}
      <ConnectedTo />
    </>
  );
}

const panelLink = "-mx-2 rounded-md px-2 py-2 hover:bg-accent focus-visible:outline-2 focus-visible:outline-ring";

/** What needs doing, in the one filled panel: the next service, others that are due, and papers about to expire. */
function Attention({ reminders: due }: { reminders: Reminder[] }) {
  const vehicles = useVehicles();
  const reminders = useReminders();
  const documents = useDocuments();
  const shown = useShown();
  const active = new Set(vehicles.data?.filter((v) => !v.archived).map((v) => v.id));
  // Archived vehicles never have a next service here. The rest of theirs goes too, for those who asked.
  const hideArchived = useUser().hide_archived;
  const wanted = (x: { vehicle_id: number }) => !hideArchived || active.has(x.vehicle_id);
  const next = nextService((reminders.data ?? []).filter((r) => active.has(r.vehicle_id)));
  // The next service comes first, so don't list it a second time.
  const others = due.filter((r) => r.id !== next?.id && wanted(r)).slice(0, 5);
  const rank = { overdue: 0, due: 1, upcoming: 2, ok: 3 } as const;
  const expiring = (shown("documents") && documents.data ? documents.data : [])
    .filter((x) => x.status !== "ok" && wanted(x))
    .sort((a, b) => rank[a.status] - rank[b.status] || (a.days_remaining ?? 0) - (b.days_remaining ?? 0))
    .slice(0, 5);
  if (!next && !others.length && !expiring.length) return null;
  const service = !!next || others.length > 0;
  return (
    <div className={cn("grid gap-x-12 gap-y-3 rounded-lg bg-muted px-4 py-2 md:px-5 md:py-3", service && expiring.length > 0 && "lg:grid-cols-2")}>
      {service && (
        <section>
          <div className="flex min-h-11 flex-wrap items-center justify-between gap-x-3">
            <h2 className="text-lg font-semibold">{next ? "Next service" : "Service needed"}</h2>
            <Link to="/service" className="inline-flex min-h-11 items-center text-sm font-medium underline underline-offset-4">View all</Link>
          </div>
          {next && (
            <Link to={`/vehicles/${next.vehicle_id}?tab=schedule`} className={cn(panelLink, "grid gap-2")}>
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
            <Link key={r.id} to={`/vehicles/${r.vehicle_id}?tab=schedule`} className={cn(panelLink, "flex flex-wrap items-center justify-between gap-x-3 gap-y-1")}>
              <span className="min-w-0">
                <span className="block font-medium wrap-anywhere">{r.title}</span>
                <span className="block text-sm text-muted-foreground">{r.vehicle_name}, {dueText(r)}</span>
              </span>
              <StatusBadge status={r.status} estimated={r.status_estimated} />
            </Link>
          ))}
        </section>
      )}
      {expiring.length > 0 && (
        <section>
          <h2 className="flex min-h-11 items-center text-lg font-semibold">Documents expiring</h2>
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
        </section>
      )}
    </div>
  );
}

function Charts({ d }: { d: Dashboard }) {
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

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
      <Card>
        <CardHeader className="flex-row items-center justify-between">
          <CardTitle>Monthly cost (last 12 months)</CardTitle>
          <Button variant="ghost" size="sm" onClick={() => setShowTable(!showTable)}>{showTable ? "Show chart" : "Show table"}</Button>
        </CardHeader>
        <CardContent>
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
              <div className="h-64" role="img" aria-label="Stacked bar chart of monthly fuel, service, upgrade and other expense cost">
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
        </CardContent>
      </Card>

      {econ.length >= 2 && (
        <Card>
          <CardHeader><CardTitle>Fuel economy by month ({el})</CardTitle></CardHeader>
          <CardContent>
            <div className="h-56" role="img" aria-label={`Line chart of monthly fuel economy in ${el}`}>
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
          </CardContent>
        </Card>
      )}
    </div>
  );
}
