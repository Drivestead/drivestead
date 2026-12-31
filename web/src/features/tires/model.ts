import type { LoggedBy } from "@/lib/types";

export const ROAD = ["front_left", "front_right", "rear_left", "rear_right"] as const;
export type Road = (typeof ROAD)[number];
export type Position = Road | "spare";
export const POSITION: Record<Position, string> = {
  front_left: "Front left", front_right: "Front right", rear_left: "Rear left", rear_right: "Rear right", spare: "Spare",
};
export const KINDS = { all_season: "All-season", summer: "Summer", winter: "Winter", all_terrain: "All-terrain", other: "Other" } as const;
export type Kind = keyof typeof KINDS;

/** Depths are in thousandths of a millimeter, as stored. */
export interface Tread { date: string; odometer: number; depth_um: number; inner_um: number | null; center_um: number | null; outer_um: number | null }
export interface Tire {
  id: number; set_id: number; brand: string; model: string | null; size: string; date_code: string | null; directional: boolean;
  new_depth_um: number | null; replace_at_um: number; age_check_years: number; wheel_id: number | null;
  bought_service_id: number | null; price_cents: number | null; cost_cents: number | null; retired_on: string | null;
  position: Position | null; last_position: Position | null; distance: number;
  first_on: string | null; first_odometer: number | null; off_on: string | null; readings: number; tread: Tread | null;
}
export interface TireSet extends LoggedBy {
  id: number; name: string; kind: Kind | null; stored_at: string | null; notes: string | null; state: "on" | "stored" | "retired"; tires: Tire[];
}
export interface Wheel extends LoggedBy {
  id: number; brand: string | null; model: string | null; diameter_hundredths: number | null; width_hundredths: number | null;
  offset_mm: number | null; bolt_pattern: string | null; finish: string | null;
  upgrade_id: number | null; upgrade_name: string | null; photo_id: number | null;
}
export type GroupKey = "all" | "front" | "rear" | Position;
export interface TireGroup {
  key: GroupKey; tire_ids: number[]; lead_id: number; points: { distance: number; depth_um: number }[];
  replace_distance: number | null; distance_left: number | null; due_odometer: number | null; due_date: string | null;
  check_on: string | null; first: "wear" | "age" | "";
}
export interface TireEvent {
  kind: "fitted" | "rotated" | "swapped" | "replaced" | "removed" | "measured" | "rotation_open";
  date: string; odometer: number | null; detail: string; service_id: number | null; cost_cents: number | null; lowest_um: number | null;
  can_undo: boolean; can_delete: boolean; can_fill: boolean;
}
export interface Tires {
  odometer: number; odometer_unit: "mi" | "km"; per_day: number | null;
  sets: TireSet[]; wheels: Wheel[]; groups: TireGroup[]; events: TireEvent[];
  last_change_date: string | null; last_change_odometer: number | null;
}

/**
 * How tread is shown: 32nds of an inch for a car in miles, millimeters for
 * one in kilometers.
 */
export interface TreadUnit { um: number; step: number; max: number; places: number; suffix: string; words: string }
export const treadUnit = (odometerUnit: string): TreadUnit => odometerUnit === "km"
  ? { um: 1000, step: 0.5, max: 20, places: 1, suffix: " mm", words: "millimeters" }
  : { um: 793.75, step: 1, max: 32, places: 0, suffix: '/32"', words: "32nds of an inch" };
/** Rounded to what a gauge reads, so that a value goes in and comes out the same. */
export const fromUm = (um: number, u: TreadUnit) => Math.round((um / u.um) * 10) / 10;
export const toUm = (n: number, u: TreadUnit) => Math.round(n * u.um);
/** What happened, in the tire history and the timeline. */
export const CHANGED: Record<TireEvent["kind"], string> = {
  fitted: "Put on", rotated: "Rotated", swapped: "Swapped sets", replaced: "Replaced", removed: "Taken off", measured: "Tread measured", rotation_open: "Rotated",
};
export const treadText = (um: number, u: TreadUnit) => `${fromUm(um, u)}${u.suffix}`;

export const tireName = (t: Pick<Tire, "brand" | "model">) => [t.brand, t.model].filter(Boolean).join(" ");
export const wheelName = (w: Pick<Wheel, "brand" | "model">) => [w.brand, w.model].filter(Boolean).join(" ");
const inch = (h: number | null) => (h == null ? "" : String(h / 100));
export const wheelSize = (w: Pick<Wheel, "diameter_hundredths" | "width_hundredths" | "offset_mm">) =>
  [[inch(w.diameter_hundredths), inch(w.width_hundredths)].filter(Boolean).join(" x "), w.offset_mm != null && `${w.offset_mm > 0 ? "+" : ""}${w.offset_mm}`].filter(Boolean).join(" ");

