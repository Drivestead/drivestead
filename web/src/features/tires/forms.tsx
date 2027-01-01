import { FormActions } from "@/components/ui/form-actions";
import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ArrowDownUp, Minus, Plus, Trash2 } from "lucide-react";
import { ApiError, del, post, put } from "@/lib/api";
import { centsToInput, civilDate, distanceLabel, money, num, todayISO } from "@/lib/format";
import { numberReader, type Errors } from "@/lib/numbers";
import { dataKeys, useService, useUpgrades } from "@/lib/queries";
import type { ServiceRecord } from "@/lib/types";
import { cn } from "@/lib/utils";
import { useUser } from "@/features/auth/auth";
import { Button } from "@/components/ui/button";
import { useConfirm } from "@/components/ui/dialog";
import { Checkbox, Input, Select, Textarea } from "@/components/ui/input";
import { ErrorBox, Field } from "@/components/ui/misc";
import { CarDiagram } from "./CarDiagram";
import {
  KINDS, PATTERNS, POSITION, ROAD, alike, allTires, fitLayout, fromUm, layoutOf, mounted, parseOffset, parseWheelSize, parts, patternsFor, places, rimOf, rotated,
  toUm, treadUnit, warnings, wheelName, wheelSize,
  type Kind, type Layout, type Pattern, type Position, type Road, type Tire, type TireEvent, type TireSet, type Tires, type TreadUnit, type Wheel,
} from "./model";

export type FormProps = { vehicleId: number; t: Tires; done: () => void };

/** Sends a change, refreshes what it touches and collects what the server says about each field. */
export function useSave(done: () => void) {
  const qc = useQueryClient();
  const [errs, setErrs] = React.useState<Errors>({});
  const [failed, setFailed] = React.useState<string | null>(null);
  const [busy, setBusy] = React.useState(false);
  const run = async (found: Errors, send: () => Promise<unknown>) => {
    setErrs(found); setFailed(null);
    if (Object.keys(found).length) { setFailed(summary(found)); return; }
    setBusy(true);
    try {
      await send();
      dataKeys.forEach((k) => void qc.invalidateQueries({ queryKey: [k] }));
      void qc.invalidateQueries({ queryKey: ["service-types"] });
      done();
    } catch (e) {
      const fields = e instanceof ApiError ? e.fields : {};
      setErrs(fields);
      setFailed(Object.keys(fields).length ? summary(fields) : e instanceof Error ? e.message : "Something went wrong");
    } finally {
      setBusy(false);
    }
  };
  return { run, errs, failed, busy };
}
const LABELS: Record<string, string> = {
  brand: "Brand", model: "Model", size: "Size", date_code: "Date code", new_depth: "New tread", replace_at: "Replace at", age_check_years: "Check age after",
  price_cents: "Price", odometer: "Odometer", date: "Date", cost_cents: "Cost", shop_name: "Shop", wheel_brand: "Wheels", wheel_size: "Wheel size",
  wheel_offset: "Wheel offset", name: "Name", positions: "Positions", tires: "Tires", depth: "Tread", service: "Service", upgrade_id: "Upgrade", wheel_id: "Wheels",
};
/** These have no field to show their message at. */
const ELSEWHERE = new Set(["positions", "position", "tires", "set_id", "depth", "kind", "off", "wheel_id", "upgrade_id", "new_wheels"]);
const summary = (e: Errors) => {
  const [there, here] = [Object.keys(e).filter((k) => !ELSEWHERE.has(k)), Object.keys(e).filter((k) => ELSEWHERE.has(k))];
  return [there.length > 0 && `Not saved yet. Check: ${there.map((k) => LABELS[k] ?? k).join(", ")}`, ...here.map((k) => `${LABELS[k] ?? k}: ${e[k]}`)].filter(Boolean).join(". ");
};

function useWhen(t: Tires) {
  const [date, setDate] = React.useState(todayISO());
  const [odo, setOdo] = React.useState(t.odometer ? num(t.odometer) : "");
  /** Reads both; notes what is missing. */
  const read = (errors: Errors) => {
    const odometer = numberReader(errors).get("odometer", odo, "whole");
    if (odometer === null && !errors.odometer) errors.odometer = "Enter the odometer reading";
    if (!date) errors.date = "Enter the date";
    return { date, odometer };
  };
  return { date, setDate, odo, setOdo, read };
}
function When({ w, errs, t }: { w: ReturnType<typeof useWhen>; errs: Errors; t: Tires }) {
  return (
    <div className="grid grid-cols-2 gap-3">
      <Field label="Date" htmlFor="t_date" error={errs.date}><Input id="t_date" type="date" value={w.date} onChange={(e) => w.setDate(e.target.value)} /></Field>
      <Field label={`Odometer (${distanceLabel(t.odometer_unit)})`} htmlFor="t_odo" error={errs.odometer}><Input id="t_odo" inputMode="numeric" value={w.odo} onChange={(e) => w.setOdo(e.target.value)} /></Field>
    </div>
  );
}

const picked = "border-foreground bg-secondary ring-1 ring-foreground";
const choice = "rounded-md border border-input has-focus-visible:ring-2 has-focus-visible:ring-ring";
const radio = "size-5 shrink-0 accent-[var(--primary)]";

// --- tread ---

function Stepper({ label, value, onChange, u }: { label: string; value: number; onChange: (v: number) => void; u: TreadUnit }) {
  const [text, setText] = React.useState(String(value));
  React.useEffect(() => setText((s) => (Number(s.replace(",", ".")) === value ? s : String(value))), [value]);
  const clamp = (n: number) => Math.min(u.max, Math.max(0, Math.round(n * 10) / 10));
  return (
    <div className="flex items-center overflow-hidden rounded-md border border-input has-focus-visible:ring-2 has-focus-visible:ring-ring" role="group" aria-label={label}>
      <button type="button" data-changes aria-label={`${label}: less`} className="grid h-11 w-9 min-w-[24px] shrink-[99] place-items-center hover:bg-accent" onClick={() => onChange(clamp(value - u.step))}><Minus className="size-4" /></button>
      <input aria-label={label} inputMode="decimal" className="h-11 w-10 min-w-0 bg-transparent text-center text-[min(1.25rem,7vw)] font-semibold tabular-nums outline-none" value={text}
        onChange={(e) => { setText(e.target.value); const n = Number(e.target.value.replace(",", ".")); if (e.target.value.trim() && Number.isFinite(n)) onChange(clamp(n)); }}
        onBlur={() => setText(String(value))} />
      <button type="button" data-changes aria-label={`${label}: more`} className="grid h-11 w-9 min-w-[24px] shrink-[99] place-items-center hover:bg-accent" onClick={() => onChange(clamp(value + u.step))}><Plus className="size-4" /></button>
    </div>
  );
}

