import { CartesianGrid, Line, LineChart, ReferenceLine, ResponsiveContainer, XAxis, YAxis } from "recharts";
import { num } from "@/lib/format";
import { fromUm, treadText, type TireGroup, type TreadUnit } from "./model";

const tick = { fill: "var(--muted-foreground)", fontSize: 12 };

/** Measured tread as a solid line, the estimate as a dashed one down to the replacement line. */
export function WearChart({ g, replaceAtUm, u, distance }: { g: TireGroup; replaceAtUm: number; u: TreadUnit; distance: string }) {
  const points = g.points.map((p) => ({ x: p.distance, tread: fromUm(p.depth_um, u) }));
  const last = points[points.length - 1];
  const limit = fromUm(replaceAtUm, u);
  // An estimate already behind the last reading has no line of its own.
  const end = g.replace_distance != null && g.replace_distance > last.x ? g.replace_distance : null;
  const top = Math.ceil(Math.max(limit, ...points.map((p) => p.tread)) / 2) * 2;
  const step = [1000, 5000, 10000, 20000, 50000].find((s) => ((end ?? last.x) * 1.06) / s <= 7) ?? 100000;
  const max = Math.max(step, Math.ceil(((end ?? last.x) * 1.06) / step) * step);
  const data: { x: number; tread?: number; est?: number }[] = points.map((p) => ({ ...p }));
  data[data.length - 1].est = last.tread;
  if (end) data.push({ x: end, est: limit });
  return (
    <div className="h-48 lg:h-56" role="img" aria-label={`Tread by ${distance} on the tire: ${g.points.map((p) => `${treadText(p.depth_um, u)} at ${num(p.distance)}`).join(", ")}${end ? `. Expected to reach ${treadText(replaceAtUm, u)} at about ${num(end)}` : ""}`}>
      <ResponsiveContainer width="100%" height="100%">
        <LineChart data={data} margin={{ top: 8, right: 14, left: 0, bottom: 0 }} accessibilityLayer={false}>
          <CartesianGrid vertical={false} stroke="var(--border)" />
          <XAxis dataKey="x" type="number" domain={[0, max]} ticks={Array.from({ length: Math.floor(max / step) + 1 }, (_, i) => i * step)} tickFormatter={(v: number) => (v ? `${v / 1000}k` : "New")} tickLine={false} axisLine={false} tick={tick} />
          <YAxis domain={[0, top]} ticks={Array.from({ length: top / 2 + 1 }, (_, i) => i * 2)} width={26} tickLine={false} axisLine={false} tick={tick} />
          <ReferenceLine y={limit} stroke="var(--destructive)" strokeWidth={1.5} label={{ value: `Replace at ${treadText(replaceAtUm, u)}`, position: "insideBottomLeft", fill: "var(--destructive)", fontSize: 13, fontWeight: 600 }} />
          <Line type="linear" dataKey="est" stroke="var(--muted-foreground)" strokeWidth={2} strokeDasharray="5 5" dot={false} connectNulls isAnimationActive={false} />
          <Line type="linear" dataKey="tread" stroke="var(--chart-2)" strokeWidth={2.5} isAnimationActive={false} dot={{ r: 4, fill: "var(--chart-2)", stroke: "var(--card)", strokeWidth: 2 }} />
        </LineChart>
      </ResponsiveContainer>
    </div>
  );
}