/** "19 x 9.5" as hundredths of an inch; a diameter alone is fine. Undefined when it can't be read. */
export function parseWheelSize(s: string): { diameter: number | null; width: number | null } | undefined {
  const t = s.trim();
  if (!t) return { diameter: null, width: null };
  const m = /^(\d{1,2}(?:[.,]\d{1,2})?)\s*(?:"|in)?\s*(?:[x×]\s*(\d{1,2}(?:[.,]\d{1,2})?)\s*(?:"|in)?)?$/i.exec(t);
  if (!m) return undefined;
  const n = (x?: string) => (x ? Math.round(Number(x.replace(",", ".")) * 100) : null);
  return { diameter: n(m[1]), width: n(m[2]) };
}
/** Offsets as people write them: 45, +45, ET45, -10 mm. */
export function parseOffset(s: string): number | null | undefined {
  const t = s.trim();
  if (!t) return null;
  const m = /^(?:et\s*)?([+-]?\d{1,3})\s*(?:mm)?$/i.exec(t.replace("−", "-"));
  return m ? Number(m[1]) : undefined;
}
/** The rim diameter in a size such as 245/40R19 or 33x12.50R15LT. */
export const rimOf = (size: string) => {
  const m = /(?:R|ZR|-|D|B)\s?(\d{2}(?:\.5)?)(?:\s?(?:LT|C|XL))?\b/i.exec(size);
  return m ? Number(m[1]) : null;
};

export const allTires = (t: Tires) => t.sets.flatMap((s) => s.tires);
export const mounted = (t: Tires) => new Map(allTires(t).flatMap((x) => (x.position ? [[x.position, x] as const] : [])));
/** The tires of a set that are in one state; a set can have some on the car and some worn out. */
export const parts = (s: TireSet) => ({
  on: s.tires.filter((t) => t.position),
  stored: s.tires.filter((t) => !t.position && !t.retired_on),
  retired: s.tires.filter((t) => !t.position && t.retired_on),
});

const same = (a: Tire | undefined, b: Tire | undefined, ...keys: (keyof Tire)[]) => !!a && !!b && keys.every((k) => a[k] === b[k]);
const ALIKE = ["brand", "model", "size", "date_code", "directional", "new_depth_um", "replace_at_um", "age_check_years", "wheel_id", "bought_service_id", "price_cents", "retired_on"] as const;
/** Tires that can be edited as one, in the order given. */
export function alike(tires: Tire[]): Tire[][] {
  const out: Tire[][] = [];
  for (const t of tires) {
    const g = out.find((x) => same(x[0], t, ...ALIKE) && !!x[0].position === !!t.position);
    if (g) g.push(t); else out.push([t]);
  }
  return out;
}
/** Where some tires are, or were: "Both front", "Rear left and spare". */
export function places(ps: (Position | null)[]): string {
  const has = (p: Position) => ps.includes(p);
  if (ROAD.every(has)) return has("spare") ? "All four and the spare" : "All four";
  const out: string[] = [];
  for (const [axle, l, r] of [["front", "front_left", "front_right"], ["rear", "rear_left", "rear_right"]] as const) {
    if (has(l) && has(r)) out.push(`both ${axle}`);
    else if (has(l)) out.push(`${axle} left`);
    else if (has(r)) out.push(`${axle} right`);
  }
  if (has("spare")) out.push("spare");
  const s = out.join(" and ");
  return s.charAt(0).toUpperCase() + s.slice(1);
}
export const GROUP: Record<GroupKey, string> = { all: "All four", front: "Front pair", rear: "Rear pair", ...POSITION };

export type Pattern = "straight" | "forward" | "rearward" | "x" | "side";
export const PATTERNS: Record<Pattern, { name: string; hint: string; to: Record<Road, Road> }> = {
  straight: { name: "Front to back", hint: "Same side", to: { front_left: "rear_left", front_right: "rear_right", rear_left: "front_left", rear_right: "front_right" } },
  forward: { name: "Forward cross", hint: "Rears cross", to: { front_left: "rear_left", front_right: "rear_right", rear_left: "front_right", rear_right: "front_left" } },
  rearward: { name: "Rearward cross", hint: "Fronts cross", to: { front_left: "rear_right", front_right: "rear_left", rear_left: "front_left", rear_right: "front_right" } },
  x: { name: "X pattern", hint: "All cross", to: { front_left: "rear_right", front_right: "rear_left", rear_left: "front_right", rear_right: "front_left" } },
  side: { name: "Side to side", hint: "Same axle", to: { front_left: "front_right", front_right: "front_left", rear_left: "rear_right", rear_right: "rear_left" } },
};

