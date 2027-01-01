import { More } from "@/components/ui/menu";
import { loadError } from "@/lib/loadError";
import * as React from "react";
import { Link } from "react-router";
import { ArrowDownUp, CircleDot, History, Pencil, Plus, RefreshCw, Ruler, TrendingDown, Undo2, Warehouse } from "lucide-react";
import { post, apiUrl } from "@/lib/api";
import { civilDate, distanceLabel, distanceWord, money, moneyAmount, num } from "@/lib/format";
import { useTires } from "@/lib/queries";
import type { Vehicle } from "@/lib/types";
import { useUser } from "@/features/auth/auth";
import { Button } from "@/components/ui/button";
import { Dialog, useConfirm } from "@/components/ui/dialog";
import { EmptyState, ErrorBox, Loading } from "@/components/ui/misc";
import { Facts, TitledBox } from "@/components/ui/titled-box";
import { Depth, TreadDiagram, treadTone } from "./CarDiagram";
import { AddSetForm, EditSetForm, ReplaceForm, RotateForm, SwapForm, TreadForm, WheelForm, useSave } from "./forms";
import {
  CHANGED, GROUP, KINDS, POSITION, ROAD, ageText, allTires, byNeed, made, monthYear, mounted, oldest, parts, places, range, sumCost, tireName, treadText, treadUnit, uneven, wheelName, wheelSize,
  type Position, type Tire, type TireEvent, type TireGroup, type TireSet, type Tires, type Wheel,
} from "./model";
import { WearChart } from "./WearChart";

type Open = "tread" | "rotate" | "swap" | "replace" | "add" | { fill: TireEvent } | { edit: TireSet } | { wheel: Wheel } | null;
const TITLES = { tread: "Log tread", rotate: "Rotate tires", swap: "Swap sets", replace: "Replace tires", add: "Add a tire set" } as const;

export function TiresTab({ v }: { v: Vehicle }) {
  const tires = useTires(v.id);
  const [open, setOpen] = React.useState<Open>(null);
  const done = () => setOpen(null);
  if (tires.isLoading) return <Loading />;
  if (loadError(tires) || !tires.data) return <ErrorBox error={loadError(tires) ?? new Error("Not found")} />;
  const t = tires.data;
  const on = mounted(t);
  const stored = t.sets.map((s) => ({ s, tires: parts(s).stored })).filter((x) => x.tires.length);
  const past = t.sets.map((s) => ({ s, tires: parts(s).retired })).filter((x) => x.tires.length);
  const canLog = v.access === "owner" || v.access === "log";
  const form = { vehicleId: v.id, t, done };
  const title = open === null ? "" : typeof open === "string" ? TITLES[open] : "fill" in open ? "Fill in positions" : "edit" in open ? "Edit tire set" : "Edit wheels";
  const wide = "max-sm:flex-1 max-sm:basis-[45%]";
  return (
    <>
      {canLog && (
        <div className="mb-3 flex flex-wrap gap-2 sm:justify-end">
          {on.size > 0 ? <>
            <Button className={wide} onClick={() => setOpen("tread")}><Ruler /> Log tread</Button>
            <More className="h-full min-h-9 max-sm:w-full pointer-coarse:min-h-11">
              {on.size > 1 && <Button variant="ghost" onClick={() => setOpen("rotate")}><ArrowDownUp /> Rotate</Button>}
              <Button variant="ghost" onClick={() => setOpen("replace")}><CircleDot /> Replace tires</Button>
              {stored.length > 0 && <Button variant="ghost" onClick={() => setOpen("swap")}><RefreshCw /> Swap sets</Button>}
              <Button variant="ghost" onClick={() => setOpen("add")}><Plus /> Add set</Button>
            </More>
          </> : <>
            {stored.length > 0 && <Button variant="outline" className={wide} onClick={() => setOpen("swap")}><RefreshCw /> Swap sets</Button>}
            <Button className={wide} onClick={() => setOpen("add")}><Plus /> Add set</Button>
          </>}
        </div>
      )}
      {!t.sets.length && <EmptyState icon={<CircleDot className="size-8" />} title="No tires yet">{canLog ? "Add the set on the car to follow its distance, tread and age." : "The owner hasn't added any."}</EmptyState>}
      <div className="grid grid-cols-[minmax(0,1fr)] gap-3 md:gap-5 lg:grid-cols-2">
        {on.size > 0 && <Mounted t={t} on={on} onEdit={setOpen} />}
        {t.groups.length > 0 && <Replacement t={t} />}
        {stored.length > 0 && (
          <TitledBox title="Stored" icon={Warehouse} className={past.length ? undefined : "lg:col-span-full"}>
            {stored.map((x) => <SetRow key={x.s.id} t={t} {...x} onEdit={setOpen} />)}
          </TitledBox>
        )}
        {past.length > 0 && (
          <TitledBox title="Past sets" icon={CircleDot} className={stored.length ? undefined : "lg:col-span-full"}>
            {past.map((x) => <SetRow key={x.s.id} t={t} {...x} onEdit={setOpen} />)}
          </TitledBox>
        )}
        {t.events.length > 0 && <Log v={v} t={t} onFill={(fill) => setOpen({ fill })} />}
      </div>
      <Dialog open={open !== null} onClose={done} title={title}>
        {open === "tread" && <TreadForm {...form} />}
        {open === "rotate" && <RotateForm {...form} />}
        {open === "swap" && <SwapForm {...form} />}
        {open === "replace" && <ReplaceForm {...form} />}
        {open === "add" && <AddSetForm {...form} />}
        {open !== null && typeof open === "object" && ("fill" in open ? <RotateForm {...form} event={open.fill} /> : "edit" in open ? <EditSetForm {...form} set={open.edit} /> : <WheelForm {...form} wheel={open.wheel} />)}
      </Dialog>
    </>
  );
}

