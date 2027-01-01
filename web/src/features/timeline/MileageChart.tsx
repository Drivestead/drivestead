import * as React from "react";
import { CartesianGrid, Line, LineChart, ReferenceDot, ResponsiveContainer, XAxis, YAxis } from "recharts";
import { CircleDot, Gauge, TriangleAlert, Wrench, Zap } from "lucide-react";
import { distanceLabel, money, num } from "@/lib/format";
import { cn } from "@/lib/utils";
import { TitledBox } from "@/components/ui/titled-box";
import { TYPE_LABEL, dateTicks, dayOf, groupMarkers, mileageOn, mileageTicks, when, wording, type Mark, type TimelineChart, type TimelineMarker, type TimelinePage } from "./model";

/** Each type has its own icon as well as its own color. The icon is dark on ochre, where white is hard to see. */
const MARK: Record<Mark, { icon: typeof Wrench; fill: string; ink: string }> = {
  service: { icon: Wrench, fill: "var(--chart-2)", ink: "var(--card)" },
  upgrades: { icon: Zap, fill: "var(--chart-4)", ink: "#14181f" },
  tires: { icon: CircleDot, fill: "var(--chart-1)", ink: "var(--card)" },
  issues: { icon: TriangleAlert, fill: "var(--destructive)", ink: "var(--card)" },
};
const ORDER = Object.keys(MARK) as Mark[];

const MARGIN = { top: 16, right: 16, bottom: 0, left: 0 }, AXIS = 28; // its height
const R = 12; // of a marker
const APART = 2 * R + 3;
const tick = { fill: "var(--muted-foreground)", fontSize: 12 };

type Point = TimelineMarker & { x: number; y: number; day: number; odo: number };

