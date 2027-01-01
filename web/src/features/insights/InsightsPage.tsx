import { loadError } from "@/lib/loadError";
import * as React from "react";
import { HiddenNote } from "@/components/HiddenNote";
import { useQuery } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router";
import { Button } from "@/components/ui/button";
import { ChartColumn, ChevronDown, ChevronRight } from "lucide-react";
import { Bar, BarChart, CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { get } from "@/lib/api";
import { civilDate, distanceLabel, money, moneyAmount, vehicleTitle, volumeLabel } from "@/lib/format";
import { useVehicles } from "@/lib/queries";
import { useShown } from "@/lib/features";
import { Timeline } from "@/features/timeline/Timeline";
import type { ReportResult, ReportSection } from "@/lib/types";
import { ReportView } from "@/features/reports/ReportView";
import { formatValue } from "@/features/reports/reportFormat";
import { barPercent, comparison, monthLabel, priceGap, spendParts } from "./insightsFormat";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Select } from "@/components/ui/input";
import { Badge, EmptyState, ErrorBox, Field, Loading, PageHeader, Tabs } from "@/components/ui/misc";

type Tab = "year" | "fuel" | "timeline";

type YearReview = {
  year: number;
  years: number[];
  default_year: number;
  report: ReportResult;
  months: MonthPoint[];
  previous_months: MonthPoint[] | null;
  biggest_services: { vehicle_id: number; vehicle_name: string; date: string; title: string; cost_cents: number; repair: boolean }[];
};

type MonthPoint = { label: string; spend: number | null };

type Station = {
  name: string;
  fills: number;
  avg_price: number;
  min_price: number;
  max_price: number;
  last_price: number;
  last_date: string;
  vs_usual: number | null;
  compared: number;
  points: { date: string; price: number }[];
};

type FuelPrices = {
  volume_unit: "gal_us" | "l";
  currency: string;
  grades: string[];
  stations: Station[];
  cheapest: string;
  monthly: { month: string; price: number | null }[];
};

const tick = { fill: "var(--muted-foreground)", fontSize: 12 };
const tooltipStyle = { background: "var(--card)", border: "1px solid var(--border)", borderRadius: 6, color: "var(--foreground)" };

export function InsightsPage() {
  const [params, setParams] = useSearchParams();
  const shown = useShown();
  const asked = params.get("tab");
  const tab: Tab = asked === "fuel" || asked === "timeline" ? asked : "year";
  return (
    <>
      <PageHeader title="Insights" tabs={
        <Tabs<Tab>
          value={tab}
          onChange={(t) => setParams(t === "year" ? {} : { tab: t }, { replace: true })}
          tabs={[{ value: "year", label: "Year in review" }, { value: "fuel", label: "Fuel prices" },
            // Hidden, it is there until you leave it, like the tabs of a vehicle.
            ...(shown("timeline") || tab === "timeline" ? [{ value: "timeline" as const, label: "Timeline" }] : [])]}
        />
      } />
      <HiddenNote feature="insights" />
      {tab === "year" ? <YearInReview /> : tab === "fuel" ? <Stations /> : <Timeline />}
    </>
  );
}