/** One figure per tire, starting from the last reading so that a few taps are enough. */
export function TreadForm({ vehicleId, t, done }: FormProps) {
  const u = treadUnit(t.odometer_unit);
  const w = useWhen(t);
  const { run, errs, failed, busy } = useSave(done);
  const on = mounted(t);
  const places = [...ROAD, "spare" as const].filter((p) => on.has(p));
  const [three, setThree] = React.useState(false);
  const [d, setD] = React.useState<Partial<Record<Position, number[]>>>(() => Object.fromEntries(places.map((p) => {
    const x = on.get(p)!, r = x.tread;
    const one = fromUm(r?.depth_um ?? x.new_depth_um ?? 10 * 793.75, u);
    return [p, r?.inner_um != null ? [r.inner_um, r.center_um!, r.outer_um!].map((n) => fromUm(n, u)) : [one, one, one]];
  })));
  const put3 = (p: Position, i: number, v: number) => setD({ ...d, [p]: three ? d[p]!.map((x, n) => (n === i ? v : x)) : [v, v, v] });
  const dates = [...on.values()].map((x) => x.tread?.date).filter((x): x is string => !!x).sort();
  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const found: Errors = {};
    const at = w.read(found);
    void run(found, () => post(`api/vehicles/${vehicleId}/tread`, {
      ...at, tires: places.map((p) => {
        const [inner_um, center_um, outer_um] = d[p]!.map((n) => toUm(n, u));
        return three ? { tire_id: on.get(p)!.id, inner_um, center_um, outer_um } : { tire_id: on.get(p)!.id, depth_um: Math.min(inner_um, center_um, outer_um) };
      }),
    }));
  };
  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      <p className="text-sm text-muted-foreground">{dates.length ? `Starts from the last reading, ${civilDate(dates[dates.length - 1])}. ` : ""}Tread is in {u.words}.</p>
      {three ? (
        <div className="grid gap-3 sm:grid-cols-2">
          {places.map((p) => (
            <fieldset key={p} className="grid gap-1.5 rounded-md border p-2.5">
              <legend className="px-1 text-sm font-medium">{POSITION[p]}</legend>
              <div className="grid grid-cols-3 gap-2">
                {["Inner", "Center", "Outer"].map((n, i) => (
                  <label key={n} className="grid gap-1 text-sm text-muted-foreground">{n}
                    <DepthInput label={`${POSITION[p]}, ${n.toLowerCase()}`} value={d[p]![i]} onChange={(v) => put3(p, i, v)} max={u.max} />
                  </label>
                ))}
              </div>
            </fieldset>
          ))}
        </div>
      ) : (
        <>
          <CarDiagram className="-mx-1" side={(p) => on.has(p) && (
            <div className="grid gap-1">
              <span className="text-sm font-medium">{POSITION[p]}</span>
              <Stepper label={POSITION[p]} value={Math.min(...d[p]!)} onChange={(v) => put3(p, 0, v)} u={u} />
            </div>
          )} />
          {on.has("spare") && <div className="flex items-center justify-center gap-3"><span className="text-sm font-medium">Spare</span><Stepper label="Spare" value={Math.min(...d.spare!)} onChange={(v) => put3("spare", 0, v)} u={u} /></div>}
        </>
      )}
      <Checkbox className="min-h-11" label="Measure inner, center and outer" checked={three} onChange={(e) => setThree(e.target.checked)} />
      <When w={w} errs={errs} t={t} />
      <FormActions>
        <ErrorBox error={failed} />
        <Button type="submit" disabled={busy}>Save tread</Button>
      </FormActions>
    </form>
  );
}
function DepthInput({ label, value, onChange, max }: { label: string; value: number; onChange: (n: number) => void; max: number }) {
  const [text, setText] = React.useState(String(value));
  return (
    <Input inputMode="decimal" className="text-center text-lg font-semibold text-foreground md:text-lg" aria-label={label} value={text} onBlur={() => setText(String(value))}
      onChange={(e) => { setText(e.target.value); const n = Number(e.target.value.replace(",", ".")); if (e.target.value.trim() && Number.isFinite(n)) onChange(Math.min(max, Math.max(0, n))); }} />
  );
}

// --- where the tires go ---

function PatternPicture({ id }: { id: Pattern }) {
  const at: Record<Road, [number, number]> = { front_left: [14, 20], front_right: [46, 20], rear_left: [14, 44], rear_right: [46, 44] };
  return (
    <svg viewBox="0 0 60 64" className="mx-auto h-16" aria-hidden>
      {[[9, 3], [41, 3], [9, 47], [41, 47]].map(([x, y]) => <rect key={`${x}${y}`} x={x} y={y} width="10" height="14" rx="2.5" className="fill-current" />)}
      <g fill="none" strokeWidth="2" strokeLinecap="round">
        {id === "side" ? [10, 54].map((y) => <path key={y} d={`M22 ${y}H38`} stroke="var(--chart-2)" />)
          : ROAD.map((from) => {
            const [x, y] = at[from], [a, b] = at[PATTERNS[id].to[from]], off = from.startsWith("front") ? -2 : 2;
            return <path key={from} d={`M${x + off} ${y}L${a + off} ${b}`} stroke={off < 0 ? "var(--chart-2)" : "var(--chart-4)"} />;
          })}
      </g>
    </svg>
  );
}

/** Says which tire is in each place. `label` names a tire. */
function LayoutEditor({ layout, set, tires, label }: { layout: Layout; set: (l: Layout) => void; tires: Tire[]; label: (t: Tire) => string }) {
  // Choosing a tire that is somewhere else trades the two places.
  const choose = (p: Position, id: number | undefined) => {
    const from = (Object.keys(layout) as Position[]).find((q) => layout[q] === id && q !== p);
    const next: Layout = { ...layout, [p]: id };
    if (id && from) next[from] = layout[p];
    set(Object.fromEntries(Object.entries(next).filter(([, v]) => v)) as Layout);
  };
  const select = (p: Position) => (
    <Select aria-label={`${POSITION[p]} tire`} className="w-full" value={layout[p] ?? ""} onChange={(e) => choose(p, e.target.value ? Number(e.target.value) : undefined)}>
      <option value="">No tire</option>
      {tires.map((x) => <option key={x.id} value={x.id}>{label(x)}</option>)}
    </Select>
  );
  const notes = warnings(layout, tires);
  return (
    <div className="grid gap-3">
      <div className="grid grid-cols-2 gap-3">
        {([...ROAD, "spare"] as Position[]).map((p) => <div key={p} className={cn("grid gap-1", p === "spare" && "col-span-full")}><span className="text-sm font-medium">{POSITION[p]}</span>{select(p)}</div>)}
      </div>
      {notes.map((n) => <p key={n} role="status" className="rounded-md bg-muted p-2.5 text-sm">{n} You can still save it.</p>)}
    </div>
  );
}

// --- money ---

type Pay = { mode: "existing" | "new" | "none"; id?: number; cost: string; by: "diy" | "shop"; shop: string; complete: boolean };
const paid = (p: Pay, errors: Errors) => p.mode === "existing" ? { mode: "existing", id: p.id }
  : p.mode === "none" ? { mode: "none" }
  : { mode: "new", cost_cents: numberReader(errors).cents("cost_cents", p.cost) ?? 0, performed_by: p.by, shop_name: p.shop || null, complete_reminders: p.complete };

