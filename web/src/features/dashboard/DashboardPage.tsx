import { APP_NAME } from "@/lib/brand";
import * as React from "react";
import { Link } from "react-router";
import { Bar, BarChart, CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { CalendarClock, Car, FileWarning, Fuel, Gauge, TrendingUp, Wallet } from "lucide-react";
import { useDashboard, useDocuments, useReminders, useVehicles } from "@/lib/queries";
import { civilDate, distanceLabel, economyLabel, money, moneyAmount, num, vehicleTitle, volumeLabel } from "@/lib/format";
import type { Dashboard, Reminder } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Select } from "@/components/ui/input";
import { StatusBadge, dueText } from "@/features/reminders/status";
import { expectedDate, nextService } from "@/features/reminders/schedule";
import { DocIcon, ExpiryBadge, docTitle } from "@/features/documents/shared";
import { EmptyState, ErrorBox, Loading, PageHeader } from "@/components/ui/misc";

function Stat({ icon: Icon, label, value, sub }: { icon: React.ElementType; label: string; value: React.ReactNode; sub?: React.ReactNode }) {
  return (
    <Card>
      <CardContent className="pt-4">
        <div className="flex items-center gap-2 text-xs font-medium uppercase tracking-wide text-muted-foreground">
          <Icon className="size-4" /> {label}
        </div>
        <div className="mt-1 text-2xl font-bold tabular-nums">{value}</div>
        {sub && <div className="text-xs text-muted-foreground">{sub}</div>}
      </CardContent>
    </Card>
  );
}

const monthLabel = (m: string) => {
  const [y, mo] = m.split("-").map(Number);
  return new Date(y, mo - 1, 1).toLocaleDateString(undefined, { month: "short" });
};

export function DashboardPage() {
  const vehicles = useVehicles();
  const [vid, setVid] = React.useState<number | undefined>();
  const dash = useDashboard(vid);

  if (vehicles.isLoading) return <Loading />;
  if (!vehicles.data?.length) {
    return (
      <>
        <PageHeader title={`Welcome to ${APP_NAME}`} />
        <EmptyState icon={<Car className="size-8" />} title="Add your first vehicle to get started">
          <Button asChild className="mt-3"><Link to="/vehicles?new=1">Add vehicle</Link></Button>
        </EmptyState>
      </>
    );
  }
  return (
    <>
      <PageHeader
        title="Dashboard"
        actions={
          <Select aria-label="Vehicle filter" className="w-56" value={vid ?? ""} onChange={(e) => setVid(e.target.value ? Number(e.target.value) : undefined)}>
            <option value="">All vehicles</option>
            {vehicles.data.map((v) => <option key={v.id} value={v.id}>{vehicleTitle(v)}</option>)}
          </Select>
        }
      />
      {dash.isLoading ? <Loading /> : dash.error ? <ErrorBox error={dash.error} /> : dash.data && <DashboardBody d={dash.data} vehicleId={vid} />}
    </>
  );
}

