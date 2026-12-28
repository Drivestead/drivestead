import { useInSight } from "@/features/vehicles/archived";
import * as React from "react";
import { useShown } from "@/lib/features";
import { useQueryClient } from "@tanstack/react-query";
import { useForm } from "react-hook-form";
import { Link } from "react-router";
import { Pencil, Plus, ShieldCheck, ShieldPlus, Trash2 } from "lucide-react";
import { applyFieldErrors, del, post, put } from "@/lib/api";
import { civilDate, distanceLabel, num } from "@/lib/format";
import { dataKeys, useService, useUpgrades, useVehicles, useWarranties } from "@/lib/queries";
import type { Vehicle, Warranty } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Dialog, useConfirm } from "@/components/ui/dialog";
import { Input, Select, Textarea } from "@/components/ui/input";
import { Badge, EmptyState, ErrorBox, Field, Loading } from "@/components/ui/misc";
import { SubmitErrors } from "@/components/ui/submit-errors";
import { estimateText } from "@/features/reminders/status";

type RecordKey = "service_record_id" | "upgrade_id";
/** What a new warranty starts attached to. */
type Preset = { service_record_id?: number; upgrade_id?: number };

function useRefresh() {
  const qc = useQueryClient();
  return () => dataKeys.forEach((k) => qc.invalidateQueries({ queryKey: [k] }));
}

const ends = (w: Warranty) =>
  [w.end_date && civilDate(w.end_date), w.end_odometer != null && `${num(w.end_odometer)} ${distanceLabel(w.odometer_unit)}`]
    .filter(Boolean).join(" or ");

function left(w: Warranty) {
  if (w.status === "expired") return "";
  return [
    w.days_remaining != null && `${num(w.days_remaining)} days`,
    w.distance_remaining != null && `${num(Math.max(w.distance_remaining, 0))} ${distanceLabel(w.odometer_unit)}`,
  ].filter(Boolean).join(", ");
}

function WarrantyBadge({ w }: { w: Warranty }) {
  if (w.removed) return <Badge variant="secondary">Part removed</Badge>;
  const [variant, text] = w.status === "expired" ? (["secondary", "Expired"] as const)
    : w.status === "ending" ? (["warning", "Ending soon"] as const)
    : (["success", "Covered"] as const);
  return <Badge variant={variant} className="whitespace-nowrap">{text}{w.status_estimated && " (est.)"}</Badge>;
}

type Values = { vehicle_id: string; covers: string; name: string; end_date: string; end_odometer: string; notes: string };

