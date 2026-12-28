/**
 * The axis for a chart of averages. When they are nearly the same, it covers
 * whole numbers around them, so a tiny difference isn't drawn as a big one.
 */
export function economyAxis(values: number[]): { domain: [number, number] | ["auto", "auto"]; ticks?: number[] } {
  const lo = Math.min(...values), hi = Math.max(...values);
  if (hi - lo >= 1) return { domain: ["auto", "auto"] };
  const from = Math.max(0, Math.floor(lo) - 1), to = Math.ceil(hi) + 1;
  return { domain: [from, to], ticks: Array.from({ length: to - from + 1 }, (_, i) => from + i) };
}