/** Service records a purchase of tires may have been logged as, newest first. Those already linked are left out. */
function useBought(vehicleId: number, t: Tires, keep?: number | null): ServiceRecord[] {
  const service = useService(vehicleId);
  const linked = new Set(allTires(t).map((x) => x.bought_service_id));
  return (service.data ?? []).filter((r) => r.id === keep || (/tire|wheel/i.test(r.type_name) && !/rotat/i.test(r.type_name) && !linked.has(r.id)));
}
const recordLabel = (r: ServiceRecord, currency: string) => `${r.type_name}, ${civilDate(r.service_date)}${r.shop_name ? `, ${r.shop_name}` : ""}, ${money(r.cost_cents, currency)}`;

function NewCost({ p, set, errs }: { p: Pay; set: (p: Pay) => void; errs: Errors }) {
  return (
    <div className="grid grid-cols-2 gap-3">
      <Field label="Done by" htmlFor="t_by"><Select id="t_by" value={p.by} onChange={(e) => set({ ...p, by: e.target.value as Pay["by"] })}><option value="diy">Me (DIY)</option><option value="shop">Shop</option></Select></Field>
      <Field label="Total cost" htmlFor="t_cost" error={errs.cost_cents}><Input id="t_cost" inputMode="decimal" placeholder="0.00" value={p.cost} onChange={(e) => set({ ...p, cost: e.target.value })} /></Field>
      {p.by === "shop" && <Field className="col-span-full" label="Shop (optional)" htmlFor="t_shop"><Input id="t_shop" maxLength={120} value={p.shop} onChange={(e) => set({ ...p, shop: e.target.value })} /></Field>}
    </div>
  );
}

function CostFields({ p, set, errs, services, onPick }: { p: Pay; set: (p: Pay) => void; errs: Errors; services: ServiceRecord[]; onPick: (r?: ServiceRecord) => void }) {
  const { currency } = useUser();
  const pick = (id?: number) => { set({ ...p, mode: "existing", id }); onPick(services.find((s) => s.id === id)); };
  const option = (mode: Pay["mode"], label: string, hint?: string) => (
    <label className="flex min-h-11 items-center gap-3 text-sm">
      <input type="radio" name="t_buy" className={radio} checked={p.mode === mode} onChange={() => (mode === "existing" ? pick(p.id ?? services[0]?.id) : set({ ...p, mode }))} />
      <span>{label}{hint && <span className="block text-muted-foreground">{hint}</span>}</span>
    </label>
  );
  return (
    <fieldset className="grid gap-1 rounded-md border p-3 pt-1">
      <legend className="px-1 text-sm font-medium">What they cost</legend>
      {services.length > 0 && option("existing", "I already logged it as a service", "Uses that date, odometer and cost.")}
      {p.mode === "existing" && <Select aria-label="Service" value={p.id} onChange={(e) => pick(Number(e.target.value))}>{services.map((s) => <option key={s.id} value={s.id}>{recordLabel(s, currency)}</option>)}</Select>}
      {option("new", "Log it now", "Adds one Tire replacement on the Service tab.")}
      {p.mode === "new" && <NewCost p={p} set={set} errs={errs} />}
      {option("none", "Leave the cost out")}
      {errs.service && <p role="alert" className="text-xs font-medium text-destructive">{errs.service}</p>}
    </fieldset>
  );
}

// --- wheels ---

type WheelText = { brand: string; model: string; finish: string; bolt: string; size: string; offset: string; rear: string; rearOffset: string; upgrade?: number };
const NO_WHEEL: WheelText = { brand: "", model: "", finish: "", bolt: "", size: "", offset: "", rear: "", rearOffset: "" };
type WheelPick = { mode: "none" | "saved" | "new"; front?: number; rear?: number; text: WheelText };
const wheelStart = (t?: Tire): WheelPick => ({ mode: t?.wheel_id ? "saved" : "none", front: t?.wheel_id ?? undefined, rear: t?.wheel_id ?? undefined, text: NO_WHEEL });
const wheelLabel = (w: Wheel) => [wheelName(w), wheelSize(w)].filter(Boolean).join(", ");

function wheelBody(x: WheelText, rear: boolean, errors: Errors) {
  const size = parseWheelSize(rear ? x.rear : x.size), offset = parseOffset(rear ? x.rearOffset : x.offset);
  if (size === undefined) errors.wheel_size = "Write it like 19 x 9";
  if (offset === undefined) errors.wheel_offset = "Enter a number such as 45 or -10";
  if (!x.brand.trim() && !x.model.trim()) errors.wheel_brand = "Enter a brand or a model";
  return { brand: x.brand || null, model: x.model || null, finish: x.finish || null, bolt_pattern: x.bolt || null, diameter_hundredths: size?.diameter ?? null, width_hundredths: size?.width ?? null, offset_mm: offset ?? null, upgrade_id: x.upgrade ?? null };
}
/** What each axle's tires say about their wheels, and the wheels to add first. */
function wheelsOf(p: WheelPick, split: boolean, base: number, errors: Errors) {
  if (p.mode === "none") return { add: [], front: { wheel_id: null }, rear: { wheel_id: null } };
  if (p.mode === "saved") return { add: [], front: { wheel_id: p.front ?? null }, rear: { wheel_id: (split ? p.rear : p.front) ?? null } };
  const front = wheelBody(p.text, false, errors);
  if (!split || (!p.text.rear.trim() && !p.text.rearOffset.trim())) return { add: [front], front: { new_wheel: base }, rear: { new_wheel: base } };
  return { add: [front, wheelBody(p.text, true, errors)], front: { new_wheel: base }, rear: { new_wheel: base + 1 } };
}

function WheelText({ x, set, split, errs, id }: { x: WheelText; set: (x: WheelText) => void; split: boolean; errs: Errors; id: string }) {
  const bind = (k: Exclude<keyof WheelText, "upgrade">) => ({ id: `${id}_${k}`, value: x[k], maxLength: 60, onChange: (e: React.ChangeEvent<HTMLInputElement>) => set({ ...x, [k]: e.target.value }) });
  return (
    <div className="grid grid-cols-2 gap-3">
      <Field label="Wheel brand" htmlFor={`${id}_brand`} error={errs.wheel_brand}><Input {...bind("brand")} /></Field>
      <Field label="Wheel model" htmlFor={`${id}_model`}><Input {...bind("model")} /></Field>
      <Field label={split ? "Front size (in)" : "Size (in)"} htmlFor={`${id}_size`} error={errs.wheel_size}><Input placeholder="19 x 9" {...bind("size")} /></Field>
      <Field label={split ? "Front offset (mm)" : "Offset (mm)"} htmlFor={`${id}_offset`} error={errs.wheel_offset}><Input placeholder="+45" {...bind("offset")} /></Field>
      {split && <Field label="Rear size (in)" htmlFor={`${id}_rear`}><Input placeholder="If different" {...bind("rear")} /></Field>}
      {split && <Field label="Rear offset (mm)" htmlFor={`${id}_rearOffset`}><Input {...bind("rearOffset")} /></Field>}
      <Field label="Finish" htmlFor={`${id}_finish`}><Input {...bind("finish")} /></Field>
      <Field label="Bolt pattern" htmlFor={`${id}_bolt`}><Input placeholder="5 x 114.3" {...bind("bolt")} /></Field>
    </div>
  );
}

