import * as React from "react";
import { useForm, useWatch, type UseFormRegisterReturn } from "react-hook-form";
import { useNavigate, useSearchParams, Link } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Camera, Check, Fuel, ImagePlus, Star, X } from "lucide-react";
import { SubmitErrors } from "@/components/ui/submit-errors";
import { ApiError, applyFieldErrors, post, put, upload } from "@/lib/api";
import { shrinkPhoto } from "@/lib/photo";
import { Attachments } from "@/features/vehicles/Attachments";
import { useFuelDefaults, useVehicles, dataKeys } from "@/lib/queries";
import type { FuelLog, Vehicle } from "@/lib/types";
import { distanceLabel, fromLocalInput, moneyAmount, num, parseDecimal, toLocalInput, vehicleTitle, volumeLabel } from "@/lib/format";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox, Input, Select, Textarea } from "@/components/ui/input";
import { ALIGNED_FIELD, EmptyState, ErrorBox, Field, Loading, PageHeader } from "@/components/ui/misc";
import { useUser } from "@/features/auth/auth";

type Values = {
  vehicle_id: string;
  filled_at: string;
  odometer: string;
  trip_distance: string;
  volume: string;
  price_per_unit: string;
  total_cost: string;
  volume_unit: "gal_us" | "l";
  is_full: boolean;
  missed_previous: boolean;
  station: string;
  fuel_grade: string;
  notes: string;
};

/** One warning from the server (422, code "odometer_confirm" or "total_confirm"). */
type Warning = { field: "odometer" | "trip_distance" | "total_cost"; code: string; message: string };

/** The values the server checks look at; a confirm only covers the values it was shown for. */
function checkKey(v: Partial<Values>) {
  return [v.vehicle_id, v.filled_at, v.odometer, v.trip_distance, v.volume, v.price_per_unit, v.total_cost, v.volume_unit, v.is_full, v.missed_previous].join("|");
}

/**
 * Optional pump-receipt photo for a new fill-up. The file is held in the
 * browser and uploaded after the fill-up saves (it needs the fill-up's id).
 */
function ReceiptPicker({ file, onChange }: { file: File | null; onChange: (f: File | null) => void }) {
  const camRef = React.useRef<HTMLInputElement>(null);
  const fileRef = React.useRef<HTMLInputElement>(null);
  const [preview, setPreview] = React.useState<string | null>(null);
  React.useEffect(() => {
    if (!file || !file.type.startsWith("image/") || file.type.includes("hei")) {
      setPreview(null);
      return;
    }
    const url = URL.createObjectURL(file);
    setPreview(url);
    return () => URL.revokeObjectURL(url);
  }, [file]);
  const pick = (files: FileList | null) => {
    onChange(files?.[0] ?? null);
    if (camRef.current) camRef.current.value = "";
    if (fileRef.current) fileRef.current.value = "";
  };
  return (
    <div className="grid gap-1.5">
      <span className="text-sm font-medium">Receipt (optional)</span>
      <input ref={camRef} type="file" accept="image/*" capture="environment" hidden onChange={(e) => pick(e.target.files)} />
      <input ref={fileRef} type="file" accept="image/jpeg,image/png,image/webp,image/heic,image/heif,application/pdf" hidden onChange={(e) => pick(e.target.files)} />
      {file ? (
        <div className="flex items-center gap-3 rounded-md border p-2">
          {preview
            ? <img src={preview} alt="Receipt preview" className="size-14 rounded object-cover" />
            : <div className="grid size-14 place-items-center rounded bg-muted text-xs text-muted-foreground">{file.type === "application/pdf" ? "PDF" : "Photo"}</div>}
          <span className="min-w-0 flex-1 truncate text-sm">{file.name || "Receipt"}</span>
          <Button type="button" variant="ghost" size="icon" aria-label="Remove receipt" onClick={() => onChange(null)}><X /></Button>
        </div>
      ) : (
        <div className="grid grid-cols-2 gap-2">
          <Button type="button" variant="outline" className="min-h-11" onClick={() => camRef.current?.click()}><Camera /> Take photo</Button>
          <Button type="button" variant="outline" className="min-h-11" onClick={() => fileRef.current?.click()}><ImagePlus /> Choose file</Button>
        </div>
      )}
    </div>
  );
}

/**
 * Vehicle picker as one-tap buttons (native radios, so keyboard and screen
 * readers work). The default or last-used vehicle is preselected, so most
 * fill-ups need no tap here at all. The link below the buttons makes the
 * selected vehicle the default, or clears it.
 */