/** The tires on the car as people would say them: one line, or one per axle when they differ. */
function onTheCar(on: Map<Position, Tire>): { name: string; size: string; at: string }[] {
  const road = ROAD.filter((p) => on.has(p));
  const lines: { name: string; sizes: Map<string, Position[]> }[] = [];
  for (const p of road) {
    const x = on.get(p)!, name = tireName(x);
    let l = lines.find((y) => y.name === name);
    if (!l) lines.push(l = { name, sizes: new Map() });
    l.sizes.set(x.size, [...(l.sizes.get(x.size) ?? []), p]);
  }
  const axle = (ps: Position[]) => ({ "Both front": "front", "Both rear": "rear" })[places(ps)] ?? places(ps).toLowerCase();
  return lines.map((l) => ({
    name: l.name, at: lines.length > 1 ? places([...l.sizes.values()].flat()) : "",
    size: l.sizes.size === 1 ? [...l.sizes.keys()][0] : [...l.sizes].map(([s, ps]) => `${s} ${axle(ps)}`).join(", "),
  }));
}

function Names({ on, big }: { on: Map<Position, Tire>; big?: boolean }) {
  return onTheCar(on).map((l) => (
    <div key={l.name + l.at} className="mb-1">
      <h3 className={big ? "text-lg font-semibold leading-tight" : "font-medium"}>{l.name}</h3>
      <p className="text-muted-foreground">{[l.at, l.size].filter(Boolean).join(", ")}</p>
    </div>
  ));
}

