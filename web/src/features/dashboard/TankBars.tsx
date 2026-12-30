import { num } from "@/lib/format";

const WIDTH = 120, HEIGHT = 46, STEP = 12;

/** The last tanks as small bars, the newest one darkest, with the average as a dashed line. */
export function TankBars({ tanks, average, unit }: { tanks: number[]; average: number | null; unit: string }) {
  // One bar says nothing that the figure beside it doesn't.
  if (tanks.length < 2) return null;
  const all = average == null ? tanks : [...tanks, average];
  const top = Math.max(...all);
  // From below the lowest rather than from zero, so that the differences show. They are for shape; the figures are beside them.
  const floor = Math.min(...all) * 0.75;
  const height = (x: number) => 4 + ((x - floor) / (top - floor)) * (HEIGHT - 6);
  const start = WIDTH - tanks.length * STEP;
  return (
    <svg viewBox={`0 0 ${WIDTH} ${HEIGHT}`} className="w-20 shrink-0 md:w-30" role="img"
      aria-label={`Last ${tanks.length} tanks in ${unit}: ${tanks.map((x) => num(x, 1)).join(", ")}`}>
      {tanks.map((x, i) => (
        <rect key={i} x={start + i * STEP + 1} width={STEP - 2.5} y={HEIGHT - height(x)} height={height(x)} rx="1.5"
          fill={i === tanks.length - 1 ? "var(--chart-1)" : "var(--chart-3)"} />
      ))}
      {average != null && <path d={`M${start} ${HEIGHT - height(average)}H${WIDTH}`} stroke="var(--foreground)" strokeWidth="1.2" strokeDasharray="3 3" />}
    </svg>
  );
}
