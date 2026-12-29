import { Bar, BarChart, Cell, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { Receipt } from "lucide-react";
import * as React from "react";
import { apiUrl } from "@/lib/api";
import type { FuelLog } from "@/lib/types";
import type { FuelRow, FuelSort, FuelSortKey } from "@/lib/fuelSort";
import { date, money, num } from "@/lib/format";
import { Select } from "@/components/ui/input";

/** Economy of the last 20 fill-ups that have one. The newest bar is the dark one. */
export function EconomyStrip({ logs, average, unit }: { logs: FuelLog[]; average?: number | null; unit: string }) {
  const data = logs.filter((l) => l.economy != null).sort((a, b) => a.filled_at - b.filled_at).slice(-20)
    .map((l) => ({ economy: l.economy!, date: date(l.filled_at) }));
  if (data.length < 2) return null;
  const last = data[data.length - 1].economy;
  // Compare the figures as shown, so the difference always adds up.
  const gap = average != null ? Number(last.toFixed(1)) - Number(average.toFixed(1)) : 0;
  const against = average == null ? "" : Math.abs(gap) < 0.05 ? ", right on average" : `, ${num(Math.abs(gap), 1)} ${gap < 0 ? "below" : "above"} average`;
  return (
    <section className="mb-8">
      <h2 className="text-xl font-semibold">{num(last, 1)} {unit} on the last tank{against}</h2>
      <div className="mt-3 h-36" role="img" aria-label={`Bar chart of ${unit} for the last ${data.length} fill-ups. The figures are in the list below.`}>
        <ResponsiveContainer width="100%" height="100%">
          <BarChart data={data} margin={{ top: 4, right: 0, left: 0, bottom: 0 }} barCategoryGap={3}>
            <XAxis dataKey="date" hide />
            <YAxis hide domain={[0, "dataMax"]} />
            <Tooltip cursor={{ fill: "var(--muted)" }} formatter={(v) => [`${num(Number(v), 1)} ${unit}`, "Economy"]}
              contentStyle={{ background: "var(--card)", border: "1px solid var(--border)", borderRadius: 6, color: "var(--foreground)" }} />
            <Bar dataKey="economy" isAnimationActive={false}>
              {data.map((_, i) => <Cell key={i} fill={i === data.length - 1 ? "var(--chart-1)" : "var(--chart-3)"} />)}
            </Bar>
            {average != null && <ReferenceLine y={average} stroke="var(--foreground)" strokeDasharray="3 3" />}
          </BarChart>
        </ResponsiveContainer>
      </div>
      <p className="mt-1 flex justify-between gap-3 text-sm text-muted-foreground">
        <span>{data[0].date}</span>
        {average != null && <span>Dashed line: {num(average, 1)} average</span>}
      </p>
    </section>
  );
}

const SORTS: { value: `${FuelSortKey}:${FuelSort["dir"]}`; label: string }[] = [
  { value: "date:desc", label: "Newest first" },
  { value: "date:asc", label: "Oldest first" },
  { value: "economy:desc", label: "Highest economy" },
  { value: "economy:asc", label: "Lowest economy" },
  { value: "total:desc", label: "Highest total" },
  { value: "total:asc", label: "Lowest total" },
  { value: "odometer:desc", label: "Highest odometer" },
  { value: "odometer:asc", label: "Lowest odometer" },
  { value: "trip:desc", label: "Longest trip" },
  { value: "trip:asc", label: "Shortest trip" },
  { value: "volume:desc", label: "Most fuel" },
  { value: "volume:asc", label: "Least fuel" },
  { value: "station:asc", label: "Station, A to Z" },
  { value: "station:desc", label: "Station, Z to A" },
];

/**
 * The log on a phone: two lines a fill-up, under a heading for each month when
 * it is in date order. Tapping a row edits it.
 */
export function PhoneFuelLog({ logs, limit, sort, onSort, unit, distance, currency, onEdit, note }: {
  logs: FuelRow[]; limit: number; sort: FuelSort; onSort: (s: FuelSort) => void; unit: string; distance: string; currency: string;
  onEdit: (l: FuelLog) => void; note: (l: FuelLog) => React.ReactNode;
}) {
  const byMonth = sort.key === "date";
  const groups: { month: number; name: string; cents: number; rows: FuelRow[] }[] = [];
  for (const [i, l] of logs.entries()) {
    const at = new Date(l.filled_at * 1000);
    const month = byMonth ? at.getFullYear() * 12 + at.getMonth() : 0;
    if (groups.at(-1)?.month !== month) {
      groups.push({ month, name: at.toLocaleDateString(undefined, { month: "long", year: "numeric" }), cents: 0, rows: [] });
    }
    const g = groups.at(-1)!;
    // A month cut short by the limit still shows its full total.
    if (i < limit) g.rows.push(l);
    g.cents += l.total_cost_cents;
  }
  return (
    <div>
      <Select aria-label="Sort fill-ups" className="mb-4 w-auto" value={`${sort.key}:${sort.dir}`}
        onChange={(e) => { const [key, dir] = e.target.value.split(":"); onSort({ key, dir } as FuelSort); }}>
        {SORTS.map((s) => <option key={s.value} value={s.value}>{s.label}</option>)}
      </Select>
      <div className="grid grid-cols-1 gap-6">
        {groups.filter((g) => g.rows.length > 0).map((g) => (
          <section key={g.month}>
            {byMonth && (
              <h3 className="flex justify-between gap-3 border-b-2 border-foreground pb-1 font-semibold">
                <span>{g.name}</span><span className="tabular-nums">{money(g.cents, currency)}</span>
              </h3>
            )}
            <ul className="divide-y">
              {g.rows.map((l) => <PhoneRow key={l.id} l={l} byMonth={byMonth} unit={unit} distance={distance} currency={currency} onEdit={onEdit} note={note(l)} />)}
            </ul>
          </section>
        ))}
      </div>
    </div>
  );
}

function PhoneRow({ l, byMonth, unit, distance, currency, onEdit, note }: {
  l: FuelRow; byMonth: boolean; unit: string; distance: string; currency: string; onEdit: (l: FuelLog) => void; note: React.ReactNode;
}) {
  const facts = [
    !byMonth && date(l.filled_at),
    l.odometer != null ? `${num(l.odometer)} ${distance}` : l.trip != null && `${num(l.trip, 1)} ${distance} trip`,
    !l.is_full && "partial",
    l.missed_previous && "missed one before",
    l.unusual_tank && "unusual tank",
  ].filter(Boolean).join(", ");
  const content = (
    <>
      {byMonth && (
        <>
          <span className="sr-only">{date(l.filled_at)}, </span>
          <span className="w-9 shrink-0 text-2xl font-semibold tabular-nums" aria-hidden>{new Date(l.filled_at * 1000).getDate()}</span>
        </>
      )}
      <span className="min-w-0 flex-1">
        <span className="block truncate font-medium">{l.station ?? "Fill-up"}</span>
        <span className="block text-sm text-muted-foreground tabular-nums">{facts}</span>
        {note}
      </span>
      <span className="shrink-0 text-right tabular-nums">
        <span className="block font-semibold">{l.economy != null ? `${num(l.economy, 1)} ${unit}` : "—"}</span>
        <span className="block text-sm text-muted-foreground">{money(l.total_cost_cents, currency)}</span>
      </span>
    </>
  );
  const row = "flex min-w-0 flex-1 items-center gap-3 py-3 text-left relative";
  return (
    <li className="flex items-center gap-1">
      {l.can_edit
        ? <button type="button" className={`${row} rounded-sm focus-visible:outline-2 focus-visible:outline-ring`} onClick={() => onEdit(l)}><span className="sr-only">Edit fill-up, </span>{content}</button>
        : <div className={row}>{content}</div>}
      {!!l.receipts?.length && (
        <a href={apiUrl(`api/attachments/${l.receipts[0].id}/file`)} target="_blank" rel="noreferrer"
          className="-mr-3 grid size-11 shrink-0 place-items-center text-muted-foreground" aria-label="View receipt">
          <Receipt className="size-4" aria-hidden />
        </a>
      )}
    </li>
  );
}