function WarrantyForm({ vehicle, warranty, preset, onSaved }: {
  vehicle?: Vehicle; warranty?: Warranty; preset?: Preset; onSaved: () => void;
}) {
  const vehicles = useVehicles();
  const refresh = useRefresh();
  const [err, setErr] = React.useState<string | null>(null);
  const covers = (p?: { service_record_id?: number | null; upgrade_id?: number | null }) =>
    p?.service_record_id ? `s${p.service_record_id}` : p?.upgrade_id ? `u${p.upgrade_id}` : "";
  const { register, handleSubmit, setError, watch, setValue, formState } = useForm<Values>({
    defaultValues: {
      vehicle_id: String(warranty?.vehicle_id ?? vehicle?.id ?? ""),
      covers: covers(warranty ?? preset),
      name: warranty?.name ?? "", end_date: warranty?.end_date ?? "",
      end_odometer: warranty?.end_odometer?.toString() ?? "", notes: warranty?.notes ?? "",
    },
  });
  // Whoever may log on a vehicle can cover their own records on it.
  const options = (vehicles.data ?? []).filter((v) => v.access === "owner" || v.access === "log");
  const vehicleId = Number(watch("vehicle_id")) || 0;
  const chosen = vehicle ?? options.find((v) => v.id === vehicleId);
  const service = useService(chosen?.id ?? 0);
  const upgrades = useUpgrades(chosen?.id ?? 0);
  const records = (service.data ?? []).filter((r) => r.can_edit);
  const mods = (upgrades.data?.upgrades ?? []).filter((u) => u.can_edit);
  const loaded = !!service.data && !!upgrades.data;

  // The record list arrives after the form; put the chosen one back.
  const initial = covers(warranty ?? preset);
  React.useEffect(() => { if (loaded && initial) setValue("covers", initial); }, [loaded, initial, setValue]);

  const submit = handleSubmit(async (v) => {
    setErr(null);
    if (!chosen) { setError("vehicle_id", { message: "choose a vehicle" }); return; }
    const id = Number(v.covers.slice(1));
    const body = {
      service_record_id: v.covers.startsWith("s") ? id : null,
      upgrade_id: v.covers.startsWith("u") ? id : null,
      name: v.name, end_date: v.end_date || null,
      end_odometer: v.end_odometer.trim() === "" ? null : Math.round(Number(v.end_odometer)),
      notes: v.notes.trim() || null,
    };
    try {
      if (warranty) await put(`api/warranties/${warranty.id}`, body);
      else await post(`api/vehicles/${chosen.id}/warranties`, body);
      refresh();
      onSaved();
    } catch (e) {
      const m = applyFieldErrors(e, setError);
      if (m) setErr(m);
    }
  });
  const e = formState.errors as Record<string, { message?: string } | undefined>;

  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      {err && <ErrorBox error={new Error(err)} />}
      {!vehicle && !warranty && (
        <Field label="Vehicle" htmlFor="vehicle_id" error={e.vehicle_id?.message}>
          <Select id="vehicle_id" {...register("vehicle_id")}>
            <option value="">Choose a vehicle</option>
            {options.map((v) => <option key={v.id} value={v.id}>{[v.year, v.make, v.model].filter(Boolean).join(" ")}</option>)}
          </Select>
        </Field>
      )}
      <Field label="Covers" htmlFor="covers" error={e.service_record_id?.message ?? e.upgrade_id?.message}>
        <Select id="covers" {...register("covers")}>
          {(!chosen || chosen.access === "owner") && <option value="">Whole vehicle</option>}
          {chosen && chosen.access !== "owner" && <option value="">Choose a record</option>}
          {records.length > 0 && (
            <optgroup label="Service records">
              {records.map((r) => <option key={r.id} value={`s${r.id}`}>{r.type_name}, {civilDate(r.service_date)}</option>)}
            </optgroup>
          )}
          {mods.length > 0 && (
            <optgroup label="Upgrades">
              {mods.map((u) => <option key={u.id} value={`u${u.id}`}>{u.name}</option>)}
            </optgroup>
          )}
        </Select>
      </Field>
      <Field label="What's covered" htmlFor="name" error={e.name?.message} hint="A part or a plan, e.g. Battery or Powertrain">
        <Input id="name" maxLength={120} {...register("name")} />
      </Field>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Ends on" htmlFor="end_date" error={e.end_date?.message}>
          <Input id="end_date" type="date" {...register("end_date")} />
        </Field>
        <Field label={`Or at odometer${chosen ? ` (${distanceLabel(chosen.odometer_unit)})` : ""}`} htmlFor="end_odometer" error={e.end_odometer?.message}>
          <Input id="end_odometer" inputMode="numeric" {...register("end_odometer")} />
        </Field>
      </div>
      <p className="text-xs text-muted-foreground">Fill in either or both. With both, whichever comes first ends it.</p>
      <Field label="Notes" htmlFor="notes"><Textarea id="notes" maxLength={2000} {...register("notes")} /></Field>
      <SubmitErrors errors={formState.errors} />
      <Button type="submit" disabled={formState.isSubmitting}>{warranty ? "Save warranty" : "Add warranty"}</Button>
    </form>
  );
}