function WheelFields({ vehicleId, t, p, set, split, errs, sizes, id }: { vehicleId: number; t: Tires; p: WheelPick; set: (p: WheelPick) => void; split: boolean; errs: Errors; sizes: string[]; id: string }) {
  const upgrades = useUpgrades(vehicleId);
  const taken = new Set(t.wheels.map((w) => w.upgrade_id));
  const ups = (upgrades.data?.upgrades ?? []).filter((u) => !taken.has(u.id) && /wheel|rim/i.test(`${u.category} ${u.name}`));
  const value = p.mode === "saved" ? `w${p.front}` : p.mode === "new" ? (p.text.upgrade ? `u${p.text.upgrade}` : "new") : "none";
  const choose = (v: string) => {
    if (v === "none") set({ ...p, mode: "none" });
    else if (v[0] === "w") set({ ...p, mode: "saved", front: Number(v.slice(1)), rear: split ? p.rear ?? Number(v.slice(1)) : Number(v.slice(1)) });
    else {
      const u = ups.find((x) => `u${x.id}` === v);
      set({ ...p, mode: "new", text: { ...NO_WHEEL, brand: u?.brand ?? "", model: u?.name ?? "", upgrade: u?.id } });
    }
  };
  // 245/40R19 on an 18 inch wheel is a typing mistake somewhere.
  const rim = p.mode === "new" ? parseWheelSize(p.text.size)?.diameter : p.mode === "saved" ? t.wheels.find((w) => w.id === p.front)?.diameter_hundredths : null;
  const off = rim ? sizes.map(rimOf).find((n) => n != null && n * 100 !== rim) : undefined;
  return (
    <fieldset className="grid gap-3 rounded-md border p-3 pt-1">
      <legend className="px-1 text-sm font-medium">Wheels (optional)</legend>
      <Select aria-label="Wheels" value={value} onChange={(e) => choose(e.target.value)}>
        <option value="none">Leave out</option>
        {t.wheels.map((w) => <option key={w.id} value={`w${w.id}`}>{wheelLabel(w)}</option>)}
        {ups.map((u) => <option key={u.id} value={`u${u.id}`}>From your upgrades: {[u.brand, u.name].filter(Boolean).join(" ")}</option>)}
        <option value="new">Enter new wheels</option>
      </Select>
      {p.mode === "saved" && split && (
        <Field label="Rear wheels" htmlFor={`${id}_saved_rear`}>
          <Select id={`${id}_saved_rear`} value={p.rear} onChange={(e) => set({ ...p, rear: Number(e.target.value) })}>{t.wheels.map((w) => <option key={w.id} value={w.id}>{wheelLabel(w)}</option>)}</Select>
        </Field>
      )}
      {p.mode === "new" && <WheelText x={p.text} set={(text) => set({ ...p, text })} split={split} errs={errs} id={id} />}
      {p.mode === "new" && p.text.upgrade && <p className="text-sm text-muted-foreground">Their cost stays with the upgrade and isn't counted again.</p>}
      {off != null && <p role="status" className="rounded-md bg-muted p-2.5 text-sm">The tire is for a {off} inch wheel, and these are {rim! / 100} inch. You can still save it.</p>}
    </fieldset>
  );
}

/** Changes wheels that are saved already. */
export function WheelForm({ vehicleId, t, wheel, done }: FormProps & { wheel: Wheel }) {
  const upgrades = useUpgrades(vehicleId);
  const { run, errs, failed, busy } = useSave(done);
  const confirm = useConfirm();
  const [x, setX] = React.useState<WheelText>({
    ...NO_WHEEL, brand: wheel.brand ?? "", model: wheel.model ?? "", finish: wheel.finish ?? "", bolt: wheel.bolt_pattern ?? "",
    size: wheelSize({ ...wheel, offset_mm: null }), offset: wheel.offset_mm?.toString() ?? "", upgrade: wheel.upgrade_id ?? undefined,
  });
  const used = allTires(t).filter((y) => y.wheel_id === wheel.id).length;
  return (
    <form className="grid gap-4" noValidate onSubmit={(e) => { e.preventDefault(); const found: Errors = {}; const body = wheelBody(x, false, found); void run(found, () => put(`api/wheels/${wheel.id}`, body)); }}>
      <WheelText x={x} set={setX} split={false} errs={errs} id="we" />
      <Field label="Upgrade" htmlFor="we_upgrade" hint="Shows its photo here. The cost stays with the upgrade.">
        <Select id="we_upgrade" value={x.upgrade ?? ""} onChange={(e) => setX({ ...x, upgrade: e.target.value ? Number(e.target.value) : undefined })}>
          <option value="">None</option>
          {(upgrades.data?.upgrades ?? []).map((u) => <option key={u.id} value={u.id}>{u.name}</option>)}
        </Select>
      </Field>
      <FormActions>
        <ErrorBox error={failed} />
        <Button type="submit" disabled={busy}>Save wheels</Button>
      </FormActions>
      <div className="border-t pt-4">
        <Button type="button" variant="destructive" disabled={busy} onClick={() => { if (confirm(`Delete ${wheelName(wheel)}? ${used ? "The tires stay, without wheels. " : ""}${wheel.upgrade_id ? "The upgrade stays. " : ""}This cannot be undone.`)) void run({}, () => del(`api/wheels/${wheel.id}`)); }}><Trash2 /> Delete wheels</Button>
      </div>
    </form>
  );
}

// --- one kind of tire ---

type TireText = { brand: string; model: string; size: string; dot: string; fresh: string; at: string; years: string; directional: boolean; price: string };
const tireText = (u: TreadUnit, t?: Tire): TireText => ({
  brand: t?.brand ?? "", model: t?.model ?? "", size: t?.size ?? "", dot: t?.date_code ?? "", fresh: t?.new_depth_um ? String(fromUm(t.new_depth_um, u)) : "",
  at: String(t ? fromUm(t.replace_at_um, u) : u.suffix === " mm" ? 3.2 : 4), years: String(t?.age_check_years ?? 6), directional: t?.directional ?? false, price: centsToInput(t?.price_cents),
});
function tireBody(x: TireText, u: TreadUnit, errors: Errors, was?: Tire) {
  const r = numberReader(errors);
  const fresh = r.get("new_depth", x.fresh, "decimal"), at = r.get("replace_at", x.at, "decimal");
  if (!x.brand.trim()) errors.brand = "Enter the brand";
  if (!x.size.trim()) errors.size = "Enter the size, such as 215/55R16";
  if (x.dot.trim() && !/^(0[1-9]|[1-4]\d|5[0-3])\d\d$/.test(x.dot.trim())) errors.date_code = "Four digits: week, then year";
  // A figure that wasn't touched keeps the exact value it had.
  const exact = (text: string, um: number | null | undefined, n: number | null) => (um != null && text === String(fromUm(um, u)) ? um : n === null ? null : toUm(n, u));
  return {
    brand: x.brand, model: x.model || null, size: x.size, date_code: x.dot.trim() || null, directional: x.directional,
    new_depth_um: exact(x.fresh, was?.new_depth_um, fresh), replace_at_um: exact(x.at, was?.replace_at_um, at), age_check_years: r.get("age_check_years", x.years, "whole"), price_cents: r.cents("price_cents", x.price),
  };
}

function Limits({ x, set, u, errs, id, dot = true, price }: { x: TireText; set: (x: TireText) => void; u: TreadUnit; errs: Errors; id: string; dot?: boolean; price?: boolean }) {
  const bind = (k: Exclude<keyof TireText, "directional">) => ({ id: `${id}_${k}`, value: x[k], onChange: (e: React.ChangeEvent<HTMLInputElement>) => set({ ...x, [k]: e.target.value }) });
  return (
    <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
      {dot && <Field label="Date code" htmlFor={`${id}_dot`} error={errs.date_code}><Input inputMode="numeric" maxLength={4} placeholder="4826" {...bind("dot")} /></Field>}
      <Field label="New tread" htmlFor={`${id}_fresh`} error={errs.new_depth}><Input inputMode="decimal" placeholder={u.suffix === " mm" ? "8" : "10"} {...bind("fresh")} /></Field>
      <Field label="Replace at" htmlFor={`${id}_at`} error={errs.replace_at}><Input inputMode="decimal" {...bind("at")} /></Field>
      <Field label="Check age after" htmlFor={`${id}_years`} error={errs.age_check_years}><Input inputMode="numeric" {...bind("years")} /></Field>
      {price && <Field className="col-span-full" label="Price per tire (optional)" htmlFor={`${id}_price`} error={errs.price_cents} hint="Only to split the service's cost unevenly."><Input inputMode="decimal" placeholder="An even share" {...bind("price")} /></Field>}
      <p className="col-span-full -mt-1 text-sm text-muted-foreground">The date code is the last 4 digits after DOT on the sidewall: week and year. Tread is in {u.words}, age in years.</p>
      <Checkbox className="col-span-full min-h-11" label="They only roll one way (directional)" checked={x.directional} onChange={(e) => set({ ...x, directional: e.target.checked })} />
    </div>
  );
}
function Name({ x, set, errs, id }: { x: TireText; set: (x: TireText) => void; errs: Errors; id: string }) {
  const bind = (k: "brand" | "model" | "size") => ({ id: `${id}_${k}`, maxLength: k === "size" ? 40 : 80, value: x[k], onChange: (e: React.ChangeEvent<HTMLInputElement>) => set({ ...x, [k]: e.target.value }) });
  return (
    <div className="grid grid-cols-2 gap-3">
      <Field label="Brand" htmlFor={`${id}_brand`} error={errs.brand}><Input {...bind("brand")} /></Field>
      <Field label="Model" htmlFor={`${id}_model`}><Input {...bind("model")} /></Field>
      <Field className="col-span-full" label="Size" htmlFor={`${id}_size`} error={errs.size}><Input placeholder="215/55R16" {...bind("size")} /></Field>
    </div>
  );
}
const KindSelect = ({ value, onChange }: { value: string; onChange: (v: string) => void }) => (
  <Field label="Type" htmlFor="t_kind"><Select id="t_kind" value={value} onChange={(e) => onChange(e.target.value)}><option value="">Not set</option>{Object.entries(KINDS).map(([k, l]) => <option key={k} value={k}>{l}</option>)}</Select></Field>
);

/** What becomes of the tires that come off. */
function Off({ value, set, where, setWhere, what }: { value: "store" | "retire"; set: (v: "store" | "retire") => void; where?: string; setWhere?: (v: string) => void; what: string }) {
  return (
    <div className="grid grid-cols-2 gap-3">
      <Field label={what} htmlFor="t_fate"><Select id="t_fate" value={value} onChange={(e) => set(e.target.value as "store")}><option value="store">Are stored</option><option value="retire">Are worn out or sold</option></Select></Field>
      {value === "store" && setWhere && <Field label="Where (optional)" htmlFor="t_where"><Input id="t_where" maxLength={120} value={where} onChange={(e) => setWhere(e.target.value)} /></Field>}
    </div>
  );
}

// --- the forms ---

export function RotateForm({ vehicleId, t, done, event }: FormProps & { event?: TireEvent }) {
  const w = useWhen(t);
  const { run, errs, failed, busy } = useSave(done);
  const on = mounted(t);
  const { patterns, why } = patternsFor(on, t.wheels);
  const [pattern, setPattern] = React.useState<Pattern | "hand">(patterns[0] ?? "hand");
  const [byHand, setByHand] = React.useState<Layout>(() => layoutOf(on));
  const [pay, setPay] = React.useState<Pay>({ mode: "new", cost: "", by: "diy", shop: "", complete: true });
  React.useEffect(() => {
    if (!event) return;
    w.setDate(event.date);
    w.setOdo(event.odometer != null ? num(event.odometer) : "");
  }, [event]); // eslint-disable-line react-hooks/exhaustive-deps
  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const found: Errors = {};
    const at = w.read(found);
    const service = event ? { mode: "existing", id: event.service_id } : paid(pay, found);
    const layout = pattern === "hand" ? byHand : rotated(layoutOf(on), pattern);
    void run(found, () => post(`api/vehicles/${vehicleId}/tire-changes`, { kind: "rotate", ...at, positions: layout, service }));
  };
  const card = (id: Pattern | "hand", name: string, hint: string, picture: React.ReactNode) => (
    <label key={id} className={cn(choice, "p-2 text-center", pattern === id && picked)}>
      <input type="radio" name="t_pattern" className="sr-only" checked={pattern === id} onChange={() => setPattern(id)} />
      {picture}
      <span className="mt-1 block text-sm font-medium">{name}</span>
      <span className="block text-xs text-muted-foreground">{hint}</span>
    </label>
  );
  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      <fieldset>
        <legend className="mb-1.5 text-sm font-medium">How the tires moved</legend>
        {why && <p className="mb-2 text-sm text-muted-foreground">{why}</p>}
        <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
          {patterns.map((id) => card(id, PATTERNS[id].name, PATTERNS[id].hint, <PatternPicture id={id} />))}
          {card("hand", "Set by hand", on.has("spare") ? "Or with the spare" : "Any other way", <ArrowDownUp aria-hidden className="mx-auto h-16 w-8" />)}
        </div>
      </fieldset>
      {pattern === "hand" && <LayoutEditor layout={byHand} set={setByHand} tires={[...on.values()]} label={(x) => `From ${POSITION[x.position!].toLowerCase()}`} />}
      <When w={w} errs={errs} t={t} />
      {event ? <p className="rounded-md bg-muted p-3 text-sm">This fills in the rotation you already logged on the Service tab. Nothing is added there.</p> : (
        <>
          <NewCost p={pay} set={setPay} errs={errs} />
          <p className="rounded-md bg-muted p-3 text-sm">This is saved as one <b className="font-semibold">Tire rotation</b> on the Service tab. You don't need to log it there too.</p>
          <Checkbox className="min-h-11" label="Mark a scheduled tire rotation as done" checked={pay.complete} onChange={(e) => setPay({ ...pay, complete: e.target.checked })} />
        </>
      )}
      <FormActions>
        <ErrorBox error={failed} />
        <Button type="submit" disabled={busy}><ArrowDownUp /> Save rotation</Button>
      </FormActions>
    </form>
  );
}