function Mounted({ t, on, onEdit }: { t: Tires; on: Map<Position, Tire>; onEdit: (o: Open) => void }) {
  const u = treadUnit(t.odometer_unit), d = distanceLabel(t.odometer_unit);
  const tires = [...on.values()], road = ROAD.flatMap((p) => on.get(p) ?? []);
  const sets = t.sets.filter((s) => tires.some((x) => x.set_id === s.id));
  const odd = uneven(road);
  const read = tires.filter((x) => x.tread);
  const newest = read.map((x) => x.tread!).sort((a, b) => b.date.localeCompare(a.date))[0];
  // One block of figures for tires with the same past, else one for each axle or tire.
  const groups = t.groups.filter((g) => g.key !== "spare").map((g) => ({ g, tires: tires.filter((x) => g.tire_ids.includes(x.id)) }));
  const shared = groups.length > 0 && groups.every((x) => x.tires[0].first_on === groups[0].tires[0].first_on && x.tires[0].distance === groups[0].tires[0].distance);
  const blocks = shared ? [{ label: "", tires: road }] : groups.map((x) => ({ label: GROUP[x.g.key], tires: x.tires }));
  const since = road.map((x) => x.first_on!).sort().pop();
  const rotation = t.events.find((e) => e.kind === "rotated" || e.kind === "rotation_open");
  const last = rotation && (!since || rotation.date >= since) ? rotation : undefined;
  const differ = new Set(road.map((x) => x.size)).size > 1;
  return (
    <TitledBox title="On the car" note={[...new Set(sets.map((s) => s.kind && KINDS[s.kind]))].filter(Boolean).join(", ")} icon={CircleDot}
      aside={<span className="flex">{sets.filter((s) => s.can_edit).map((s) => (
        <Button key={s.id} variant="ghost" size="icon" aria-label={`Edit ${s.name}`} title={`Edit ${s.name}`} onClick={() => onEdit({ edit: s })}><Pencil /></Button>
      ))}</span>}>
      <Names on={on} big />
      {newest ? (
        <>
          <div className="mx-auto my-3 max-w-sm"><TreadDiagram on={on} u={u} /></div>
          <p className="text-center text-sm text-muted-foreground">Tread {read.every((x) => x.tread!.date === newest.date) ? "measured" : "last measured"} {civilDate(newest.date)} at {num(newest.odometer)} {d}</p>
          {odd && <p className="mt-2 rounded-md bg-muted p-2.5 text-sm">The {odd.edge} of the {POSITION[odd.tire.position!].toLowerCase()} tire is {treadText(odd.byUm, u)} lower than the rest of it. Wear like this often comes from alignment.</p>}
        </>
      ) : <p className="my-6 text-center text-muted-foreground">No tread readings yet.</p>}
      <WheelBlocks t={t} tires={road} onEdit={onEdit} />
      {blocks.map((b) => <TireFacts key={b.label} t={t} label={b.label} tires={b.tires} rotated={shared && !differ ? (last ? (last.odometer != null ? `${num(t.odometer - last.odometer)} ${d} ago` : civilDate(last.date)) : "Not yet") : undefined} />)}
    </TitledBox>
  );
}

function TireFacts({ t, label, tires, rotated }: { t: Tires; label: string; tires: Tire[]; rotated?: string }) {
  const { currency } = useUser();
  const d = distanceLabel(t.odometer_unit);
  const cents = sumCost(tires), miles = Math.max(...tires.map((x) => x.distance));
  return (
    <div className="mt-3 border-t pt-3">
      {label && <h4 className="mb-1.5 font-semibold">{label}</h4>}
      <Facts items={[
        [`${t.odometer_unit === "km" ? "Kilometers" : "Miles"} on ${tires.length === 1 ? "it" : "them"}`, range(tires.map((x) => x.distance), num)],
        !!tires[0].first_on && ["First fitted", civilDate(tires[0].first_on)],
        tires[0].first_odometer != null && ["At odometer", `${num(tires[0].first_odometer)} ${d}`],
        cents != null && ["Cost", money(cents, currency)],
        cents != null && miles > 0 && [`Cost per ${distanceWord(t.odometer_unit)}`, moneyAmount(cents / 100 / miles, currency, 3)],
        rotated !== undefined && ["Last rotated", rotated],
      ]} />
    </div>
  );
}

/** The wheels under some tires. Front and rear of one kind share a block. */
function WheelBlocks({ t, tires, onEdit }: { t: Tires; tires: Tire[]; onEdit: (o: Open) => void }) {
  const kinds = new Map<string, { w: Wheel; at: (Position | null)[] }[]>();
  for (const x of tires) {
    const w = t.wheels.find((y) => y.id === x.wheel_id);
    if (!w) continue;
    const key = [wheelName(w), w.finish, w.bolt_pattern].join("|");
    const list = kinds.get(key) ?? [];
    const row = list.find((y) => y.w.id === w.id);
    if (row) row.at.push(x.position); else list.push({ w, at: [x.position] });
    kinds.set(key, list);
  }
  return [...kinds.entries()].map(([key, rows]) => {
    const { w } = rows[0], linked = rows.map((r) => r.w).find((x) => x.upgrade_id);
    return (
      <div key={key} className="mt-3 border-t pt-3">
        <div className="flex items-center gap-3">
          {linked?.photo_id && <img src={apiUrl(`api/attachments/${linked.photo_id}/thumb`)} alt={`Photo of ${linked.upgrade_name}`} className="size-16 shrink-0 rounded-md border object-cover" loading="lazy" />}
          <p className="min-w-0 flex-1 wrap-anywhere"><span className="text-muted-foreground">Wheels</span> <span className="text-lg font-semibold">{wheelName(w)}</span></p>
          {linked && <Link to="?tab=upgrades" className="inline-flex min-h-11 shrink-0 items-center text-sm font-medium underline underline-offset-4">View upgrade</Link>}
          {rows.filter((r) => r.w.can_edit).map((r) => <Button key={r.w.id} variant="ghost" size="icon" aria-label={`Edit wheels ${wheelName(r.w)}${rows.length > 1 ? `, ${places(r.at).toLowerCase()}` : ""}`} onClick={() => onEdit({ wheel: r.w })}><Pencil /></Button>)}
        </div>
        <Facts className="mt-2" items={[
          ...rows.map((r) => wheelSize(r.w) !== "" && ([rows.length > 1 ? places(r.at).replace("Both front", "Front").replace("Both rear", "Rear") : "Size", wheelSize(r.w)] as const)),
          !!w.finish && ["Finish", w.finish],
          !!w.bolt_pattern && ["Bolt pattern", w.bolt_pattern],
        ]} />
      </div>
    );
  });
}

