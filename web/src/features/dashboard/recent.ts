/**
 * The vehicles used last, by their newest entry. Those without entries come
 * after the others, and ties keep the garage's order. The result is in the
 * garage's order too, so two vehicles don't trade places with every fill-up.
 */
export function mostRecent<V extends { id: number }>(
  vehicles: readonly V[], stats: readonly { vehicle_id: number; last_entry_at: number | null }[], count: number,
): V[] {
  const last = new Map(stats.map((s) => [s.vehicle_id, s.last_entry_at ?? -Infinity]));
  const at = (v: V) => last.get(v.id) ?? -Infinity;
  // Compared, not subtracted: -Infinity minus itself is not a number.
  const newestFirst = [...vehicles].sort((a, b) => (at(a) === at(b) ? 0 : at(a) > at(b) ? -1 : 1));
  const chosen = new Set(newestFirst.slice(0, count));
  return vehicles.filter((v) => chosen.has(v));
}
