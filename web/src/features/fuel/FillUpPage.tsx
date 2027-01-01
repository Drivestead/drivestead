import { loadError } from "@/lib/loadError";
import { PageTitle } from "@/components/ui/page-title";
import * as React from "react";
import { useForm, useWatch, type UseFormRegisterReturn } from "react-hook-form";
import { useNavigate, useSearchParams, Link } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Camera, Fuel, ImagePlus, Star, X } from "lucide-react";
import { SubmitErrors } from "@/components/ui/submit-errors";
import { ApiError, applyFieldErrors, post, put, upload } from "@/lib/api";
import { shrinkPhoto } from "@/lib/photo";
import { Attachments } from "@/features/vehicles/Attachments";
import { useFuel, useFuelDefaults, useVehicles, dataKeys } from "@/lib/queries";
import type { FuelLog, Vehicle } from "@/lib/types";
import { distanceLabel, economyLabel, economyOf, fromLocalInput, moneyAmount, num, shortNames, toLocalInput, vehicleTitle } from "@/lib/format";
import { Button } from "@/components/ui/button";
import { Checkbox, Input, Select, Textarea } from "@/components/ui/input";
import { ALIGNED_FIELD, Band, EmptyState, ErrorBox, Field, Loading } from "@/components/ui/misc";
import { useUser } from "@/features/auth/auth";
import { LeaveGuard } from "@/lib/leave";
import { parseNumber, type NumberKind } from "@/lib/numbers";
import { fillUpBody } from "@/lib/payloads";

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
  unusual_tank: boolean;
  station: string;
  fuel_grade: string;
  notes: string;
};

/** For the live preview; the save reports what can't be read. */
const typed = (s: string | undefined, kind: NumberKind) => parseNumber(s, kind) ?? undefined;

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

/** Makes the selected vehicle the default, or clears it. */
function DefaultToggle({ selected, defaultId }: { selected: number; defaultId: number | null }) {
  const qc = useQueryClient();
  const [busy, setBusy] = React.useState(false);
  const [err, setErr] = React.useState<unknown>(null);
  const isDefault = selected === defaultId;
  const toggle = async () => {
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
    <>
      <button type="button" onClick={toggle} disabled={busy} aria-pressed={isDefault}
        className="inline-flex min-h-11 items-center gap-1.5 text-sm text-muted-foreground hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring">
        <Star className={`size-4 ${isDefault ? "fill-current text-foreground" : ""}`} aria-hidden />
        {isDefault ? "Default vehicle (tap to clear)" : "Always start with this vehicle"}
      </button>
      <ErrorBox error={err} />
    </>
  );
}

/**
 * Vehicle picker as one-tap buttons (native radios, so keyboard and screen
 * readers work). The default or last-used vehicle is preselected, so most
 * fill-ups need no tap here at all.
 */
function VehiclePicker({ vehicles, register, selected, defaultId }: {
  vehicles: Vehicle[]; register: UseFormRegisterReturn; selected: number; defaultId: number | null;
}) {
  const names = shortNames(vehicles);
  if (vehicles.length === 1) return <p className="pb-3 text-muted-foreground">{vehicleTitle(vehicles[0])}</p>;
  // Past this many, buttons would push the form off a phone's screen.
  if (vehicles.length > 6) {
    return (
      <>
        <Select aria-label="Vehicle" className="max-w-md" {...register}>
          {vehicles.map((v) => <option key={v.id} value={v.id}>{vehicleTitle(v)}{v.id === defaultId ? " (default)" : ""}</option>)}
        </Select>
        <DefaultToggle selected={selected} defaultId={defaultId} />
      </>
    );
  }
  return (
    <>
      <fieldset>
        <legend className="sr-only">Vehicle</legend>
        <div className="grid-pair grid gap-2 sm:grid-cols-2">
          {vehicles.map((v) => (
            <label key={v.id} className="min-w-0" title={vehicleTitle(v)}>
              <input type="radio" value={String(v.id)} className="peer sr-only" {...register} />
              <span className="flex h-full min-h-12 items-center justify-center gap-1 rounded-md border border-input px-2 py-1.5 text-center font-medium peer-checked:border-primary peer-checked:bg-primary peer-checked:text-primary-foreground peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-ring">
                {v.id === defaultId && <Star className="size-3.5 shrink-0 fill-current" aria-label="Default" />}
                <span className="line-clamp-2 wrap-anywhere">{names.get(v.id)}</span>
              </span>
            </label>
          ))}
        </div>
      </fieldset>
      <DefaultToggle selected={selected} defaultId={defaultId} />
    </>
  );
}

