import { useServiceTypes } from "@/lib/queries";
import { STARTERS, starterEvery, starterReminder } from "./starterSchedule";
import { FormActions } from "@/components/ui/form-actions";
import * as React from "react";
import { useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import { useQueryClient } from "@tanstack/react-query";
import { applyFieldErrors, post, put } from "@/lib/api";
import { centsToInput } from "@/lib/format";
import { parseNumber, UNREADABLE_WHOLE } from "@/lib/numbers";
import { vehicleBody } from "@/lib/payloads";
import type { Vehicle } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { useMarkSaved } from "@/components/ui/dialog";
import { Checkbox, Input, Select, Textarea } from "@/components/ui/input";
import { SubmitErrors } from "@/components/ui/submit-errors";
import { ErrorBox, Field } from "@/components/ui/misc";

const schema = z.object({
  year: z.string().regex(/^(\d{4})?$/, "4-digit year"),
  make: z.string().trim().min(1, "Required").max(60),
  model: z.string().trim().min(1, "Required").max(60),
  trim: z.string().max(60),
  vin: z.string().max(17, "At most 17 characters"),
  plate: z.string().max(20),
  odometer_unit: z.enum(["mi", "km"]),
  purchase_date: z.string(),
  purchase_price: z.string().refine((s) => (parseNumber(s, "money") ?? 0) >= 0 && parseNumber(s, "money") !== undefined, "Amount like 12500.00"),
  purchase_odometer: z.string().refine((s) => (parseNumber(s, "whole") ?? 0) >= 0 && parseNumber(s, "whole") !== undefined, UNREADABLE_WHOLE),
  notes: z.string().max(4000),
  archived: z.boolean(),
});
type Values = z.infer<typeof schema>;

export function VehicleForm({ vehicle, onSaved }: { vehicle?: Vehicle; onSaved: (v: Vehicle) => void }) {
  const qc = useQueryClient();
  const markSaved = useMarkSaved();
  const [err, setErr] = React.useState<string | null>(null);
  const { register, handleSubmit, setError, watch, formState } = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: {
      year: vehicle?.year?.toString() ?? "",
      make: vehicle?.make ?? "",
      model: vehicle?.model ?? "",
      trim: vehicle?.trim ?? "",
      vin: vehicle?.vin ?? "",
      plate: vehicle?.plate ?? "",
      odometer_unit: vehicle?.odometer_unit ?? "mi",
      purchase_date: vehicle?.purchase_date ?? "",
      purchase_price: centsToInput(vehicle?.purchase_price_cents),
      purchase_odometer: vehicle?.purchase_odometer?.toString() ?? "",
      notes: vehicle?.notes ?? "",
      archived: vehicle?.archived ?? false,
    },
  });
  // A new vehicle can start with some common services scheduled. None is ticked.
  const types = useServiceTypes();
  const [starters, setStarters] = React.useState<string[]>([]);
  const [reading, setReading] = React.useState("");
  const [badReading, setBadReading] = React.useState(false);
  const unit = watch("odometer_unit");

  const submit = handleSubmit(async (v) => {
    setErr(null);
    const { body } = vehicleBody(v);
    const odometer = starters.length ? parseNumber(reading, "whole") : null;
    setBadReading(odometer === undefined);
    if (odometer === undefined) return;
    try {
      const saved = vehicle ? await put<Vehicle>(`api/vehicles/${vehicle.id}`, body) : await post<Vehicle>("api/vehicles", body);
      qc.invalidateQueries({ queryKey: ["vehicles"] });
      qc.invalidateQueries({ queryKey: ["dashboard"] });
      if (!vehicle && starters.length) {
        // The vehicle exists now, so a failure here must not offer to add it again.
        try {
          for (const s of STARTERS.filter((x) => starters.includes(x.name))) {
            await post(`api/vehicles/${saved.id}/reminders`, starterReminder(s, v.odometer_unit, odometer, types.data ?? []));
          }
        } catch {
          window.alert("The vehicle was added, but not all of the services were scheduled. Add the missing ones from its Schedule tab.");
        }
        qc.invalidateQueries({ queryKey: ["reminders"] });
      }
      markSaved();
      onSaved(saved);
    } catch (e) {
      const m = applyFieldErrors(e, setError);
      if (m) setErr(m);
    }
  });
  const e = formState.errors;
  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      {err && <ErrorBox error={new Error(err)} />}
      <div className="grid grid-cols-3 gap-3">
        <Field label="Year" htmlFor="year" error={e.year?.message}><Input id="year" inputMode="numeric" {...register("year")} /></Field>
        <Field label="Make" htmlFor="make" error={e.make?.message} className="col-span-2"><Input id="make" {...register("make")} /></Field>
      </div>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Model" htmlFor="model" error={e.model?.message}><Input id="model" {...register("model")} /></Field>
        <Field label="Trim" htmlFor="trim" error={e.trim?.message}><Input id="trim" {...register("trim")} /></Field>
      </div>
      <div className="grid grid-cols-2 gap-3">
        <Field label="VIN" htmlFor="vin" error={e.vin?.message}><Input id="vin" autoCapitalize="characters" {...register("vin")} /></Field>
        <Field label="Plate" htmlFor="plate" error={e.plate?.message}><Input id="plate" autoCapitalize="characters" {...register("plate")} /></Field>
      </div>
      <Field label="Odometer unit" htmlFor="odometer_unit" hint="What the vehicle's odometer shows.">
        <Select id="odometer_unit" {...register("odometer_unit")}><option value="mi">Miles</option><option value="km">Kilometers</option></Select>
      </Field>
      <div className="grid grid-cols-3 gap-3">
        <Field label="Purchase date" htmlFor="purchase_date"><Input id="purchase_date" type="date" {...register("purchase_date")} /></Field>
        <Field label="Price" htmlFor="purchase_price" error={e.purchase_price?.message}><Input id="purchase_price" inputMode="decimal" {...register("purchase_price")} /></Field>
        <Field label="Odometer" htmlFor="purchase_odometer" error={e.purchase_odometer?.message}><Input id="purchase_odometer" inputMode="numeric" {...register("purchase_odometer")} /></Field>
      </div>
      <Field label="Notes" htmlFor="notes"><Textarea id="notes" {...register("notes")} /></Field>
      {!vehicle && (
        <fieldset className="grid gap-2">
          <legend className="mb-1 text-sm font-medium">Schedule common services (optional)</legend>
          {STARTERS.map((s) => (
            <Checkbox key={s.name} className="min-h-11" label={`${s.name}, ${starterEvery(s, unit)}`} checked={starters.includes(s.name)}
              onChange={(ev) => setStarters((now) => (ev.target.checked ? [...now, s.name] : now.filter((x) => x !== s.name)))} />
          ))}
          {starters.length > 0 && (
            <Field label="Odometer today" htmlFor="odometer_today" error={badReading ? UNREADABLE_WHOLE : undefined} hint="Leave empty to schedule by date only. You can change any of these later.">
              <Input id="odometer_today" inputMode="numeric" value={reading} onChange={(ev) => setReading(ev.target.value)} />
            </Field>
          )}
        </fieldset>
      )}
      {vehicle && <Checkbox label="Archived (hide from lists and the fill-up screen)" {...register("archived")} />}
      <FormActions>
        <SubmitErrors errors={e} />
        <Button type="submit" disabled={formState.isSubmitting}>{vehicle ? "Save vehicle" : "Add vehicle"}</Button>
      </FormActions>
    </form>
  );
}
