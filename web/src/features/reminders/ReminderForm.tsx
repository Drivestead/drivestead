import * as React from "react";
import { useForm } from "react-hook-form";
import { useQueryClient } from "@tanstack/react-query";
import { applyFieldErrors, post, put } from "@/lib/api";
import { useServiceTypes, useVehicles, dataKeys } from "@/lib/queries";
import { distanceLabel, vehicleTitle } from "@/lib/format";
import type { Reminder } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Input, Select, Textarea } from "@/components/ui/input";
import { SubmitErrors } from "@/components/ui/submit-errors";
import { ErrorBox, Field } from "@/components/ui/misc";

type Values = {
  vehicle_id: string; title: string; service_type_id: string; due_mode: Reminder["due_mode"];
  due_odometer: string; due_date: string; interval_distance: string; interval_months: string; notes: string;
};
const optInt = (s: string) => (s.trim() === "" ? null : Math.round(Number(s)));

/** A scheduled (required) service: due by mileage, date, or whichever comes first. */
export function ReminderForm({ vehicleId, reminder, onSaved }: { vehicleId?: number; reminder?: Reminder; onSaved: () => void }) {
  const qc = useQueryClient();
  const types = useServiceTypes();
  const vehicles = useVehicles();
  const [err, setErr] = React.useState<string | null>(null);
  const { register, handleSubmit, setError, watch, setValue, formState } = useForm<Values>({
    defaultValues: {
      vehicle_id: String(reminder?.vehicle_id ?? vehicleId ?? ""),
      title: reminder?.title ?? "", service_type_id: reminder?.service_type_id?.toString() ?? "",
      due_mode: reminder?.due_mode ?? "either", due_odometer: reminder?.due_odometer?.toString() ?? "",
      due_date: reminder?.due_date ?? "", interval_distance: reminder?.interval_distance?.toString() ?? "",
      interval_months: reminder?.interval_months?.toString() ?? "", notes: reminder?.notes ?? "",
    },
  });
  const mode = watch("due_mode");
  const vid = Number(watch("vehicle_id"));
  const veh = vehicles.data?.find((v) => v.id === vid);
  const unit = distanceLabel(veh?.odometer_unit ?? "mi");

  const submit = handleSubmit(async (v) => {
    setErr(null);
    const body = {
      title: v.title, service_type_id: v.service_type_id ? Number(v.service_type_id) : null, due_mode: v.due_mode,
      due_odometer: optInt(v.due_odometer), due_date: v.due_date || null,
      interval_distance: optInt(v.interval_distance), interval_months: optInt(v.interval_months),
      notes: v.notes.trim() || null, completed: reminder?.completed ?? false,
    };
    try {
      if (reminder) await put(`api/reminders/${reminder.id}`, body);
      else await post(`api/vehicles/${v.vehicle_id}/reminders`, body);
      dataKeys.forEach((k) => qc.invalidateQueries({ queryKey: [k] }));
      onSaved();
    } catch (e) {
      const m = applyFieldErrors(e, setError);
      if (m) setErr(m);
    }
  });
  const e = formState.errors;
  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      {err && <ErrorBox error={new Error(err)} />}
      {!vehicleId && !reminder && (
        <Field label="Vehicle" htmlFor="vehicle_id" error={e.vehicle_id?.message}>
          <Select id="vehicle_id" {...register("vehicle_id", { required: "Choose a vehicle" })}>
            <option value="">Choose…</option>
            {vehicles.data?.filter((x) => !x.archived && x.access === "owner").map((x) => <option key={x.id} value={x.id}>{vehicleTitle(x)}</option>)}
          </Select>
        </Field>
      )}
      <Field label="Linked service type" htmlFor="service_type_id" hint="Logging this service type completes the reminder and schedules the next one.">
        <Select id="service_type_id" {...register("service_type_id", {
          onChange: (ev) => {
            const t = types.data?.find((x) => String(x.id) === ev.target.value);
            if (t && !watch("title")) setValue("title", t.name);
          },
        })}>
          <option value="">None</option>
          {types.data?.filter((t) => !t.archived).map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
        </Select>
      </Field>
      <Field label="Title" htmlFor="title" error={e.title?.message}><Input id="title" placeholder="e.g. Oil change" {...register("title", { required: "Enter a title" })} /></Field>
      <Field label="Due" htmlFor="due_mode">
        <Select id="due_mode" {...register("due_mode")}>
          <option value="either">By mileage or date, whichever comes first</option>
          <option value="distance">By mileage only</option>
          <option value="date">By date only</option>
        </Select>
      </Field>
      <div className="grid grid-cols-2 gap-3">
        {mode !== "date" && (
          <Field label={`Due at odometer (${unit})`} htmlFor="due_odometer" error={e.due_odometer?.message}
            hint={veh?.current_odometer ? `Now: ${veh.current_odometer}` : undefined}>
            <Input id="due_odometer" inputMode="numeric" {...register("due_odometer", { required: "Enter the mileage it is due at" })} />
          </Field>
        )}
        {mode !== "distance" && (
          <Field label="Due date" htmlFor="due_date" error={e.due_date?.message}><Input id="due_date" type="date" {...register("due_date", { required: "Enter the due date" })} /></Field>
        )}
      </div>
      <div className="grid grid-cols-2 gap-3">
        {mode !== "date" && (
          <Field label={`Repeat every (${unit})`} htmlFor="interval_distance" error={e.interval_distance?.message} hint="Leave empty for one-off">
            <Input id="interval_distance" inputMode="numeric" placeholder="5000" {...register("interval_distance")} />
          </Field>
        )}
        {mode !== "distance" && (
          <Field label="Repeat every (months)" htmlFor="interval_months" error={e.interval_months?.message} hint="Leave empty for one-off">
            <Input id="interval_months" inputMode="numeric" placeholder="6" {...register("interval_months")} />
          </Field>
        )}
      </div>
      <Field label="Notes" htmlFor="notes"><Textarea id="notes" {...register("notes")} /></Field>
      <SubmitErrors errors={e} />
      <Button type="submit" disabled={formState.isSubmitting}>{reminder ? "Save schedule" : "Add scheduled service"}</Button>
    </form>
  );
}