/** Mileage over time, with a marker for each service, upgrade, tire change and issue. Choosing one shows it in the list. */
export function MileageChart({ chart, units, currency, onPick }: {
  chart: TimelineChart; units: Pick<TimelinePage, "odometer_unit" | "economy_unit">; currency: string; onPick: (indexes: number[]) => void;
}) {
  const [size, setSize] = React.useState({ width: 0, height: 0 });
  const [over, setOver] = React.useState<number | null>(null); // pointed at, or focused
  const [stop, setStop] = React.useState(0); // the one that Tab goes to
  const box = React.useRef<HTMLDivElement>(null);
  const line = chart.mileage.map((p) => ({ day: dayOf(p.date), odometer: p.odometer }));
  if (line.length < 2) return null;

  const days = [...line.map((p) => p.day), ...chart.markers.map((m) => dayOf(m.date))];
  const from = Math.min(...days), to = Math.max(...days);
  const ys = mileageTicks(line[0].odometer, line[line.length - 1].odometer);
  const low = ys[0], high = ys[ys.length - 1];
  const axis = high >= 1_000_000 ? 66 : 50; // room for 1,250k
  const w = size.width - MARGIN.left - MARGIN.right - axis, h = size.height - MARGIN.top - MARGIN.bottom - AXIS;
  const xs = dateTicks(from, to, Math.max(2, Math.floor(w / 62)));
  const groups = w <= 0 ? [] : groupMarkers(chart.markers.map((m): Point => {
    const day = dayOf(m.date), odo = mileageOn(line, day);
    return { ...m, day, odo, x: ((day - from) / (to - from)) * w, y: (1 - (odo - low) / (high - low)) * h };
  }), APART);
  const tab = Math.min(stop, groups.length - 1);
  const title = (m: TimelineMarker) => wording(m, units).title;
  const words = (g: Point[]) => (g.length === 1 ? `${title(g[0])}, ${when(g[0], units)}` : `${g.length} entries, ${when(g[g.length - 1], units)}: ${g.map(title).join(", ")}`);
  const pick = (g: Point[]) => { setOver(null); onPick(g.map((m) => m.index)); };
  const keys = (e: React.KeyboardEvent, i: number) => {
    const next = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: groups.length - 1 }[e.key];
    if (e.key === "Enter" || e.key === " ") { e.preventDefault(); pick(groups[i]); }
    if (next == null || !groups[next]) return;
    e.preventDefault();
    setStop(next);
    box.current?.querySelector<SVGGElement>(`[data-marker="${next}"]`)?.focus();
  };
  const used = ORDER.filter((t) => chart.markers.some((m) => m.mark === t));
  const shown = over == null ? null : groups[over];
  const at = shown?.[0]; // a group is drawn where its first entry is, which keeps groups apart

  return (
    <TitledBox title="Mileage" icon={Gauge} className="mb-6 max-w-3xl">
      <div ref={box} className="relative h-56 sm:h-64" role="group"
        aria-label={`Mileage from ${num(line[0].odometer)} to ${num(line[line.length - 1].odometer)} ${distanceLabel(units.odometer_unit)}${groups.length ? ". Use the arrow keys to go through the markers" : ""}`}>
        <ResponsiveContainer width="100%" height="100%" onResize={(width, height) => setSize({ width, height })}>
          <LineChart data={line} margin={MARGIN} accessibilityLayer={false}>
            <CartesianGrid vertical={false} stroke="var(--border)" />
            <XAxis dataKey="day" type="number" domain={[from, to]} ticks={xs.map((t) => t.day)} interval={0} height={AXIS} tickMargin={6}
              tickFormatter={(d: number) => xs.find((t) => t.day === d)?.label ?? ""} tickLine={false} axisLine={false} tick={tick} />
            <YAxis tickMargin={8} domain={[low, high]} ticks={ys} interval={0} width={axis} tickLine={false} axisLine={false} tick={tick}
              tickFormatter={(n: number) => (high >= 10_000 && n ? `${num(n / 1000, n % 1000 ? 1 : 0)}k` : num(n))} />
            <Line type="linear" dataKey="odometer" stroke="var(--muted-foreground)" strokeWidth={2} dot={false} activeDot={false} isAnimationActive={false} />
            {groups.map((g, i) => {
              return (
                <ReferenceDot key={`${g[0].index}-${g.length}`} x={g[0].day} y={g[0].odo} ifOverflow="visible" shape={({ cx = 0, cy = 0 }: { cx?: number; cy?: number }) => (
                  <g role="button" tabIndex={i === tab ? 0 : -1} data-marker={i} aria-label={words(g)} className="group outline-none" transform={`translate(${cx} ${cy})`}
                    onClick={() => pick(g)} onKeyDown={(e) => keys(e, i)} onFocus={(e) => { setStop(i); if (e.currentTarget.matches(":focus-visible")) setOver(i); }} onBlur={() => setOver(null)}
                    onPointerEnter={(e) => e.pointerType === "mouse" && setOver(i)} onPointerLeave={() => setOver(null)}>
                    <circle r={R + 3} fill="none" strokeWidth={2} className="stroke-transparent group-hover:stroke-ring group-focus-visible:stroke-ring" />
                    <Marker marks={g.map((m) => m.mark)} />
                  </g>
                )} />
              );
            })}
          </LineChart>
        </ResponsiveContainer>
        {shown && at && (
          <div aria-hidden className={cn("pointer-events-none absolute z-10 w-64 max-w-full rounded-md border bg-card p-2.5 text-sm shadow-md", at.y > h / 2 ? "-translate-y-full" : "")}
            style={{ left: Math.max(0, Math.min(size.width - 256, MARGIN.left + axis + at.x - 128)), top: MARGIN.top + at.y + (at.y > h / 2 ? -R - 8 : R + 8) }}>
            <ul className="grid gap-1.5">
              {shown.slice(0, 4).map((m) => (
                <li key={m.index}>
                  <span className="flex justify-between gap-3 font-medium"><span className="min-w-0 truncate">{title(m)}</span>{!!m.cost_cents && <span className="tabular-nums">{money(m.cost_cents, currency)}</span>}</span>
                  <span className="block text-muted-foreground tabular-nums">{when(m, units)}</span>
                </li>
              ))}
            </ul>
            {shown.length > 4 && <p className="mt-1.5 text-muted-foreground">and {shown.length - 4} more</p>}
          </div>
        )}
      </div>
      {used.length > 0 && (
        <ul aria-label="Markers" className="mt-2 flex flex-wrap gap-x-4 gap-y-1.5 text-sm">
          {used.map((t) => <Key key={t} label={TYPE_LABEL[t]}><Marker marks={[t]} /></Key>)}
          {groups.some((g) => g.length > 1) && <Key label="Several together"><Marker marks={used.flatMap((t) => [t, t]).slice(0, 4)} text="2+" /></Key>}
        </ul>
      )}
    </TitledBox>
  );
}

function Key({ label, children }: { label: string; children: React.ReactNode }) {
  return <li className="flex items-center gap-1.5"><svg viewBox="-14 -14 28 28" className="size-6" aria-hidden>{children}</svg>{label}</li>;
}

/** One entry: its icon. Several: how many, in a ring with the colors of what is in it. */
function Marker({ marks, text }: { marks: Mark[]; text?: string }) {
  if (marks.length === 1) {
    const { icon: Icon, fill, ink } = MARK[marks[0]];
    return <><circle r={R} fill={fill} stroke="var(--card)" strokeWidth={1.5} /><Icon x={-7} y={-7} width={14} height={14} color={ink} aria-hidden /></>;
  }
  const kinds = ORDER.filter((t) => marks.includes(t)), part = (2 * Math.PI * (R - 1.5)) / kinds.length;
  return (
    <>
      <circle r={R + 1} fill="var(--card)" />
      {kinds.map((t, i) => <circle key={t} r={R - 1.5} fill="none" stroke={MARK[t].fill} strokeWidth={3} strokeDasharray={`${part} ${100}`} transform={`rotate(${-90 + (360 / kinds.length) * i})`} />)}
      <text textAnchor="middle" dominantBaseline="central" fontSize={marks.length > 99 || text ? 9 : 11} fontWeight={700} fill="var(--foreground)">{text ?? marks.length}</text>
    </>
  );
}