export function SwapForm({ vehicleId, t, done }: FormProps) {
  const w = useWhen(t);
  const { run, errs, failed, busy } = useSave(done);
  const now = mounted(t);
  const choices = t.sets.map((s) => ({ s, tires: parts(s).stored })).filter((c) => c.tires.length);
  const [pick, setPick] = React.useState(choices[0]?.s.id);
  const chosen = choices.find((c) => c.s.id === pick);
  // Places the stored tires don't fill keep what is there.
  const start = (ts: Tire[]): Layout => ({ ...layoutOf(now), ...fitLayout(ts) });
  const [layout, setLayout] = React.useState<Layout>(() => start(choices[0]?.tires ?? []));
  const [hand, setHand] = React.useState(false);
  const [off, setOff] = React.useState<"store" | "retire">("store");
  const [where, setWhere] = React.useState("");
  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const found: Errors = {};
    const at = w.read(found);
    void run(found, () => post(`api/vehicles/${vehicleId}/tire-changes`, { kind: "swap", ...at, positions: layout, off, stored_at: off === "store" ? where || null : null }));
  };
  const pool = [...(chosen?.tires ?? []), ...now.values()];
  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      <fieldset className="grid gap-2">
        <legend className="mb-1.5 text-sm font-medium">Put on</legend>
        {choices.map(({ s, tires }) => (
          <label key={s.id} className={cn(choice, "flex items-center gap-3 p-3", pick === s.id && picked)}>
            <input type="radio" name="t_on" className={radio} checked={pick === s.id} onChange={() => { setPick(s.id); setLayout(start(tires)); }} />
            <span><b className="font-semibold">{s.name}</b><span className="block text-sm text-muted-foreground">
              {[s.kind && KINDS[s.kind], tires.length < 4 && `${tires.length} ${tires.length === 1 ? "tire" : "tires"}`, `${num(Math.max(...tires.map((x) => x.distance)))} ${distanceLabel(t.odometer_unit)}`, s.stored_at].filter(Boolean).join(", ")}
            </span></span>
          </label>
        ))}
      </fieldset>
      <Checkbox className="min-h-11" label="Choose where each tire goes" checked={hand} onChange={(e) => setHand(e.target.checked)} />
      {hand && <LayoutEditor layout={layout} set={setLayout} tires={pool} label={(x) => (x.position ? `${POSITION[x.position]} now` : x.last_position ? `Stored, was ${POSITION[x.last_position].toLowerCase()}` : `Stored, tire ${pool.indexOf(x) + 1}`)} />}
      {now.size > 0 && <Off what="The tires that come off" value={off} set={setOff} where={where} setWhere={setWhere} />}
      <When w={w} errs={errs} t={t} />
      <p className="rounded-md bg-muted p-3 text-sm">From here on, distance counts toward the tires you put on. If a shop charged for it, log that as a service.</p>
      <FormActions>
        <ErrorBox error={failed} />
        <Button type="submit" disabled={busy}>Swap sets</Button>
      </FormActions>
    </form>
  );
}