/** Warranties on one vehicle, or on all of them. */
export function WarrantiesPanel({ v }: { v?: Vehicle }) {
  const warranties = useWarranties(v?.id);
  const vehicles = useVehicles();
  const inSight = useInSight();
  const refresh = useRefresh();
  const confirm = useConfirm();
  const [edit, setEdit] = React.useState<Warranty | "new" | null>(null);
  const [err, setErr] = React.useState<unknown>(null);
  if (warranties.isLoading) return <Loading />;
  if (warranties.error) return <ErrorBox error={warranties.error} />;
  const list = (warranties.data ?? []).filter((w) => !!v || inSight(w));
  const canAdd = v ? v.access === "owner" || v.access === "log" : (vehicles.data ?? []).some((x) => x.access === "owner" || x.access === "log");
  const remove = async (w: Warranty) => {
    if (!confirm(`Delete the warranty "${w.name}"? This cannot be undone.`)) return;
    setErr(null);
    try { await del(`api/warranties/${w.id}`); refresh(); } catch (x) { setErr(x); }
  };

  return (
    <>
      {canAdd && <div className="mb-3 flex justify-end"><Button onClick={() => setEdit("new")}><Plus /> Add warranty</Button></div>}
      <ErrorBox error={err} />
      {list.length === 0 ? (
        <EmptyState icon={<ShieldCheck className="size-8" />} title="No warranties">
          Add one for a part, a repair, an upgrade or the whole vehicle, and get told before it runs out.
        </EmptyState>
      ) : (
        <div className="grid gap-x-10 sm:grid-cols-2">
          {list.map((w) => (
            <Card key={w.id}>
              <CardContent className="flex items-start gap-2 pb-4 pt-4">
                <div className="min-w-0 flex-1 text-sm wrap-anywhere">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-base font-semibold">{w.name}</span>
                    <WarrantyBadge w={w} />
                  </div>
                  <div className="text-muted-foreground">
                    {!v && <><Link to={`/vehicles/${w.vehicle_id}?tab=warranties`} className="hover:underline">{w.vehicle_name}</Link>, </>}
                    {w.record_name ? [w.record_name, w.record_date && civilDate(w.record_date)].filter(Boolean).join(", ") : "Whole vehicle"}
                  </div>
                  <div>{w.status === "expired" ? "Ended" : "Ends"} {ends(w)}</div>
                  {!w.removed && left(w) && <div className="text-muted-foreground">{left(w)} left{w.estimate && `, ${estimateText(w.estimate)}`}</div>}
                  {w.notes && <p className="mt-1 whitespace-pre-wrap">{w.notes}</p>}
                </div>
                {w.can_edit && (
                  <span className="flex shrink-0">
                    <Button variant="ghost" size="icon" aria-label={`Edit warranty ${w.name}`} onClick={() => setEdit(w)}><Pencil /></Button>
                    <Button variant="ghost" size="icon" aria-label={`Delete warranty ${w.name}`} onClick={() => remove(w)}><Trash2 /></Button>
                  </span>
                )}
              </CardContent>
            </Card>
          ))}
        </div>
      )}
      <Dialog open={edit !== null} onClose={() => setEdit(null)} title={edit === "new" ? "Add warranty" : "Edit warranty"}>
        {edit !== null && <WarrantyForm vehicle={v} warranty={edit === "new" ? undefined : edit} onSaved={() => setEdit(null)} />}
      </Dialog>
    </>
  );
}

/** For the Service and Upgrades tabs: each record's warranties and a button to add one. */
export function useRecordWarranties(vehicleId: number, link: RecordKey) {
  const shown = useShown()("warranties");
  const warranties = useWarranties(vehicleId);
  const vehicles = useVehicles();
  const vehicle = vehicles.data?.find((x) => x.id === vehicleId);
  const [adding, setAdding] = React.useState<number | null>(null);
  return {
    lines: (id: number) => (shown && warranties.data ? warranties.data : []).filter((w) => w[link] === id).map((w) => (
      <span key={w.id} className="flex items-center gap-1 text-sm text-muted-foreground">
        <ShieldCheck className="size-3.5 shrink-0" aria-hidden />
        <span className="min-w-0">{w.name}: {w.status === "expired" ? "warranty ended" : "under warranty until"} {ends(w)}</span>
      </span>
    )),
    button: (id: number) => shown && (
      <Button variant="ghost" size="icon" aria-label="Add warranty" title="Add warranty" onClick={() => setAdding(id)}><ShieldPlus /></Button>
    ),
    dialog: (
      <Dialog open={adding !== null} onClose={() => setAdding(null)} title="Add warranty">
        {adding !== null && <WarrantyForm vehicle={vehicle} preset={{ [link]: adding }} onSaved={() => setAdding(null)} />}
      </Dialog>
    ),
  };
}