function YearInReview() {
  const [year, setYear] = React.useState("");
  const q = useQuery({
    queryKey: ["insights", "year", year],
    // With no year chosen, a new year with nothing logged yet opens on the last one that has something.
    queryFn: async () => {
      const review = await get<YearReview>(`api/insights/year${year ? `?year=${year}` : ""}`);
      return year || review.default_year === review.year ? review : get<YearReview>(`api/insights/year?year=${review.default_year}`);
    },
    staleTime: 0,
  });
  if (q.isLoading) return <Loading />;
  if (loadError(q) || !q.data) return <ErrorBox error={loadError(q)} />;
  const d = q.data;
  if (d.report.vehicles.length === 0 && d.years.length <= 1 && spendParts(d.report.total).length === 0) {
    return (
      <EmptyState icon={<ChartColumn className="size-8" />} title="Nothing to review yet">
        The year's spending, distance and fuel economy show here once something is logged.
        <div><Button asChild className="mt-3"><Link to="/vehicles">Go to vehicles</Link></Button></div>
      </EmptyState>
    );
  }
  const currency = d.report.units.currency;
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
      <Field label="Year" htmlFor="review_year" className="max-w-40">
        <Select id="review_year" value={String(d.year)} onChange={(e) => setYear(e.target.value)}>
          {d.years.map((y) => <option key={y} value={y}>{y}</option>)}
        </Select>
      </Field>
      <p className="text-sm text-muted-foreground">
        {!year && d.year !== d.years[0] && <>Nothing is logged in {d.years[0]} yet, so this is {d.year}. </>}
        {civilDate(d.report.period_start)} to {civilDate(d.report.period_end)}
        {d.report.previous_label && <>, compared with {d.year === new Date().getFullYear() ? "the same dates in " : ""}{d.year - 1}</>}
      </p>
      <Tiles report={d.report} />
      <Months data={d} currency={currency} />
      <div className="grid grid-cols-[minmax(0,1fr)] gap-x-10 gap-y-4 lg:grid-cols-2">
        <Spending report={d.report} year={d.year} />
        {d.report.vehicles.length > 0 && <ByVehicle report={d.report} />}
      </div>
      <Card>
        <CardContent className="pt-4">
          <Disclosure label="All figures"><ReportView result={d.report} /></Disclosure>
        </CardContent>
      </Card>
      <Card>
        <CardHeader><CardTitle>Biggest service costs</CardTitle></CardHeader>
        <CardContent className="text-sm">
          {d.biggest_services.length === 0 ? <p className="text-muted-foreground">No service costs recorded in {d.year}.</p> : (
            <ul className="divide-y">
              {d.biggest_services.map((r, i) => (
                <li key={i} className="flex items-start justify-between gap-3 py-2">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-1 font-medium">{r.title}{r.repair && <Badge variant="outline">Repair</Badge>}</div>
                    <div className="text-xs text-muted-foreground">{r.vehicle_name}, {civilDate(r.date)}</div>
                  </div>
                  <div className="shrink-0 font-medium tabular-nums">{money(r.cost_cents, currency)}</div>
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      </Card>
    </div>
  );
}

function Disclosure({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <details>
      <summary className="flex min-h-11 w-fit items-center text-sm font-medium underline underline-offset-4">{label}</summary>
      <div className="mt-3">{children}</div>
    </details>
  );
}

function Tiles({ report }: { report: ReportResult }) {
  const metrics = ["total_spend", "distance", "fuel_economy", "cost_per_distance"]
    .flatMap((k) => report.metrics.filter((m) => m.key === k));
  const s = report.total;
  const label = (key: string, fallback: string) => (key === "cost_per_distance" ? `Cost per ${distanceLabel(report.units.distance) === "km" ? "km" : "mile"}` : fallback);
  return (
    <div className="grid-pair grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
      {metrics.map((m) => (
        <Card key={m.key}>
          <CardContent className="pt-4">
            <div className="text-xs text-muted-foreground">{label(m.key, m.label)}</div>
            <div className="break-words text-xl font-semibold tabular-nums">
              {s.estimated?.includes(m.key) && "~"}{formatValue(m.kind, s.values[m.key], report.units)}
            </div>
            <div className="text-xs text-muted-foreground">{comparison(m, s, report.units)}</div>
          </CardContent>
        </Card>
      ))}
    </div>
  );
}

/** A figure with a bar under it. The figure carries the value; the bar is decoration. */
function BarRow({ label, value, percent, sub }: { label: string; value: string; percent: number; sub?: string }) {
  return (
    <li>
      <div className="flex justify-between gap-3">
        <span className="min-w-0 break-words">{label}</span>
        <span className="shrink-0 font-medium tabular-nums">{value}</span>
      </div>
      <div aria-hidden className="mt-1 h-2.5 rounded bg-muted">
        <div className="h-full rounded-r" style={{ width: `${percent}%`, background: "var(--chart-1)" }} />
      </div>
      {sub && <div className="mt-0.5 text-xs text-muted-foreground">{sub}</div>}
    </li>
  );
}

function Spending({ report, year }: { report: ReportResult; year: number }) {
  const rows = spendParts(report.total);
  const top = Math.max(0, ...rows.map((r) => r.value));
  const cur = report.units.currency;
  return (
    <Card>
      <CardHeader><CardTitle>Where the money went</CardTitle></CardHeader>
      <CardContent className="text-sm">
        {rows.length === 0 ? <p className="text-muted-foreground">Nothing spent in {year}.</p> : (
          <ul className="grid gap-3">
            {rows.map((r) => (
              <BarRow key={r.label} label={r.label} value={moneyAmount(r.value, cur)} percent={barPercent(r.value, top)}
                sub={r.previous != null ? `${year - 1}: ${moneyAmount(r.previous, cur)}` : undefined} />
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  );
}

function ByVehicle({ report }: { report: ReportResult }) {
  const spend = (s: ReportSection) => s.values.total_spend ?? 0;
  const top = Math.max(0, ...report.vehicles.map(spend));
  const value = (s: ReportSection, key: string) => {
    const m = report.metrics.find((x) => x.key === key);
    return m && s.values[key] != null ? `${s.estimated?.includes(key) ? "~" : ""}${formatValue(m.kind, s.values[key], report.units)}` : "";
  };
  return (
    <Card>
      <CardHeader><CardTitle>By vehicle</CardTitle></CardHeader>
      <CardContent className="text-sm">
        <ul className="grid gap-3">
          {report.vehicles.map((s) => (
            <BarRow key={s.vehicle_id} label={s.name} value={value(s, "total_spend")} percent={barPercent(spend(s), top)}
              sub={[value(s, "distance"), value(s, "fuel_economy"), value(s, "cost_per_distance")].filter(Boolean).join(", ")} />
          ))}
        </ul>
      </CardContent>
    </Card>
  );
}

function Months({ data, currency }: { data: YearReview; currency: string }) {
  const before = data.previous_months;
  const rows = data.months.map((m, i) => ({ month: m.label, now: m.spend, before: before?.[i]?.spend ?? null }));
  const amount = (v: number | null) => (v == null ? "–" : moneyAmount(v, currency));
  const thisYear = String(data.year);
  const lastYear = String(data.year - 1);
  return (
    <Card>
      <CardHeader><CardTitle>Spending by month</CardTitle></CardHeader>
      <CardContent>
        {before && (
          <div className="mb-2 flex gap-4 text-xs text-muted-foreground">
            <span className="flex items-center gap-1.5"><span aria-hidden className="size-2.5 rounded-sm bg-[var(--chart-previous)]" />{lastYear}</span>
            <span className="flex items-center gap-1.5"><span aria-hidden className="size-2.5 rounded-sm bg-[var(--chart-1)]" />{thisYear}</span>
          </div>
        )}
        <div className="h-52" role="img" aria-label={`Spending by month in ${thisYear}. The figures are listed below.`}>
          <ResponsiveContainer width="100%" height="100%">
            <BarChart data={rows} margin={{ top: 4, right: 0, left: 0, bottom: 0 }} barGap={2}>
              <CartesianGrid vertical={false} stroke="var(--border)" />
              <XAxis dataKey="month" tickFormatter={(v: string) => v.slice(0, 1)} interval={0} tickLine={false} axisLine={false} tick={tick} />
              <YAxis width={44} tickLine={false} axisLine={false} tick={tick} tickFormatter={(v: number) => v.toLocaleString(undefined, { notation: "compact" })} />
              <Tooltip cursor={{ fill: "var(--muted)" }} formatter={(v) => moneyAmount(Number(v), currency)} contentStyle={tooltipStyle} />
              {before && <Bar dataKey="before" name={lastYear} fill="var(--chart-previous)" radius={[2, 2, 0, 0]} />}
              <Bar dataKey="now" name={thisYear} fill="var(--chart-1)" radius={[2, 2, 0, 0]} />
            </BarChart>
          </ResponsiveContainer>
        </div>
        <div className="mt-2">
          <Disclosure label="Show the numbers">
            <table className="w-full text-sm tabular-nums">
              <thead>
                <tr className="text-xs text-muted-foreground">
                  <th className="py-1 text-left font-medium">Month</th>
                  {before && <th className="py-1 text-right font-medium">{lastYear}</th>}
                  <th className="py-1 text-right font-medium">{thisYear}</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((r) => (
                  <tr key={r.month} className="border-t">
                    <td className="py-1">{r.month}</td>
                    {before && <td className="py-1 text-right text-muted-foreground">{amount(r.before)}</td>}
                    <td className="py-1 text-right">{amount(r.now)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </Disclosure>
        </div>
      </CardContent>
    </Card>
  );
}

/** Each station against what was paid elsewhere: left of the line is cheaper. */
function Comparison({ data }: { data: FuelPrices }) {
  const rows = data.stations.filter((s) => s.vs_usual != null).sort((a, b) => a.vs_usual! - b.vs_usual!).slice(0, 8);
  if (rows.length < 2) return null;
  const widest = Math.max(...rows.map((s) => Math.abs(s.vs_usual!)));
  return (
    <Card>
      <CardHeader><CardTitle>Which station is cheapest?</CardTitle></CardHeader>
      <CardContent className="text-sm">
        <p className="mb-3 text-muted-foreground">Compared with what you paid elsewhere within 30 days. Left of the line is cheaper.</p>
        <ul className="grid gap-3">
          {rows.map((s) => {
            const gap = s.vs_usual!;
            const width = widest > 0 ? (Math.abs(gap) / widest) * 48 : 0;
            return (
              <li key={s.name}>
                <div className="flex justify-between gap-3">
                  <span className="min-w-0 break-words font-medium">{s.name}</span>
                  <span className="shrink-0 font-medium tabular-nums">{priceGap(gap, data.currency)}</span>
                </div>
                <div aria-hidden className="relative mt-1 h-2.5 rounded bg-muted">
                  <div className="absolute inset-y-0" style={gap < 0
                    ? { left: `${50 - width}%`, width: `${width}%`, background: "var(--chart-1)" }
                    : { left: "50%", width: `${width}%`, background: "var(--chart-previous)" }} />
                  <div className="absolute -inset-y-0.5 left-1/2 w-px bg-muted-foreground" />
                </div>
                <div className="mt-0.5 text-xs text-muted-foreground">{s.compared} fill-up{s.compared === 1 ? "" : "s"} compared</div>
              </li>
            );
          })}
        </ul>
      </CardContent>
    </Card>
  );
}

function MonthlyPrice({ data }: { data: FuelPrices }) {
  const paid = data.monthly.filter((m) => m.price != null);
  if (paid.length < 2) return null;
  const price = (v: number) => moneyAmount(v, data.currency, 3);
  const unit = volumeLabel(data.volume_unit);
  return (
    <Card>
      <CardHeader><CardTitle>What you've paid per {data.volume_unit === "l" ? "liter" : "gallon"}</CardTitle></CardHeader>
      <CardContent className="text-sm">
        <p className="mb-2 text-muted-foreground">
          Monthly average: {price(paid[0].price!)} in {monthLabel(paid[0].month)}, {price(paid[paid.length - 1].price!)} in {monthLabel(paid[paid.length - 1].month)}.
        </p>
        <div className="h-40" role="img" aria-label={`Average price per ${unit} by month. The figures are listed below.`}>
          <ResponsiveContainer width="100%" height="100%">
            <LineChart data={data.monthly} margin={{ top: 8, right: 8, left: 0, bottom: 0 }}>
              <CartesianGrid vertical={false} stroke="var(--border)" />
              <XAxis dataKey="month" tickFormatter={(v: string) => monthLabel(v).slice(0, 1)} interval={0} tickLine={false} axisLine={false} tick={tick} />
              <YAxis domain={["auto", "auto"]} width={44} tickLine={false} axisLine={false} tick={tick} tickFormatter={(v: number) => v.toFixed(2)} />
              <Tooltip labelFormatter={(v) => monthLabel(String(v))} formatter={(v) => price(Number(v))} contentStyle={tooltipStyle} />
              <Line type="linear" dataKey="price" name="Average" connectNulls stroke="var(--chart-1)" strokeWidth={2}
                dot={{ r: 3, fill: "var(--chart-1)", stroke: "var(--card)", strokeWidth: 2 }} />
            </LineChart>
          </ResponsiveContainer>
        </div>
        <div className="mt-2">
          <Disclosure label="Show the numbers">
            <ul className="divide-y tabular-nums">
              {paid.map((m) => (
                <li key={m.month} className="flex justify-between py-1"><span>{monthLabel(m.month)}</span><span>{price(m.price!)}</span></li>
              ))}
            </ul>
          </Disclosure>
        </div>
      </CardContent>
    </Card>
  );
}

function Stations() {
  const vehicles = useVehicles();
  const [vehicle, setVehicle] = React.useState("");
  const [grade, setGrade] = React.useState("");
  const [open, setOpen] = React.useState<string | null>(null);
  const q = useQuery({
    queryKey: ["insights", "fuel", vehicle, grade],
    queryFn: () => {
      const p = new URLSearchParams();
      if (vehicle) p.set("vehicle_id", vehicle);
      if (grade) p.set("grade", grade);
      return get<FuelPrices>(`api/insights/fuel-prices?${p}`);
    },
    staleTime: 0,
  });
  const d = q.data;
  const unit = d ? volumeLabel(d.volume_unit) : "";
  const price = (v: number) => moneyAmount(v, d!.currency, 3);
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
      <div className="grid gap-3 sm:grid-cols-2 sm:max-w-lg">
        <Field label="Vehicle" htmlFor="fp_vehicle">
          <Select id="fp_vehicle" value={vehicle} onChange={(e) => { setVehicle(e.target.value); setGrade(""); }}>
            <option value="">All vehicles</option>
            {vehicles.data?.map((v) => <option key={v.id} value={v.id}>{vehicleTitle(v)}</option>)}
          </Select>
        </Field>
        <Field label="Fuel grade" htmlFor="fp_grade">
          <Select id="fp_grade" value={grade} onChange={(e) => setGrade(e.target.value)}>
            <option value="">All grades</option>
            {d?.grades.map((g) => <option key={g} value={g}>{g}</option>)}
          </Select>
        </Field>
      </div>
      {q.isLoading ? <Loading /> : loadError(q) || !d ? <ErrorBox error={loadError(q)} /> : d.stations.length === 0 ? (
        <EmptyState title="No stations yet">Add the station name when you log a fill-up, and prices show up here.</EmptyState>
      ) : (
        <>
        <Comparison data={d} />
        <MonthlyPrice data={d} />
        <Card>
          <CardHeader><CardTitle>Stations</CardTitle></CardHeader>
          <CardContent className="grid gap-2 text-sm">
            <p className="text-muted-foreground">
              {d.cheapest ? <><strong className="text-foreground">{d.cheapest}</strong> is usually cheapest for you. </> : "There isn't enough to say which is cheapest yet. "}
              "Against others" compares each fill-up with what you paid elsewhere within 30 days for the same grade.
            </p>
            <ul className="divide-y">
              {d.stations.map((s) => (
                <li key={s.name} className="py-2">
                  <button type="button" className="flex w-full items-start gap-2 text-left" aria-expanded={open === s.name}
                    onClick={() => setOpen(open === s.name ? null : s.name)}>
                    {open === s.name ? <ChevronDown className="mt-0.5 size-4 shrink-0" /> : <ChevronRight className="mt-0.5 size-4 shrink-0" />}
                    <span className="min-w-0 flex-1">
                      <span className="flex flex-wrap items-center gap-2">
                        <span className="break-words font-medium">{s.name}</span>
                        {s.name === d.cheapest && <Badge className="whitespace-nowrap">Usually cheapest</Badge>}
                      </span>
                      <span className="block text-xs text-muted-foreground">
                        {s.fills} fill-up{s.fills === 1 ? "" : "s"}, last {price(s.last_price)} on {civilDate(s.last_date)}
                        {s.vs_usual != null && <>, against others {s.vs_usual > 0 ? "+" : ""}{price(s.vs_usual)}</>}
                      </span>
                    </span>
                    <span className="shrink-0 text-right tabular-nums">
                      <span className="block font-medium">{price(s.avg_price)}</span>
                      <span className="block text-xs text-muted-foreground">avg per {unit}</span>
                    </span>
                  </button>
                  {open === s.name && <PriceHistory s={s} price={price} />}
                </li>
              ))}
            </ul>
          </CardContent>
        </Card>
        </>
      )}
    </div>
  );
}

function PriceHistory({ s, price }: { s: Station; price: (v: number) => string }) {
  return (
    <div className="mt-2 pl-6">
      <p className="text-xs text-muted-foreground">Paid {price(s.min_price)} to {price(s.max_price)}</p>
      {s.points.length > 1 && (
        <div className="h-40" role="img" aria-label={`Price history at ${s.name}`}>
          <ResponsiveContainer width="100%" height="100%">
            <LineChart data={s.points} margin={{ top: 8, right: 8, left: 0, bottom: 0 }}>
              <CartesianGrid vertical={false} stroke="var(--border)" />
              <XAxis dataKey="date" tickFormatter={civilDate} tickLine={false} axisLine={false} tick={tick} minTickGap={24} />
              <YAxis domain={["auto", "auto"]} width={56} tickLine={false} axisLine={false} tick={tick} tickFormatter={(v: number) => v.toFixed(2)} />
              <Tooltip labelFormatter={(v) => civilDate(String(v))} formatter={(v) => price(Number(v))}
                contentStyle={tooltipStyle} />
              <Line type="linear" dataKey="price" name="Price" stroke="var(--chart-1)" strokeWidth={2}
                dot={{ r: 3, fill: "var(--chart-1)", stroke: "var(--card)", strokeWidth: 2 }} />
            </LineChart>
          </ResponsiveContainer>
        </div>
      )}
    </div>
  );
}