const subject = (g: TireGroup) => ({ all: "", front: "Front tires", rear: "Rear tires" } as Record<string, string>)[g.key] ?? `${GROUP[g.key]} tire`;
function outlook(g: TireGroup): string {
  const who = subject(g), first = (s: string) => (who ? `${who} ${s}` : s.charAt(0).toUpperCase() + s.slice(1));
  if (g.first === "age") return `${first("check for age by")} ${monthYear(g.check_on!)}`;
  if (g.first === "wear") return g.distance_left! <= 0 ? first("due now") : g.due_date ? `${first("around")} ${monthYear(g.due_date)}` : `${first("in about")} ${num(g.distance_left!)}`;
  return "";
}

function Replacement({ t }: { t: Tires }) {
  const u = treadUnit(t.odometer_unit), d = distanceLabel(t.odometer_unit), word = t.odometer_unit === "km" ? "kilometers" : "miles";
  const [g, ...others] = byNeed(t.groups);
  const all = allTires(t), tires = all.filter((x) => g.tire_ids.includes(x.id)), lead = all.find((x) => x.id === g.lead_id)!;
  const code = oldest(tires), years = tires.find((x) => x.date_code === code)?.age_check_years;
  const it = g.key === "all" ? "this set" : tires.length > 1 ? `the ${g.key} pair` : "this tire";
  const most = Math.max(...tires.map((x) => x.readings));
  return (
    <TitledBox title="When to replace" note="Estimate" icon={TrendingDown}>
      <p className="text-2xl font-semibold leading-tight">{outlook(g) || "Not enough to go on yet"}</p>
      <p className="mt-1 text-muted-foreground">
        {g.first === "age" && g.distance_left != null ? "Age comes before wear here. " : ""}
        {g.key === "spare" ? "The spare doesn't wear, so only its age counts."
          : g.distance_left != null ? (g.distance_left > 0 ? `About ${num(g.distance_left)} more ${word} on ${it}${t.per_day ? ` at ${num(t.per_day)} ${d} a day` : ""}.` : `By the wear so far, ${it} has reached ${treadText(lead.replace_at_um, u)}.`)
          : `A wear estimate needs three tread readings. ${it.charAt(0).toUpperCase() + it.slice(1)} has ${most}.`}
      </p>
      {g.points.length > 1 && (
        <>
          <p className="mb-1 mt-3 border-t pt-3 text-sm"><span className="font-medium">Tread of the most worn tire</span> <span className="text-muted-foreground">by {word} on it{lead.position && `, ${POSITION[lead.position].toLowerCase()} now`}</span></p>
          <WearChart g={g} replaceAtUm={lead.replace_at_um} u={u} distance={word} />
          <div className="mt-1 flex flex-wrap gap-x-5 text-sm text-muted-foreground" aria-hidden>
            <span className="flex items-center gap-2"><span className="h-0.5 w-6 bg-chart-2" />Measured</span>
            {g.replace_distance != null && <span className="flex items-center gap-2"><span className="w-6 border-t-2 border-dashed border-muted-foreground" />Estimated</span>}
          </div>
        </>
      )}
      {code && g.check_on && (
        <Facts className="mt-3 border-t pt-3" items={[["Age", ageText(code)], ["Made", monthYear(made(code))], [`${years} years old`, monthYear(g.check_on)]]} />
      )}
      {others.length > 0 && (
        <ul className="mt-3 divide-y border-t">
          {others.map((o) => (
            <li key={o.key} className="flex flex-wrap items-baseline justify-between gap-x-3 py-2">
              <span className="font-medium">{GROUP[o.key]}</span>
              <span className="text-muted-foreground">{o.first ? [o.first === "age" ? `check for age by ${monthYear(o.check_on!)}` : o.distance_left! <= 0 ? "due now" : o.due_date && `around ${monthYear(o.due_date)}`, o.first === "wear" && o.distance_left! > 0 && `about ${num(o.distance_left!)} more ${word}`].filter(Boolean).join(", ") : o.key === "spare" ? "no date code" : "needs three tread readings"}</span>
            </li>
          ))}
        </ul>
      )}
    </TitledBox>
  );
}