/** The patterns that suit the tires on the car, and why not all of them do. */
export function patternsFor(on: Map<Position, Tire>, wheels: Wheel[] = []): { patterns: Pattern[]; why: string } {
  const four = ROAD.map((p) => on.get(p));
  if (four.some((t) => !t)) return { patterns: [], why: "Set the positions by hand, since not all four places have a tire." };
  const [fl, fr, rl, rr] = four as Tire[];
  const rim = (t: Tire) => { const w = wheels.find((x) => x.id === t.wheel_id); return w ? wheelSize(w) : ""; };
  const staggered = fl.size !== rl.size || fr.size !== rr.size || (!!rim(fl) && !!rim(rl) && rim(fl) !== rim(rl));
  const directional = [fl, fr, rl, rr].some((t) => t.directional);
  if (staggered && directional) return { patterns: [], why: "Front and rear differ and the tires only roll one way, so they can't be rotated without taking them off their wheels." };
  if (staggered) return { patterns: ["side"], why: "Front and rear differ, so these can only change sides." };
  if (directional) return { patterns: ["straight"], why: "These tires only roll one way, so they stay on their side." };
  return { patterns: ["straight", "forward", "rearward", "x"], why: "" };
}

export type Layout = Partial<Record<Position, number>>;
export const layoutOf = (on: Map<Position, Tire>): Layout => Object.fromEntries([...on].map(([p, t]) => [p, t.id]));
export const rotated = (now: Layout, p: Pattern): Layout => ({
  ...now, ...Object.fromEntries(ROAD.map((from) => [PATTERNS[p].to[from], now[from]])),
});

/** What to know about a layout set by hand. It can still be saved. */
export function warnings(layout: Layout, tires: Tire[]): string[] {
  const at = (p: Position) => tires.find((t) => t.id === layout[p]);
  const out: string[] = [];
  for (const [axle, l, r] of [["front", "front_left", "front_right"], ["rear", "rear_left", "rear_right"]] as const) {
    const a = at(l), b = at(r);
    if (a && b && a.size !== b.size) out.push(`The two ${axle} tires would be different sizes.`);
  }
  const left = (p?: Position | null) => (p?.endsWith("left") ? true : p?.endsWith("right") ? false : null);
  if (ROAD.some((p) => { const t = at(p), was = t?.position ?? t?.last_position; return t?.directional && left(was) !== null && left(was) !== left(p); }))
    out.push("A tire that only rolls one way would change sides.");
  return out;
}

/** Puts stored tires where they were last, and new ones in the order they were entered. */
export function fitLayout(tires: Tire[]): Layout {
  const out: Layout = {};
  const rest: Tire[] = [];
  for (const t of tires) {
    if (t.last_position && !out[t.last_position]) out[t.last_position] = t.id; else rest.push(t);
  }
  for (const p of ROAD) if (!out[p] && rest.length) out[p] = rest.shift()!.id;
  return out;
}

/** The deepest tread minus the shallowest across one tire, when it is worth a look: 2/32" (1.6 mm). */
export function uneven(tires: Iterable<Tire>): { tire: Tire; edge: string; byUm: number } | null {
  for (const tire of tires) {
    const r = tire.tread;
    if (!r || r.inner_um == null || r.center_um == null || r.outer_um == null) continue;
    const d = [r.inner_um, r.center_um, r.outer_um], low = Math.min(...d), byUm = Math.max(...d) - low;
    if (byUm >= 1580) return { tire, edge: ["inside edge", "center", "outside edge"][d.indexOf(low)], byUm };
  }
  return null;
}

const DAY = 864e5;
export const made = (code: string) => new Date(Date.UTC(2000 + Number(code.slice(2)), 0, 1) + (Number(code.slice(0, 2)) - 1) * 7 * DAY);
export const monthYear = (d: Date | string) => new Date(d).toLocaleDateString("en-US", { month: "short", year: "numeric", timeZone: "UTC" });
export function ageText(code: string, now = new Date()) {
  const m = Math.max(0, Math.floor((now.getTime() - made(code).getTime()) / DAY / 30.44));
  return m < 12 ? `${m} mo` : `${Math.floor(m / 12)} yr ${m % 12} mo`;
}
export const oldest = (tires: Tire[]) => tires.map((t) => t.date_code).filter((c): c is string => !!c).sort((a, b) => made(a).getTime() - made(b).getTime())[0];

/** The day a group needs something, for putting the first one on top. */
export const whenOf = (g: TireGroup) => (g.first === "wear" ? g.due_date ?? (g.distance_left != null && g.distance_left <= 0 ? "0" : "8888") : g.first === "age" ? g.check_on! : "9999");
export const byNeed = (gs: TireGroup[]) => [...gs].sort((a, b) => whenOf(a).localeCompare(whenOf(b)));
/** One figure, or a range when the tires differ. */
export function range(ns: number[], text: (n: number) => string) {
  const lo = Math.min(...ns), hi = Math.max(...ns);
  return lo === hi ? text(lo) : `${text(lo)} to ${text(hi)}`;
}
export function sumCost(tires: Tire[]): number | null {
  return tires.length && tires.every((t) => t.cost_cents != null) ? tires.reduce((a, t) => a + t.cost_cents!, 0) : null;
}