/** One or more new tires in the places of old ones; the others stay as they are. */
export function ReplaceForm({ vehicleId, t, done }: FormProps) {
  const u = treadUnit(t.odometer_unit);
  const w = useWhen(t);
  const { run, errs, failed, busy } = useSave(done);
  const now = mounted(t);
  const services = useBought(vehicleId, t);
  const [at, setAt] = React.useState<Position[]>([]);
  const model = now.get(at[0] ?? "front_left") ?? [...now.values()][0];
  const [x, setX] = React.useState<TireText>(() => ({ ...tireText(u, model), dot: "", price: "" }));
  const [off, setOff] = React.useState<"store" | "retire">("retire");
  const [pay, setPay] = React.useState<Pay>({ mode: "new", cost: "", by: "shop", shop: "", complete: true });
  const toggle = (p: Position, on: boolean) => {
    const next = on ? [...at, p] : at.filter((q) => q !== p);
    // The first one ticked says what the new tires probably are.
    if (on && !at.length && now.get(p)) setX({ ...tireText(u, now.get(p)), dot: "", price: "" });
    setAt(next);
  };
  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const found: Errors = {};
    const when = w.read(found);
    const body = tireBody(x, u, found, model);
    if (!at.length) found.positions = "choose the tires that were replaced";
    const service = paid(pay, found);
    const keep = Object.fromEntries(Object.entries(layoutOf(now)).filter(([p]) => !at.includes(p as Position)));
    void run(found, () => post(`api/vehicles/${vehicleId}/tire-changes`, {
      kind: "replace", ...when, positions: keep, off, service, set_id: (now.get(at[0]) ?? model).set_id,
      // New tires go on the wheels that are there.
      new_tires: at.map((p) => ({ ...body, position: p, wheel_id: now.get(p)?.wheel_id ?? null })),
    }));
  };
  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      <fieldset>
        <legend className="mb-1.5 text-sm font-medium">Which were replaced</legend>
        <div className="grid grid-cols-2 gap-2">
          {([...ROAD, "spare"] as Position[]).map((p) => (
            <label key={p} className={cn(choice, "flex min-h-11 items-center gap-3 px-3 py-2 text-sm font-medium", at.includes(p) && picked)}>
              <input type="checkbox" className={radio} checked={at.includes(p)} onChange={(e) => toggle(p, e.target.checked)} />{POSITION[p]}
            </label>
          ))}
        </div>
      </fieldset>
      <Name x={x} set={setX} errs={errs} id="tr" />
      <Limits x={x} set={setX} u={u} errs={errs} id="tr" />
      <Off what="The old ones" value={off} set={setOff} />
      <When w={w} errs={errs} t={t} />
      <CostFields p={pay} set={setPay} errs={errs} services={services} onPick={(r) => { if (r) { w.setDate(r.service_date); if (r.odometer != null) w.setOdo(num(r.odometer)); } }} />
      <FormActions>
        <ErrorBox error={failed} />
        <Button type="submit" disabled={busy}>Save new tires</Button>
      </FormActions>
    </form>
  );
}