function SetRow({ t, s, tires, onEdit }: { t: Tires; s: TireSet; tires: Tire[]; onEdit: (o: Open) => void }) {
  const { currency } = useUser();
  const u = treadUnit(t.odometer_unit);
  const low = tires.filter((x) => x.tread).map((x) => x.tread!.depth_um).sort((a, b) => a - b)[0];
  const retired = !!tires[0].retired_on;
  const off = tires.map((x) => x.off_on).filter((x): x is string => !!x).sort().pop();
  const wheels = [...new Set(tires.map((x) => x.wheel_id))].map((id) => t.wheels.find((w) => w.id === id)).filter((w): w is Wheel => !!w);
  const cents = sumCost(tires), miles = Math.max(...tires.map((x) => x.distance)), code = oldest(tires);
  const some = tires.length < s.tires.length;
  return (
    <div className="border-t py-2 first:border-t-0 first:pt-0 last:pb-0">
      <div className="flex items-center gap-2">
        <h3 className="min-w-0 flex-1 text-lg font-semibold leading-tight wrap-anywhere">{s.name}</h3>
        {s.kind && <span className="text-sm text-muted-foreground">{KINDS[s.kind]}</span>}
        {s.can_edit && <Button variant="ghost" size="icon" aria-label={`Edit ${s.name}`} onClick={() => onEdit({ edit: s })}><Pencil /></Button>}
      </div>
      <p className="text-sm text-muted-foreground wrap-anywhere">
        {[
          some && (tires.length === 1 ? "One tire" : `${tires.length} tires`),
          [...new Set(tires.map((x) => x.size))].join(" and "),
          retired ? `retired ${civilDate(tires[0].retired_on)}` : off && `taken off ${civilDate(off)}`,
          !retired && s.stored_at,
        ].filter(Boolean).join(", ")}
        {wheels.length > 0 && <span className="block">On {[...new Set(wheels.map(wheelName))].join(" and ")} wheels{wheelSize(wheels[0]) && `, ${wheels.map(wheelSize).filter(Boolean).join(" and ")}`}</span>}
      </p>
      <Facts className="mt-2" items={[
        [t.odometer_unit === "km" ? "Kilometers" : "Miles", range(tires.map((x) => x.distance), num)],
        low != null && [retired ? "Final tread" : "Lowest tread", treadText(low, u)],
        !!code && !retired && ["Age", ageText(code)],
        cents != null && miles > 0 && [`Cost per ${distanceWord(t.odometer_unit)}`, moneyAmount(cents / 100 / miles, currency, 3)],
      ]} />
    </div>
  );
}

