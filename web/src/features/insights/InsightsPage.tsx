import * as React from "react";
import { useQuery } from "@tanstack/react-query";
import { useSearchParams } from "react-router";
import { ChevronDown, ChevronRight } from "lucide-react";
import { CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { get } from "@/lib/api";
import { civilDate, money, moneyAmount, vehicleTitle, volumeLabel } from "@/lib/format";
import { useVehicles } from "@/lib/queries";
import type { ReportResult } from "@/lib/types";
import { ReportView } from "@/features/reports/ReportView";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Select } from "@/components/ui/input";
import { Badge, EmptyState, ErrorBox, Field, Loading, PageHeader, Tabs } from "@/components/ui/misc";

type Tab = "year" | "fuel";

type YearReview = {
  year: number;
  years: number[];
  report: ReportResult;
  biggest_services: { vehicle_id: number; vehicle_name: string; date: string; title: string; cost_cents: number }[];
};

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
};

export function InsightsPage() {
  const [params, setParams] = useSearchParams();
  const tab: Tab = params.get("tab") === "fuel" ? "fuel" : "year";
  return (
    <>
      <PageHeader title="Insights" />
      <Tabs<Tab>
        value={tab}
        onChange={(t) => setParams(t === "year" ? {} : { tab: t }, { replace: true })}
        tabs={[{ value: "year", label: "Year in review" }, { value: "fuel", label: "Fuel prices" }]}
      />
      {tab === "year" ? <YearInReview /> : <Stations />}
    </>
  );
}

function YearInReview() {
  const [year, setYear] = React.useState("");
  const q = useQuery({
    queryKey: ["insights", "year", year],
    queryFn: () => get<YearReview>(`api/insights/year${year ? `?year=${year}` : ""}`),
    staleTime: 0,
  });
  if (q.isLoading) return <Loading />;
  if (q.error || !q.data) return <ErrorBox error={q.error} />;
  const d = q.data;
  const currency = d.report.units.currency;
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
      <Field label="Year" htmlFor="review_year" className="max-w-40">
        <Select id="review_year" value={String(d.year)} onChange={(e) => setYear(e.target.value)}>
          {d.years.map((y) => <option key={y} value={y}>{y}</option>)}
        </Select>
      </Field>
      <Card>
        <CardContent className="pt-4">
          <ReportView result={d.report} />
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
                    <div className="font-medium">{r.title}</div>
                    <div className="text-xs text-muted-foreground">{r.vehicle_name} · {civilDate(r.date)}</div>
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
      {q.isLoading ? <Loading /> : q.error || !d ? <ErrorBox error={q.error} /> : d.stations.length === 0 ? (
        <EmptyState title="No stations yet">Add the station name when you log a fill-up, and prices show up here.</EmptyState>
      ) : (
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
                        {s.fills} fill-up{s.fills === 1 ? "" : "s"} · last {price(s.last_price)} on {civilDate(s.last_date)}
                        {s.vs_usual != null && <> · against others {s.vs_usual > 0 ? "+" : ""}{price(s.vs_usual)}</>}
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
      )}
    </div>
  );
}

function PriceHistory({ s, price }: { s: Station; price: (v: number) => string }) {
  const tick = { fill: "var(--muted-foreground)", fontSize: 12 };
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
                contentStyle={{ background: "var(--card)", border: "1px solid var(--border)", borderRadius: 8, color: "var(--foreground)" }} />
              <Line type="linear" dataKey="price" name="Price" stroke="var(--chart-1)" strokeWidth={2}
                dot={{ r: 3, fill: "var(--chart-1)", stroke: "var(--card)", strokeWidth: 2 }} />
            </LineChart>
          </ResponsiveContainer>
        </div>
      )}
    </div>
  );
}