export function AddSetForm({ vehicleId, t, done }: FormProps) {
  const u = treadUnit(t.odometer_unit);
  const w = useWhen(t);
  const { run, errs, failed, busy } = useSave(done);
  const services = useBought(vehicleId, t);
  const now = mounted(t);
  const [layout, setLayout] = React.useState<"same" | "pairs" | "each">("same");
  const [x, setX] = React.useState<TireText>(() => tireText(u));
  const [rear, setRear] = React.useState({ size: "", dot: "" });
  const [each, setEach] = React.useState<Record<Road, TireText>>(() => Object.fromEntries(ROAD.map((p) => [p, tireText(u)])) as Record<Road, TireText>);
  const [spare, setSpare] = React.useState<TireText | null>(null);
  const [name, setName] = React.useState("");
  const [kind, setKind] = React.useState("");
  const [wheels, setWheels] = React.useState<WheelPick>(() => wheelStart());
  const [mount, setMount] = React.useState(true);
  const [where, setWhere] = React.useState("");
  const [off, setOff] = React.useState<"store" | "retire">("store");
  const [pay, setPay] = React.useState<Pay>({ mode: "new", cost: "", by: "shop", shop: "", complete: true });
  const split = layout !== "same";
  // The purchase already says when they went on.
  const onPick = (r?: ServiceRecord) => { if (r) { w.setDate(r.service_date); if (r.odometer != null) w.setOdo(num(r.odometer)); } };
  const first = services[0]?.id;
  React.useEffect(() => {
    if (first) { setPay((p) => ({ ...p, mode: "existing", id: first })); onPick(services[0]); }
  }, [first]); // eslint-disable-line react-hooks/exhaustive-deps
  const needWhen = mount || pay.mode === "new";
  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const found: Errors = {};
    const when = needWhen ? w.read(found) : {};
    const wh = wheelsOf(wheels, split, 0, found);
    const tires = ROAD.map((p) => {
      const back = p.startsWith("rear");
      const text = layout === "each" ? each[p] : layout === "pairs" && back ? { ...x, size: rear.size, dot: rear.dot } : x;
      return { ...tireBody(text, u, found), ...(back ? wh.rear : wh.front), position: mount ? p : "" };
    });
    if (spare) tires.push({ ...tireBody(spare, u, found), wheel_id: null, position: mount ? "spare" : "" } as (typeof tires)[number]);
    const service = paid(pay, found);
    void run(found, () => post(`api/vehicles/${vehicleId}/tire-sets`, { name, kind: kind || null, stored_at: mount ? null : where || null, tires, new_wheels: wh.add, ...when, off, service }));
  };
  const sizes = layout === "each" ? ROAD.map((p) => each[p].size) : [x.size];
  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      <fieldset>
        <legend className="mb-1.5 text-sm font-medium">The tires are</legend>
        <div className="grid gap-2 sm:grid-cols-3">
          {([["same", "All four the same"], ["pairs", "Front and rear different"], ["each", "Each one different"]] as const).map(([k, l]) => (
            <label key={k} className={cn(choice, "flex min-h-11 items-center gap-3 px-3 py-2 text-sm font-medium", layout === k && picked)}>
              <input type="radio" name="t_layout" className={radio} checked={layout === k} onChange={() => {
                // What was typed so far carries over to every tire.
                if (k === "each") setEach(Object.fromEntries(ROAD.map((p) => [p, each[p].brand ? each[p] : { ...x, size: p.startsWith("rear") && rear.size ? rear.size : x.size }])) as Record<Road, TireText>);
                setLayout(k);
              }} />{l}
            </label>
          ))}
        </div>
      </fieldset>
      {layout === "each" ? ROAD.map((p) => (
        <fieldset key={p} className="grid gap-3 rounded-md border p-3 pt-1">
          <legend className="px-1 text-sm font-medium">{POSITION[p]}</legend>
          <Name x={each[p]} set={(v) => setEach({ ...each, [p]: v })} errs={errs} id={`t_${p}`} />
          <Limits x={each[p]} set={(v) => setEach({ ...each, [p]: v })} u={u} errs={errs} id={`t_${p}`} price />
        </fieldset>
      )) : layout === "same" ? <><Name x={x} set={setX} errs={errs} id="t" /><Limits x={x} set={setX} u={u} errs={errs} id="t" /></> : (
        <>
          <div className="grid grid-cols-2 gap-3">
            <Field label="Brand" htmlFor="t_brand" error={errs.brand}><Input id="t_brand" maxLength={80} value={x.brand} onChange={(e) => setX({ ...x, brand: e.target.value })} /></Field>
            <Field label="Model" htmlFor="t_model"><Input id="t_model" maxLength={80} value={x.model} onChange={(e) => setX({ ...x, model: e.target.value })} /></Field>
            <Field label="Front size" htmlFor="t_size" error={errs.size}><Input id="t_size" placeholder="255/40R19" value={x.size} onChange={(e) => setX({ ...x, size: e.target.value })} /></Field>
            <Field label="Rear size" htmlFor="t_rear" error={errs.size && !rear.size ? errs.size : undefined}><Input id="t_rear" placeholder="285/35R19" value={rear.size} onChange={(e) => setRear({ ...rear, size: e.target.value })} /></Field>
            <Field label="Front date code" htmlFor="t_dot" error={errs.date_code}><Input id="t_dot" inputMode="numeric" maxLength={4} placeholder="4826" value={x.dot} onChange={(e) => setX({ ...x, dot: e.target.value })} /></Field>
            <Field label="Rear date code" htmlFor="t_rdot"><Input id="t_rdot" inputMode="numeric" maxLength={4} placeholder="4826" value={rear.dot} onChange={(e) => setRear({ ...rear, dot: e.target.value })} /></Field>
          </div>
          <Limits x={x} set={setX} u={u} errs={errs} id="t" dot={false} />
        </>
      )}
      <div className="grid grid-cols-2 gap-3">
        <Field label="Name of the set" htmlFor="t_name" error={errs.name}><Input id="t_name" maxLength={80} placeholder="Brand and model" value={name} onChange={(e) => setName(e.target.value)} /></Field>
        <KindSelect value={kind} onChange={setKind} />
      </div>
      <Checkbox className="min-h-11" label="Add the spare too" checked={!!spare} onChange={(e) => setSpare(e.target.checked ? { ...x, dot: "" } : null)} />
      {spare && (
        <fieldset className="grid gap-3 rounded-md border p-3 pt-1">
          <legend className="px-1 text-sm font-medium">Spare</legend>
          <Name x={spare} set={setSpare} errs={errs} id="ts" />
          <Limits x={spare} set={setSpare} u={u} errs={errs} id="ts" />
        </fieldset>
      )}
      <WheelFields vehicleId={vehicleId} t={t} p={wheels} set={setWheels} split={split} errs={errs} sizes={sizes} id="tw" />
      <Checkbox className="min-h-11" label="They are on the car now" checked={mount} onChange={(e) => setMount(e.target.checked)} />
      {!mount && <Field label="Where they are stored (optional)" htmlFor="t_where"><Input id="t_where" maxLength={120} value={where} onChange={(e) => setWhere(e.target.value)} /></Field>}
      {mount && now.size > 0 && <Off what="The tires that come off" value={off} set={setOff} />}
      {needWhen && <When w={w} errs={errs} t={t} />}
      <CostFields p={pay} set={setPay} errs={errs} services={services} onPick={onPick} />
      <FormActions>
        <ErrorBox error={failed} />
        <Button type="submit" disabled={busy}>Add set</Button>
      </FormActions>
    </form>
  );
}