function Log({ v, t, onFill }: { v: Vehicle; t: Tires; onFill: (e: TireEvent) => void }) {
  const { currency } = useUser();
  const u = treadUnit(t.odometer_unit);
  const confirm = useConfirm();
  const { run, failed, busy } = useSave(() => {});
  const [all, setAll] = React.useState(false);
  const rows = t.events;
  const undo = (e: TireEvent) => {
    if (confirm(`Undo this change? The tires go back to where they were before ${civilDate(e.date)}. ${e.service_id ? "The service record stays. " : ""}${e.kind === "fitted" || e.kind === "replaced" ? "New tires stay in the list as stored." : ""}`))
      void run({}, () => post(`api/vehicles/${v.id}/tire-changes/undo`, { date: e.date, odometer: e.odometer }));
  };
  const drop = (e: TireEvent) => {
    if (confirm(`Delete the tread readings of ${civilDate(e.date)}? This cannot be undone.`))
      void run({}, () => post(`api/vehicles/${v.id}/tread/delete`, { date: e.date, odometer: e.odometer }));
  };
  return (
    <TitledBox title="Tire history" icon={History} className="lg:col-span-full"
      aside={rows.length > 6 && <Button variant="ghost" size="sm" className="-mr-2" onClick={() => setAll(!all)}>{all ? "Show less" : `Show all ${rows.length}`}</Button>}>
      <ErrorBox error={failed} />
      <ul className="-my-1 divide-y">
        {rows.slice(0, all ? undefined : 6).map((e) => (
          <li key={`${e.kind}${e.date}${e.odometer}${e.service_id}`} className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 py-2">
            <span className="min-w-0 flex-[1_1_12rem]"><span className="font-medium">{CHANGED[e.kind]}</span>
              <span className="block text-sm text-muted-foreground wrap-anywhere">{e.detail}{e.lowest_um != null && `, lowest ${treadText(e.lowest_um, u)}`}</span>
              <span className="block text-sm text-muted-foreground tabular-nums">{civilDate(e.date)}{e.odometer != null && ` at ${num(e.odometer)} ${distanceLabel(t.odometer_unit)}`}</span></span>
            <span className="ml-auto flex items-center gap-2">
              {e.service_id && <span className="text-right text-sm">{!!e.cost_cents && <b className="block text-base font-semibold tabular-nums">{money(e.cost_cents, currency)}</b>}<Link to="?tab=service" className="underline underline-offset-4">Service record</Link></span>}
              {e.can_fill && <Button variant="outline" size="sm" onClick={() => onFill(e)}>Fill in positions</Button>}
              {e.can_undo && <Button variant="outline" size="sm" disabled={busy} onClick={() => undo(e)}><Undo2 /> Undo</Button>}
              {e.can_delete && <Button variant="ghost" size="sm" disabled={busy} aria-label={`Delete the tread readings of ${civilDate(e.date)}`} onClick={() => drop(e)}>Delete</Button>}
            </span>
          </li>
        ))}
      </ul>
    </TitledBox>
  );
}

/** The tires in brief, for the vehicle's overview. Nothing until there are some on the car. */
export function TiresBox({ v, onOpen, className }: { v: Vehicle; onOpen: () => void; className?: string }) {
  const { data: t } = useTires(v.id);
  const on = t && mounted(t);
  if (!t || !on?.size) return null;
  const u = treadUnit(t.odometer_unit);
  const road = ROAD.flatMap((p) => on.get(p) ?? []), tires = road.length ? road : [...on.values()];
  const low = tires.filter((x) => x.tread).sort((a, b) => a.tread!.depth_um - b.tread!.depth_um)[0];
  const code = oldest(tires), g = byNeed(t.groups)[0];
  const wheels = [...new Map(tires.flatMap((x) => { const w = t.wheels.find((y) => y.id === x.wheel_id); return w ? [[wheelName(w), w] as const] : []; })).values()];
  const when = g?.first === "age" ? monthYear(g.check_on!) : g?.first === "wear" ? (g.distance_left! <= 0 ? "Now" : g.due_date ? monthYear(g.due_date) : `${num(g.distance_left!)} ${distanceLabel(t.odometer_unit)}`) : "–";
  return (
    <TitledBox title="Tires" icon={CircleDot} className={className}
      aside={<button type="button" className="min-h-11 text-sm font-medium underline underline-offset-4" onClick={onOpen}>View tires</button>}>
      <Names on={on} />
      {wheels.length > 0 && <p className="mb-1 text-muted-foreground">On {wheels.map((w) => `${wheelName(w)} wheels${w.finish ? `, ${w.finish.toLowerCase()}` : ""}`).join(" and ")}</p>}
      <dl className="mt-2 grid grid-cols-[repeat(auto-fit,minmax(min(100%,6.25rem),1fr))] gap-x-4 gap-y-2">
        {([
          ["Lowest tread", low ? <Depth key="t" um={low.tread!.depth_um} u={u} className={treadTone(low.tread!.depth_um, low.replace_at_um)} /> : "–"],
          [t.odometer_unit === "km" ? "Kilometers" : "Miles", range(tires.map((x) => x.distance), num)],
          ["Age", code ? ageText(code) : "–"],
          [g?.first === "age" ? "Check for age" : `${g && g.key !== "all" && g.first ? `${GROUP[g.key]}: replace` : "Replace"} (est.)`, when],
        ] as const).map(([k, x]) => <div key={k}><dt className="text-sm text-muted-foreground">{k}</dt><dd className="text-lg font-semibold tabular-nums">{x}</dd></div>)}
      </dl>
    </TitledBox>
  );
}