/** Chips for one-tap reuse of remembered values. */
function Chips({ items, onPick, selected }: { items: string[]; onPick: (v: string) => void; selected?: string }) {
  if (!items.length) return null;
  return (
    <div className="flex flex-wrap gap-2">
      {items.slice(0, 8).map((s) => (
        <button key={s} type="button" aria-pressed={selected?.toLowerCase() === s.toLowerCase()} onClick={() => onPick(s)}
          className={`rounded-md border px-3 py-1.5 text-sm ${selected?.toLowerCase() === s.toLowerCase() ? "border-primary bg-primary text-primary-foreground" : "border-input hover:bg-accent"}`}>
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
  if (loadError(vehicles) || loadError(defaults)) return <ErrorBox error={loadError(vehicles) ?? loadError(defaults)} />;
  // Only vehicles the caller can log on (their own, or shared with log access).
  const active = (vehicles.data ?? []).filter((v) => !v.archived && v.access !== "view");
  if (!active.length) {
    const seen = (vehicles.data ?? []).filter((v) => !v.archived);
    if (seen.length) {
      return (
        <EmptyState icon={<Fuel className="size-8" />} title="You can't log fill-ups yet">
          {seen.length === 1 ? `${vehicleTitle(seen[0])} is` : "The vehicles you can see are"} shared with you to view only. The owner or an admin can let you log.
          <div><Button asChild variant="outline" className="mt-3"><Link to={seen.length === 1 ? `/vehicles/${seen[0].id}` : "/vehicles"}>{seen.length === 1 ? "Open vehicle" : "See vehicles"}</Link></Button></div>
        </EmptyState>
      );
    }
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
  const [more, setMore] = React.useState(!!existing);
  const [params] = useSearchParams();
  const fromVehicle = Number(params.get("vehicle")) || null;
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
          unusual_tank: existing.unusual_tank,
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
          unusual_tank: false,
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
    const volume = typed(getValues("volume"), "decimal"), total = typed(getValues("total_cost"), "money");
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
  const lastPrice = prev?.last_price_per_unit?.toFixed(3);

  // Live preview of the third value, mirroring the server's "any two of three".
  // It shows in the box left empty, and is read out from the hint.
  const vol = typed(w.volume, "decimal"), price = typed(w.price_per_unit, "decimal"), total = typed(w.total_cost, "money");
  const worked = {
    volume: price && total && vol === undefined ? (total / price).toFixed(3) : undefined,
    price: vol && total && price === undefined ? (total / vol).toFixed(3) : undefined,
    total: vol && price && total === undefined ? (vol * price).toFixed(2) : undefined,
  };
  const volumeName = w.volume_unit === "l" ? "liter" : "gallon";
  const preview = worked.total ? `Total: about ${moneyAmount(Number(worked.total), user.currency)}`
    : worked.price ? `Price per ${volumeName}: about ${moneyAmount(Number(worked.price), user.currency, 3)}`
    : worked.volume ? `Volume: about ${num(Number(worked.volume), 3)} ${volumeName}s` : "";
  const odo = typed(w.odometer, "whole");
  const sinceLast = odo !== undefined && prev?.last_odometer != null && !existing ? odo - prev.last_odometer : undefined;

  // The economy this fill-up will show, when the one before it allows it: both
  // full, nothing missed, and a reading or trip to measure from.
  const log = useFuel(vid);
  const last = existing ? undefined : log.data?.logs[0];
  const driven = typed(w.trip_distance, "distance") ?? (odo !== undefined && last?.odometer != null ? odo - last.odometer : undefined);
  const volume = vol ?? (total && price ? total / price : undefined);
  const economy = driven && driven > 0 && volume && last?.is_full && w.is_full && !w.missed_previous
    ? economyOf(driven, unit, volume, w.volume_unit ?? "gal_us", user.economy_unit) : undefined;
  const amount = total ?? (vol && price ? vol * price : undefined);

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

  // The warning replaces the Save button that had the focus, and can appear out of view.
  const warningRef = React.useRef<HTMLDivElement>(null);
  React.useEffect(() => {
    if (!showConfirm) return;
    warningRef.current?.focus({ preventScroll: true });
    warningRef.current?.scrollIntoView({ block: "nearest" });
  }, [showConfirm]);

  const save = async (v: Values, confirmed: Warning[]) => {
    setErr(null);
    const read = fillUpBody(v, fromLocalInput(v.filled_at));
    const bad = Object.entries(read.errors);
    if (bad.length) {
      for (const [k, message] of bad) setError(k as keyof Values, { message });
      return;
    }
    // The server asks the same; said here with the names on the fields.
    if ([v.volume, v.price_per_unit, v.total_cost].filter((x) => x?.trim()).length < 2) {
      const unitName = v.volume_unit === "l" ? "liter" : "gallon";
      setErr(`Enter at least two of ${unitName}s, price per ${unitName} and total`);
      return;
    }
    const body = {
      ...read.body,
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
      savedRef.current = true;
      unsavedRef.current = false;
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

  // A new fill-up is its own page: ask before a link or the back gesture
  // throws away what was typed. Picking a vehicle or station alone doesn't count.
  const unsaved = !existing && (!!receipt || [w.odometer, w.trip_distance, w.volume, w.price_per_unit, w.total_cost, w.notes].some((x) => !!x));
  const unsavedRef = React.useRef(false);
  const savedRef = React.useRef(false);
  unsavedRef.current = unsaved && !savedRef.current;

  const e = formState.errors;
  const numeric = { inputMode: "decimal" as const, autoComplete: "off", enterKeyHint: "next" as const };
  // Fields under "More" can't be seen while it is closed, so a problem there opens it.
  const hiddenError = !!(e.filled_at || e.station || e.fuel_grade || e.notes || e.volume_unit);
  const stations = defaults.data?.stations.map((s) => s.name) ?? [];
  const odometerHint = prev?.last_odometer != null && (sinceLast !== undefined && sinceLast < 0
    ? <span className="font-medium text-warning"><AlertTriangle className="mr-1 inline size-4" aria-hidden />Lower than the last reading ({num(prev.last_odometer)})</span>
    : `Last: ${num(prev.last_odometer)}${sinceLast ? ` (+${num(sinceLast)})` : ""}`);

  const odometerField = (
    <Field label={trip && !existing ? "Odometer (optional)" : `Odometer (${distanceLabel(unit)})`} htmlFor="odometer" error={e.odometer?.message} hint={odometerHint || undefined}>
      <Input id="odometer" inputMode="numeric" pattern="[0-9]*" autoComplete="off" autoFocus={!existing && !trip} {...register("odometer")} />
    </Field>
  );
  const stationField = (
    <Field label="Station (optional)" htmlFor="station" error={e.station?.message}>
      <Input id="station" autoComplete="off" list="stations" {...register("station")} />
      <datalist id="stations">{stations.map((s) => <option key={s} value={s} />)}</datalist>
    </Field>
  );
  const fields = (
    <>
      {err && <ErrorBox error={new Error(err)} />}

      {(trip || existing?.trip_distance != null) && (
        <Field label={`Trip distance (${distanceLabel(unit)})`} htmlFor="trip_distance" error={e.trip_distance?.message} hint="Trip meter since last fill-up">
          <Input id="trip_distance" {...numeric} autoFocus={!existing && trip} {...register("trip_distance")} />
        </Field>
      )}
      {(!trip || !existing || existing.odometer != null) && odometerField}

      <div className="grid-pair grid gap-3">
        <Field label={w.volume_unit === "l" ? "Liters" : "Gallons"} htmlFor="volume" error={e.volume?.message} className={ALIGNED_FIELD}>
          <Input id="volume" {...numeric} placeholder={worked.volume} {...register("volume", { onChange: reprice })} />
        </Field>
        <Field label={`Price per ${volumeName}`} htmlFor="price_per_unit" error={e.price_per_unit?.message} className={ALIGNED_FIELD}
          hint={!existing && !w.price_per_unit && lastPrice ? (
            <button type="button" className="min-h-9 text-left underline underline-offset-4" onClick={() => {
              priceTyped.current = true;
              setValue("price_per_unit", lastPrice, { shouldDirty: true });
            }}>Use last: {lastPrice}</button>
          ) : undefined}>
          <Input id="price_per_unit" {...numeric} placeholder={worked.price} {...register("price_per_unit", { onChange: () => { priceTyped.current = true; setRepriced(false); } })} />
        </Field>
      </div>
      <Field label="Total" htmlFor="total_cost" error={e.total_cost?.message}
        hint={<>{repriced ? "Price worked out from volume and total." : "Enter any two of these. The third is worked out."} <span className="sr-only" aria-live="polite">{preview}</span></>}>
        <Input id="total_cost" {...numeric} placeholder={worked.total} {...register("total_cost", { onChange: reprice })} />
      </Field>

      <Checkbox className="min-h-11" label="Filled the tank completely" {...register("is_full")} />

      {stations.length > 0 ? (
        <fieldset>
          <legend className="mb-2 text-sm font-medium">Station</legend>
          <Chips items={stations} selected={w.station} onPick={(s) => setValue("station", w.station?.toLowerCase() === s.toLowerCase() ? "" : s)} />
        </fieldset>
      ) : stationField}

      {!existing && <ReceiptPicker file={receipt} onChange={setReceipt} />}

      <details className="border-t pt-1" open={more || hiddenError} onToggle={(ev) => setMore(ev.currentTarget.open)}>
        <summary className="py-3 font-medium">
          {stations.length > 0 ? "Date, grade, other station, units, notes" : "Date, grade, units, notes"}
        </summary>
        <div className="mt-1 grid gap-4 pb-2">
          <Checkbox className="min-h-11" label="I missed logging the previous fill-up" {...register("missed_previous")} />
          <Checkbox className="min-h-11" label="Unusual tank, such as towing (leave it out of the economy drop alert)" {...register("unusual_tank")} />
          <Field label="Date and time" htmlFor="filled_at" error={e.filled_at?.message}>
            <Input id="filled_at" type="datetime-local" {...register("filled_at")} />
          </Field>
          {stations.length > 0 && stationField}
          <Field label="Fuel grade (optional)" htmlFor="fuel_grade" error={e.fuel_grade?.message}>
            <Input id="fuel_grade" autoComplete="off" list="grades" placeholder="e.g. 87, Premium, E85" {...register("fuel_grade")} />
            <datalist id="grades">{defaults.data?.grades.map((s) => <option key={s.id} value={s.name} />)}</datalist>
            <Chips items={defaults.data?.grades.map((s) => s.name) ?? []} selected={w.fuel_grade} onPick={(s) => setValue("fuel_grade", s, { shouldDirty: true })} />
          </Field>
          <Field label="Volume unit" htmlFor="volume_unit" error={e.volume_unit?.message}>
            <Select id="volume_unit" {...register("volume_unit")}>
              <option value="gal_us">US gallons</option>
              <option value="l">Liters</option>
            </Select>
          </Field>
          <Field label="Notes" htmlFor="notes" error={e.notes?.message}><Textarea id="notes" {...register("notes")} /></Field>
        </div>
      </details>

      {!showConfirm && <SubmitErrors errors={e} />}
    </>
  );
  const saveButtons = showConfirm ? (
    <div ref={warningRef} tabIndex={-1} role="alert" className="save-warning grid gap-3 outline-none">
      <div className="flex gap-2">
        <AlertTriangle className="mt-1 size-4 shrink-0 text-warning" aria-hidden />
        <div>{warnings!.list.map((x) => <p key={x.code} className="font-medium">{x.message}</p>)}</div>
      </div>
      <div className="grid grid-cols-2 gap-3">
        <Button variant="outline" size="lg" onClick={() => document.getElementById(warnings!.list[0].field)?.focus()}>Fix it</Button>
        <Button size="lg" disabled={formState.isSubmitting} onClick={confirmSave}>Save anyway</Button>
      </div>
    </div>
  ) : (
    <Button type="submit" size="lg" disabled={formState.isSubmitting} className="w-full">
      {existing ? "Save changes" : `Save fill-up${amount ? `, ${moneyAmount(amount, user.currency)}` : ""}`}
    </Button>
  );

  if (existing) {
    return (
      <>
        <form onSubmit={submit} className="grid gap-4" noValidate>{fields}{saveButtons}</form>
        <div className="mt-4 grid gap-2 border-t pt-4">
          <span className="text-sm font-medium">Receipt</span>
          <Attachments vehicleId={existing.vehicle_id} fuelLogId={existing.id} kind="receipt" canUpload={existing.can_edit !== false} />
        </div>
      </>
    );
  }
  return (
    <form onSubmit={submit} className="fill-up max-lg:-mb-28 max-lg:flex max-lg:min-h-[calc(100dvh-4.5rem)] max-lg:flex-col" noValidate>
      {unsaved && <LeaveGuard dirty={unsavedRef} />}
      <Band>
        <div className="mx-auto max-w-lg">
          <div className="flex items-center justify-between md:mb-2 md:pt-2">
            <PageTitle className="text-2xl font-semibold">Fill-up</PageTitle>
            <Link to={fromVehicle ? `/vehicles/${fromVehicle}` : "/"} className="inline-flex min-h-11 items-center underline underline-offset-4">Cancel</Link>
          </div>
          <VehiclePicker vehicles={activeVehicles} register={register("vehicle_id")} selected={vid} defaultId={defaults.data?.default_vehicle_id ?? null} />
        </div>
      </Band>
      <div className="mx-auto grid w-full max-w-lg gap-4 pb-4">{fields}</div>
      {/* Stays at the bottom of a phone's screen, where it takes the place of the
          bottom bar. Sticky, not fixed: the form can always scroll clear of it,
          however tall a warning makes it. */}
      <div className="max-lg:sticky max-lg:bottom-0 max-lg:z-30 max-lg:-mx-4 max-lg:mt-auto max-lg:border-t max-lg:bg-background max-lg:px-4 max-lg:pb-[max(env(safe-area-inset-bottom),0.75rem)] max-lg:pt-3">
        <div className="mx-auto max-w-lg">
          {!showConfirm && driven != null && driven > 0 && (
            <p className="mb-2 text-center tabular-nums" aria-live="polite">
              {num(driven)} {distanceLabel(unit)} since last time{economy !== undefined && `, ${num(economy, 1)} ${economyLabel(user.economy_unit)}`}
            </p>
          )}
          {saveButtons}
        </div>
      </div>
    </form>
  );
}