/** A set and its tires; those that are the same are changed together. */
export function EditSetForm({ vehicleId, t, set, done }: FormProps & { set: TireSet }) {
  const u = treadUnit(t.odometer_unit);
  const { currency } = useUser();
  const { run, errs, failed, busy } = useSave(done);
  const confirm = useConfirm();
  const w = useWhen(t);
  const [groups] = React.useState(() => { const p = parts(set); return alike([...p.on, ...p.stored, ...p.retired]); });
  const [texts, setTexts] = React.useState(() => groups.map((g) => tireText(u, g[0])));
  const [wheels, setWheels] = React.useState(() => groups.map((g) => wheelStart(g[0])));
  const [bought, setBought] = React.useState(() => groups.map((g) => g[0].bought_service_id));
  const [x, setX] = React.useState({ name: set.name, kind: (set.kind ?? "") as Kind | "", stored: set.stored_at ?? "", notes: set.notes ?? "" });
  const services = useService(vehicleId);
  const at = <T,>(l: T[], i: number, v: T) => l.map((y, n) => (n === i ? v : y));
  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const found: Errors = {};
    const add: ReturnType<typeof wheelBody>[] = [];
    const tires = groups.flatMap((g, i) => {
      const body = tireBody(texts[i], u, found, g[0]);
      const wh = wheelsOf(wheels[i], false, add.length, found);
      add.push(...wh.add);
      return g.map((y) => ({ ...body, ...wh.front, id: y.id, bought_service_id: bought[i] }));
    });
    void run(found, () => put(`api/tire-sets/${set.id}`, { name: x.name, kind: x.kind || null, stored_at: x.stored || null, notes: x.notes || null, tires, new_wheels: add }));
  };
  const state = (g: Tire[]) => (g[0].position ? places(g.map((y) => y.position)) : `${g.length === 1 ? "One tire" : `${g.length} tires`}, ${g[0].retired_on ? `retired ${civilDate(g[0].retired_on)}` : "stored"}`);
  const isOn = parts(set).on.length > 0;
  const retired = set.state === "retired";
  return (
    <>
      <form onSubmit={submit} className="grid gap-4" noValidate>
        <div className="grid grid-cols-2 gap-3">
          <Field label="Name of the set" htmlFor="t_name" error={errs.name}><Input id="t_name" maxLength={80} value={x.name} onChange={(e) => setX({ ...x, name: e.target.value })} /></Field>
          <KindSelect value={x.kind} onChange={(kind) => setX({ ...x, kind: kind as Kind })} />
        </div>
        {groups.map((g, i) => (
          <fieldset key={g[0].id} className="grid gap-3 rounded-md border p-3 pt-1">
            <legend className="px-1 text-sm font-medium">{state(g)}</legend>
            <Name x={texts[i]} set={(v) => setTexts(at(texts, i, v))} errs={errs} id={`te${i}`} />
            <Limits x={texts[i]} set={(v) => setTexts(at(texts, i, v))} u={u} errs={errs} id={`te${i}`} price={!!bought[i]} />
            <WheelFields vehicleId={vehicleId} t={t} p={wheels[i]} set={(v) => setWheels(at(wheels, i, v))} split={false} errs={errs} sizes={[texts[i].size]} id={`tw${i}`} />
            <Field label="Bought with" htmlFor={`te${i}_service`} hint="The service record that holds the cost. It is split between its tires.">
              <Select id={`te${i}_service`} value={bought[i] ?? ""} onChange={(e) => setBought(at(bought, i, e.target.value ? Number(e.target.value) : null))}>
                <option value="">No record</option>
                {(services.data ?? []).filter((r) => r.id === bought[i] || /tire|wheel/i.test(r.type_name)).map((r) => <option key={r.id} value={r.id}>{recordLabel(r, currency)}</option>)}
              </Select>
            </Field>
            {!g[0].position && groups.length > 1 && (
              <Button type="button" variant="outline" className="justify-self-start" disabled={busy}
                onClick={() => { if (confirm(`Delete ${g.length === 1 ? "this tire" : `these ${g.length} tires`}? Their tread readings and history go too. The service record stays. This cannot be undone.`)) void run({}, async () => { for (const y of g) await del(`api/tires/${y.id}`); }); }}>
                <Trash2 /> Delete {g.length === 1 ? "this tire" : "these tires"}
              </Button>
            )}
          </fieldset>
        ))}
        <Field label="Where they are stored" htmlFor="t_where"><Input id="t_where" maxLength={120} value={x.stored} onChange={(e) => setX({ ...x, stored: e.target.value })} /></Field>
        <Field label="Notes" htmlFor="t_notes"><Textarea id="t_notes" maxLength={2000} value={x.notes} onChange={(e) => setX({ ...x, notes: e.target.value })} /></Field>
        <FormActions>
          <ErrorBox error={failed} />
          <Button type="submit" disabled={busy}>Save set</Button>
        </FormActions>
      </form>
      <div className="mt-6 grid gap-4 border-t pt-4">
        {retired ? <Button variant="outline" className="justify-self-start" disabled={busy} onClick={() => void run({}, () => post(`api/tire-sets/${set.id}/retire`, { retired: false }))}>Bring back from past sets</Button> : (
          <div className="grid gap-3">
            <p className="text-sm text-muted-foreground">Worn out or sold? Retire the set. It moves to past sets and keeps its history{isOn ? ", and comes off the car on this date" : ""}.</p>
            <When w={w} errs={errs} t={t} />
            <Button variant="outline" className="justify-self-start" disabled={busy} onClick={() => { const found: Errors = {}; const when = w.read(found); void run(found, () => post(`api/tire-sets/${set.id}/retire`, { retired: true, ...when })); }}>Retire set</Button>
          </div>
        )}
        <Button variant="destructive" className="justify-self-start" disabled={busy}
          onClick={() => { if (confirm(`Delete "${set.name}"? Its tires, positions and tread readings go too. Service records and what you spent stay. To keep the history, retire the set instead. This cannot be undone.`)) void run({}, () => del(`api/tire-sets/${set.id}`)); }}>
          <Trash2 /> Delete set
        </Button>
      </div>
    </>
  );
}