function DashboardBody({ d, vehicleId }: { d: Dashboard; vehicleId?: number }) {
  const vehicles = useVehicles();
  const reminders = useReminders();
  const active = new Set(vehicles.data?.filter((v) => !v.archived).map((v) => v.id));
  const next = nextService((reminders.data ?? []).filter((r) =>
    vehicleId === undefined ? active.has(r.vehicle_id) : r.vehicle_id === vehicleId));
  // The next service has its own tile, so don't list it a second time below.
  const attention = d.reminders.filter((r) => r.id !== next?.id);
  const cur = d.units.currency;
  const dl = distanceLabel(d.units.distance);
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
    <div className="grid gap-4">
      {next && <NextService r={next} />}

      {attention.length > 0 && (
        <Card className="border-warning/60">
          <CardHeader className="flex-row items-center justify-between">
            <CardTitle className="flex items-center gap-2"><CalendarClock className="size-5" /> Service needed</CardTitle>
            <Button variant="link" asChild size="sm"><Link to="/service">View all</Link></Button>
          </CardHeader>
          <CardContent className="grid gap-2">
            {attention.slice(0, 5).map((r) => (
              <Link key={r.id} to={`/vehicles/${r.vehicle_id}?tab=schedule`} className="flex items-center justify-between gap-2 rounded-md border p-3 hover:bg-accent">
                <div>
                  <div className="font-medium">{r.title}</div>
                  <div className="text-xs text-muted-foreground">{r.vehicle_name} · {dueText(r)}</div>
                </div>
                <StatusBadge status={r.status} estimated={r.status_estimated} />
              </Link>
            ))}
          </CardContent>
        </Card>
      )}

      <ExpiringDocuments vehicleId={vehicleId} />

      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Stat icon={Wallet} label={`Cost per ${dl} (${d.ytd.year})`}
          value={d.ytd.cost_per_distance != null ? `${d.ytd.cost_estimated ? "~" : ""}${moneyAmount(d.ytd.cost_per_distance, cur, 3)}` : "—"}
          sub={d.ytd.fuel_cost_per_distance != null
            ? `Fuel only ${moneyAmount(d.ytd.fuel_cost_per_distance, cur, 3)}${d.ytd.cost_estimated ? " · estimate" : ""}`
            : d.ytd.no_fuel ? `No fuel logged in ${d.ytd.year}` : "Fuel, service and other expenses"} />
        <Stat icon={Fuel} label={`Fuel spend ${d.ytd.year}`} value={money(d.ytd.fuel_cents, cur)}
          sub={`${d.ytd.fill_ups} fill-ups · ${num(d.ytd.volume, 1)} ${volumeLabel(d.units.volume)}`} />
        <Stat icon={Gauge} label={`Average ${el}`} value={num(d.overall_economy, 1)}
          sub={d.ytd.avg_price_per_unit ? `Avg price ${moneyAmount(d.ytd.avg_price_per_unit, cur, 3)}/${volumeLabel(d.units.volume)}` : undefined} />
        <Stat icon={TrendingUp} label={`Total spend ${d.ytd.year}`} value={money(d.ytd.total_cents, cur)}
          sub={`Fuel ${money(d.ytd.fuel_cents, cur)} · Service ${money(d.ytd.service_cents, cur)} · Other ${money(d.ytd.expense_cents, cur)} · Upgrades ${money(d.ytd.upgrade_cents, cur)}`} />
      </div>
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Stat icon={Car} label={`Driven ${d.ytd.year}`} value={`${d.ytd.distance_estimated ? "~" : ""}${num(d.ytd.distance)} ${dl}`}
          sub={d.ytd.distance_estimated ? "Estimate from readings before and after Jan 1" : undefined} />
        {d.vehicles.slice(0, 3).map((v) => (
          <Stat key={v.vehicle_id} icon={Gauge} label={v.access === "owner" ? v.name : `${v.name} (shared)`}
            value={`${num(v.last_economy, 1)} ${el}`}
            sub={`Avg ${num(v.avg_economy, 1)} · ${v.total_cost_per_distance != null ? moneyAmount(v.total_cost_per_distance, cur, 3) + "/" + dl : "—"}`} />
        ))}
      </div>

      <Card>
        <CardHeader className="flex-row items-center justify-between">
          <CardTitle>Monthly cost (last 12 months)</CardTitle>
          <Button variant="ghost" size="sm" onClick={() => setShowTable(!showTable)}>{showTable ? "Show chart" : "Show table"}</Button>
        </CardHeader>
        <CardContent>
          {!hasSpend ? (
            <p className="py-8 text-center text-sm text-muted-foreground">No spending recorded in the last 12 months.</p>
          ) : showTable ? (
            <div className="overflow-x-auto">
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
                    <YAxis tickFormatter={fmt} width={56} tickLine={false} axisLine={false} tick={{ fill: "var(--muted-foreground)", fontSize: 12 }} />
                    <Tooltip
                      cursor={{ fill: "var(--muted)" }}
                      formatter={(v) => fmt(Number(v))}
                      labelFormatter={(_, p) => (p?.[0]?.payload?.month as string) ?? ""}
                      contentStyle={{ background: "var(--card)", border: "1px solid var(--border)", borderRadius: 8, color: "var(--foreground)" }}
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
                  <YAxis domain={["auto", "auto"]} width={40} tickLine={false} axisLine={false} tick={{ fill: "var(--muted-foreground)", fontSize: 12 }} />
                  <Tooltip
                    formatter={(v) => `${num(Number(v), 1)} ${el}`}
                    labelFormatter={(_, p) => (p?.[0]?.payload?.month as string) ?? ""}
                    contentStyle={{ background: "var(--card)", border: "1px solid var(--border)", borderRadius: 8, color: "var(--foreground)" }}
                  />
                  <Line type="monotone" dataKey="economy" name={el} stroke="var(--chart-1)" strokeWidth={2} connectNulls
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

/** The most urgent scheduled service: what, at what mileage and roughly when. */
function NextService({ r }: { r: Reminder }) {
  const when = expectedDate(r);
  return (
    <Card>
      <CardHeader className="flex-row items-center justify-between">
        <CardTitle className="flex items-center gap-2"><CalendarClock className="size-5" /> Next service</CardTitle>
        <Button variant="link" asChild size="sm"><Link to="/service">View all</Link></Button>
      </CardHeader>
      <CardContent>
        <Link to={`/vehicles/${r.vehicle_id}?tab=schedule`} className="grid gap-2 rounded-md border p-3 hover:bg-accent">
          <div className="flex items-start justify-between gap-2">
            <div className="min-w-0">
              <div className="break-words font-semibold">{r.title}</div>
              <div className="text-xs text-muted-foreground">{r.vehicle_name}</div>
            </div>
            <StatusBadge status={r.status} estimated={r.status_estimated} />
          </div>
          <dl className="grid grid-cols-2 gap-3">
            <div>
              <dt className="text-xs font-medium uppercase tracking-wide text-muted-foreground">Due at</dt>
              <dd className="text-lg font-bold tabular-nums">
                {r.due_mode !== "date" && r.due_odometer != null ? `${num(r.due_odometer)} ${r.odometer_unit}` : "—"}
              </dd>
            </div>
            <div>
              <dt className="text-xs font-medium uppercase tracking-wide text-muted-foreground">{when?.estimated ? "Estimated date" : "Due date"}</dt>
              <dd className="text-lg font-bold tabular-nums">{when ? civilDate(when.date) : "—"}</dd>
            </div>
          </dl>
        </Link>
      </CardContent>
    </Card>
  );
}

/** Documents that are expiring soon or have expired (hidden when none). */
function ExpiringDocuments({ vehicleId }: { vehicleId?: number }) {
  const docs = useDocuments();
  const rank = { overdue: 0, due: 1, upcoming: 2, ok: 3 } as const;
  const items = (docs.data ?? [])
    .filter((x) => x.status !== "ok" && (vehicleId === undefined || x.vehicle_id === vehicleId))
    .sort((a, b) => rank[a.status] - rank[b.status] || (a.days_remaining ?? 0) - (b.days_remaining ?? 0));
  if (items.length === 0) return null;
  return (
    <Card className="border-warning/60">
      <CardHeader><CardTitle className="flex items-center gap-2"><FileWarning className="size-5" /> Documents expiring</CardTitle></CardHeader>
      <CardContent className="grid gap-2">
        {items.slice(0, 5).map((x) => (
          <Link key={x.id} to={`/vehicles/${x.vehicle_id}?tab=documents`} className="flex items-center justify-between gap-2 rounded-md border p-3 hover:bg-accent">
            <div className="flex min-w-0 items-center gap-2">
              <DocIcon type={x.doc_type} className="size-4 shrink-0 text-muted-foreground" />
              <div className="min-w-0">
                <div className="truncate font-medium">{docTitle(x)}</div>
                <div className="truncate text-xs text-muted-foreground">{x.vehicle_name}</div>
              </div>
            </div>
            <ExpiryBadge status={x.status} days={x.days_remaining} expires={x.expires_on} />
          </Link>
        ))}
      </CardContent>
    </Card>
  );
}