function VehiclePicker({ vehicles, register, selected, defaultId }: {
  vehicles: Vehicle[]; register: UseFormRegisterReturn; selected: number; defaultId: number | null;
}) {
  const qc = useQueryClient();
  const [busy, setBusy] = React.useState(false);
  const [err, setErr] = React.useState<unknown>(null);
  const isDefault = selected === defaultId;
  const toggleDefault = async () => {
    setBusy(true);
    setErr(null);
    try {
      await put("api/fuel/default-vehicle", { vehicle_id: isDefault ? null : selected });
      await qc.invalidateQueries({ queryKey: ["fuel-defaults"] });
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <fieldset className="grid gap-1.5">
      <legend className="mb-1.5 text-sm font-medium">Vehicle</legend>
      <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
        {vehicles.map((v) => (
          <label key={v.id} className="min-w-0 cursor-pointer" title={vehicleTitle(v)}>
            <input type="radio" value={String(v.id)} className="peer sr-only" {...register} />
            <span className="flex min-h-11 items-center justify-center gap-1 rounded-2xl border py-1.5 bg-card px-3 text-center text-sm peer-checked:border-primary peer-checked:bg-primary/10 peer-checked:font-medium peer-checked:text-primary peer-focus-visible:ring-2 peer-focus-visible:ring-ring">
              {v.id === defaultId && <Star className="size-3.5 shrink-0 fill-current" aria-label="Default" />}
              <span className="line-clamp-2 break-words">{vehicleTitle(v)}</span>
            </span>
          </label>
        ))}
      </div>
      <button type="button" onClick={toggleDefault} disabled={busy} aria-pressed={isDefault}
        className="inline-flex min-h-11 items-center gap-1.5 justify-self-start text-sm text-muted-foreground hover:text-foreground">
        <Star className={`size-4 ${isDefault ? "fill-current text-primary" : ""}`} aria-hidden />
        {isDefault ? "Default vehicle (tap to clear)" : "Always start with this vehicle"}
      </button>
      <ErrorBox error={err} />
    </fieldset>
  );
}

/** Chips for one-tap reuse of remembered values. */
function Chips({ items, onPick, selected }: { items: string[]; onPick: (v: string) => void; selected?: string }) {
  if (!items.length) return null;
  return (
    <div className="flex flex-wrap gap-2">
      {items.slice(0, 8).map((s) => (
        <button key={s} type="button" onClick={() => onPick(s)}
          className={`rounded-full border px-3 py-1.5 text-sm ${selected?.toLowerCase() === s.toLowerCase() ? "border-primary bg-primary/10 text-primary" : "bg-card hover:bg-accent"}`}>
          {s}
        </button>
      ))}
    </div>
  );
}

export function FillUpPage() {
  const vehicles = useVehicles();
  const defaults = useFuelDefaults();
  const [params] = useSearchParams();
  if (vehicles.isLoading || defaults.isLoading) return <Loading />;
  if (vehicles.error || defaults.error) return <ErrorBox error={vehicles.error ?? defaults.error} />;
  // Only vehicles the caller can log on (their own, or shared with log access).
  const active = (vehicles.data ?? []).filter((v) => !v.archived && v.access !== "view");
  if (!active.length) {
    return (
      <EmptyState icon={<Fuel className="size-8" />} title="Add a vehicle first">
        <Button asChild className="mt-2"><Link to="/vehicles?new=1">Add vehicle</Link></Button>
      </EmptyState>
    );
  }
  // A vehicle named in the link (from that vehicle's page) wins, then the
  // chosen default, then whichever was filled up last.
  const preferred = Number(params.get("vehicle")) || defaults.data!.default_vehicle_id || defaults.data!.last_vehicle_id || active[0].id;
  return <FuelForm vehicleId={active.some((v) => v.id === preferred) ? preferred : active[0].id} />;
}

/** Fill-up form, used full-page (new) and in a dialog (edit). */
export function FuelForm({ vehicleId, existing, onSaved }: { vehicleId: number; existing?: FuelLog; onSaved?: () => void }) {
  const user = useUser();
  const vehicles = useVehicles();
  const defaults = useFuelDefaults();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [err, setErr] = React.useState<string | null>(null);
  const [warnings, setWarnings] = React.useState<{ key: string; list: Warning[] } | null>(null);
  const [receipt, setReceipt] = React.useState<File | null>(null);
  const trip = user.fuel_tracking === "trip";

  const { register, handleSubmit, getValues, setValue, setError, clearErrors, getFieldState, control, formState } = useForm<Values>({
    defaultValues: existing
      ? {
          vehicle_id: String(existing.vehicle_id),
          filled_at: toLocalInput(existing.filled_at),
          odometer: existing.odometer?.toString() ?? "",
          trip_distance: existing.trip_distance?.toString() ?? "",
          volume: existing.volume.toString(),
          price_per_unit: existing.price_per_unit.toString(),
          total_cost: existing.total_cost.toFixed(2),
          volume_unit: existing.volume_unit,
          is_full: existing.is_full,
          missed_previous: existing.missed_previous,
          station: existing.station ?? "",
          fuel_grade: existing.fuel_grade ?? "",
          notes: existing.notes ?? "",
        }
      : {
          vehicle_id: String(vehicleId),
          filled_at: toLocalInput(Math.floor(Date.now() / 1000)),
          volume_unit: user.volume_unit,
          is_full: true,
          missed_previous: false,
          station: defaults.data?.stations[0]?.name ?? "",
          fuel_grade: defaults.data?.vehicles.find((v) => v.vehicle_id === vehicleId)?.last_fuel_grade ?? "",
        },
  });

  // When an existing fill-up's volume or total is corrected, the stored price
  // is stale: work it out again, unless the price was typed in this edit.
  const priceTyped = React.useRef(false);
  const [repriced, setRepriced] = React.useState(false);
  const reprice = () => {
    if (!existing || priceTyped.current) return;
    const volume = parseDecimal(getValues("volume")), total = parseDecimal(getValues("total_cost"));
    if (!volume || !total || volume < 0 || total < 0) return;
    const unchanged = volume === existing.volume && total === existing.total_cost;
    setValue("price_per_unit", unchanged ? existing.price_per_unit.toString() : String(Number((total / volume).toFixed(3))));
    setRepriced(!unchanged);
  };

  const w = useWatch({ control });
  const activeVehicles = vehicles.data?.filter((v) => !v.archived && v.access !== "view") ?? [];
  const vid = Number(w.vehicle_id);
  const veh = vehicles.data?.find((v) => v.id === vid);
  const prev = defaults.data?.vehicles.find((v) => v.vehicle_id === vid);
  const unit = veh?.odometer_unit ?? "mi";

  // Live preview of the third value, mirroring the server's "any two of three".
  const vol = parseDecimal(w.volume), price = parseDecimal(w.price_per_unit), total = parseDecimal(w.total_cost);
  let preview = "";
  if (vol && price && total === undefined) preview = `Total ≈ ${moneyAmount(vol * price, user.currency)}`;
  else if (vol && total && price === undefined) preview = `Price ≈ ${moneyAmount(total / vol, user.currency, 3)}/${volumeLabel(w.volume_unit ?? "gal_us")}`;
  else if (price && total && vol === undefined) preview = `Volume ≈ ${num(total / price, 3)} ${volumeLabel(w.volume_unit ?? "gal_us")}`;
  const odo = parseDecimal(w.odometer);
  const sinceLast = odo !== undefined && prev?.last_odometer != null && !existing ? odo - prev.last_odometer : undefined;

  // Grade follows the chosen vehicle on a new fill-up, unless typed by hand.
  const lastGrade = prev?.last_fuel_grade ?? "";
  React.useEffect(() => {
    if (!existing && !getFieldState("fuel_grade").isDirty) setValue("fuel_grade", lastGrade);
  }, [vid, lastGrade, existing, getFieldState, setValue]);

  // Warnings apply to the values they were raised for; editing those hides "Save anyway".
  const key = checkKey(w);
  const showConfirm = warnings !== null && warnings.key === key;
  React.useEffect(() => {
    if (warnings && warnings.key !== key) {
      setWarnings(null);
      clearErrors(["odometer", "trip_distance"]);
    }
  }, [key, warnings, clearErrors]);

  const save = async (v: Values, confirmed: Warning[]) => {
    setErr(null);
    const body = {
      filled_at: fromLocalInput(v.filled_at),
      odometer: v.odometer.trim() === "" ? null : Math.round(Number(v.odometer)),
      trip_distance: parseDecimal(v.trip_distance) ?? null,
      volume: parseDecimal(v.volume) ?? null,
      price_per_unit: parseDecimal(v.price_per_unit) ?? null,
      total_cost: parseDecimal(v.total_cost) ?? null,
      volume_unit: v.volume_unit,
      is_full: v.is_full,
      missed_previous: v.missed_previous,
      station: v.station || null,
      fuel_grade: v.fuel_grade || null,
      notes: v.notes || null,
      ...(confirmed.some((x) => x.field !== "total_cost") ? { confirm_odometer: true } : {}),
      ...(confirmed.some((x) => x.field === "total_cost") ? { confirm_total: true } : {}),
    };
    try {
      let receiptFailed = false;
      if (existing) {
        await put(`api/fuel/${existing.id}`, body);
      } else {
        const res = await post<{ log: FuelLog }>(`api/vehicles/${v.vehicle_id}/fuel`, body);
        if (receipt) {
          // The fill-up is saved either way; a failed upload is reported on
          // the next screen and can be retried from the fill-up's edit view.
          try {
            const fd = new FormData();
            fd.append("kind", "receipt");
            fd.append("fuel_log_id", String(res.log.id));
            fd.append("file", await shrinkPhoto(receipt));
            await upload(`api/vehicles/${v.vehicle_id}/attachments`, fd);
          } catch {
            receiptFailed = true;
          }
        }
      }
      setWarnings(null);
      dataKeys.forEach((k) => qc.invalidateQueries({ queryKey: [k] }));
      if (onSaved) onSaved();
      else navigate(`/vehicles/${v.vehicle_id}?tab=fuel&saved=1${receiptFailed ? "&receipt=failed" : ""}`);
    } catch (e) {
      if (e instanceof ApiError && (e.code === "odometer_confirm" || e.code === "total_confirm") && Array.isArray(e.data?.warnings)) {
        const list = e.data.warnings as Warning[];
        setWarnings({ key: checkKey(v), list });
        for (const f of new Set(list.map((x) => x.field))) setError(f, { message: f === "total_cost" ? "Check the total" : "Check this reading" });
        return;
      }
      const m = applyFieldErrors(e, setError);
      if (m) setErr(m);
    }
  };
  const submit = handleSubmit((v) => save(v, []));
  const confirmSave = handleSubmit((v) => save(v, warnings?.list ?? []));

  const e = formState.errors;
  const numeric = { inputMode: "decimal" as const, autoComplete: "off", enterKeyHint: "next" as const };
  const form = (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      {err && <ErrorBox error={new Error(err)} />}

      {!existing && activeVehicles.length > 1 && <VehiclePicker vehicles={activeVehicles} register={register("vehicle_id")} selected={vid} defaultId={defaults.data?.default_vehicle_id ?? null} />}

      <div className="grid grid-cols-2 gap-3">
        {!trip || existing?.odometer != null ? (
          <Field label={`Odometer (${distanceLabel(unit)})`} htmlFor="odometer" error={e.odometer?.message}
            hint={prev?.last_odometer != null ? (
              sinceLast !== undefined && sinceLast < 0
                ? <span className="font-medium text-foreground"><AlertTriangle className="mr-1 inline size-3.5 text-warning" aria-hidden />Lower than the last reading ({num(prev.last_odometer)})</span>
                : `Last: ${num(prev.last_odometer)}${sinceLast !== undefined && sinceLast > 0 ? ` (+${num(sinceLast)})` : ""}`
            ) : undefined}>
            <Input id="odometer" inputMode="numeric" pattern="[0-9]*" autoComplete="off" autoFocus={!existing && !trip} {...register("odometer")} />
          </Field>
        ) : null}
        {(trip || existing?.trip_distance != null) && (
          <Field label={`Trip distance (${distanceLabel(unit)})`} htmlFor="trip_distance" error={e.trip_distance?.message} hint="Trip meter since last fill-up">
            <Input id="trip_distance" {...numeric} autoFocus={!existing && trip} {...register("trip_distance")} />
          </Field>
        )}
        {trip && !existing && (
          <Field label={`Odometer (optional)`} htmlFor="odometer" error={e.odometer?.message}>
            <Input id="odometer" inputMode="numeric" pattern="[0-9]*" autoComplete="off" {...register("odometer")} />
          </Field>
        )}
      </div>

      <div className="grid grid-cols-3 gap-3">
        <Field label={`Volume (${volumeLabel(w.volume_unit ?? "gal_us")})`} htmlFor="volume" error={e.volume?.message} className={ALIGNED_FIELD}>
          <Input id="volume" {...numeric} {...register("volume", { onChange: reprice })} />
        </Field>
        <Field label={`Price per ${w.volume_unit === "l" ? "liter" : "gallon"}`} htmlFor="price_per_unit" error={e.price_per_unit?.message} className={ALIGNED_FIELD}>
          <Input id="price_per_unit" {...numeric} placeholder={prev?.last_price_per_unit?.toFixed(3)} {...register("price_per_unit", { onChange: () => { priceTyped.current = true; setRepriced(false); } })} />
        </Field>
        <Field label="Total" htmlFor="total_cost" error={e.total_cost?.message} className={ALIGNED_FIELD}>
          <Input id="total_cost" {...numeric} {...register("total_cost", { onChange: reprice })} />
        </Field>
      </div>
      <p className="-mt-2 text-xs text-muted-foreground">{repriced ? "Price worked out from volume and total." : "Enter any two; the third is calculated."} {preview && <strong className="text-foreground">{preview}</strong>}</p>

      <div className="grid gap-3 rounded-md border p-3">
        <Checkbox label="Filled the tank completely" {...register("is_full")} />
        <Checkbox label="I missed logging the previous fill-up" {...register("missed_previous")} />
      </div>

      <Field label="Station (optional)" htmlFor="station" error={e.station?.message}>
        <Input id="station" autoComplete="off" list="stations" placeholder="Type or tap a recent one" {...register("station")} />
        <datalist id="stations">{defaults.data?.stations.map((s) => <option key={s.id} value={s.name} />)}</datalist>
        <Chips items={defaults.data?.stations.map((s) => s.name) ?? []} selected={w.station} onPick={(s) => setValue("station", s)} />
      </Field>

      <Field label="Fuel grade / quality (optional)" htmlFor="fuel_grade" error={e.fuel_grade?.message}>
        <Input id="fuel_grade" autoComplete="off" list="grades" placeholder="e.g. 87, Premium, E85" {...register("fuel_grade")} />
        <datalist id="grades">{defaults.data?.grades.map((s) => <option key={s.id} value={s.name} />)}</datalist>
        <Chips items={defaults.data?.grades.map((s) => s.name) ?? []} selected={w.fuel_grade} onPick={(s) => setValue("fuel_grade", s)} />
      </Field>

      {!existing && <ReceiptPicker file={receipt} onChange={setReceipt} />}

      <details className="rounded-md border p-3">
        <summary className="cursor-pointer text-sm font-medium">More: date, units, notes</summary>
        <div className="mt-3 grid gap-3">
          <Field label="Date & time" htmlFor="filled_at">
            <Input id="filled_at" type="datetime-local" {...register("filled_at")} />
          </Field>
          <Field label="Volume unit" htmlFor="volume_unit">
            <Select id="volume_unit" {...register("volume_unit")}>
              <option value="gal_us">US gallons</option>
              <option value="l">Liters</option>
            </Select>
          </Field>
          <Field label="Notes" htmlFor="notes"><Textarea id="notes" {...register("notes")} /></Field>
        </div>
      </details>

      {!showConfirm && <SubmitErrors errors={e} />}

      {showConfirm ? (
        <div className="grid gap-3 rounded-md border border-warning/60 bg-warning/10 p-3" role="alert">
          <div className="flex gap-2 text-sm">
            <AlertTriangle className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden />
            <div className="grid gap-1.5">
              <p className="font-medium">Double-check this fill-up</p>
              {warnings!.list.map((x) => <p key={x.code}>{x.message}</p>)}
            </div>
          </div>
          <div className="grid grid-cols-2 gap-2">
            <Button type="button" variant="outline" size="lg" onClick={() => document.getElementById(warnings!.list[0].field)?.focus()}>Fix it</Button>
            <Button type="button" size="lg" disabled={formState.isSubmitting} onClick={confirmSave}>Save anyway</Button>
          </div>
        </div>
      ) : (
        <Button type="submit" size="lg" disabled={formState.isSubmitting} className="w-full">
          <Check /> {existing ? "Save changes" : "Save fill-up"}
        </Button>
      )}
    </form>
  );

  if (existing) {
    return (
      <>
        {form}
        <div className="mt-4 grid gap-2 border-t pt-4">
          <span className="text-sm font-medium">Receipt</span>
          <Attachments vehicleId={existing.vehicle_id} fuelLogId={existing.id} kind="receipt" canUpload={existing.can_edit !== false} />
        </div>
      </>
    );
  }
  return (
    <div className="mx-auto max-w-lg">
      <PageHeader title="Add fill-up" description={veh ? vehicleTitle(veh) : undefined} />
      <Card><CardContent className="pt-4">{form}</CardContent></Card>
    </div>
  );
}
