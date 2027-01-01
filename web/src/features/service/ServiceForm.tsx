import * as React from "react";
import { useFieldArray, useForm } from "react-hook-form";
import { useQueryClient } from "@tanstack/react-query";
import { Plus, Trash2 } from "lucide-react";
import { applyFieldErrors, post, put } from "@/lib/api";
import { useIssues, useServiceTypes, dataKeys } from "@/lib/queries";
import { useShown } from "@/lib/features";
import { centsToInput, todayISO } from "@/lib/format";
import { serviceBody } from "@/lib/payloads";
import type { ServiceRecord } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { FormActions } from "@/components/ui/form-actions";
import { Checkbox, Input, Select, Textarea } from "@/components/ui/input";
import { SubmitErrors } from "@/components/ui/submit-errors";
import { ErrorBox, Field } from "@/components/ui/misc";

type PartRow = { name: string; brand: string; part_number: string; quantity: string; unit_cost: string };
type Values = {
  kind: "maintenance" | "repair";
  service_type_id: string; service_date: string; odometer: string; performed_by: "diy" | "shop";
  shop_name: string; cost: string; notes: string; parts: PartRow[]; complete_reminders: boolean; new_type: string; fixes: string[];
};

/**
 * Service records use the vehicle owner's service types. On a vehicle shared
 * with the caller (isOwner false) they pick from the owner's list and can't
 * add new types. A new record can close open issues; fixes is one to start with,
 * and makes the record a repair unless changed.
 * reminderId is the scheduled service a new record is logged from ("Mark done").
 */
export function ServiceForm({ vehicleId, record, onSaved, defaultTypeId, fixes, reminderId, suggest, isOwner = true }: { vehicleId: number; record?: ServiceRecord; onSaved: () => void; defaultTypeId?: number; fixes?: number; reminderId?: number; /** A schedule with no service type: its name, to start the form with. */ suggest?: string; isOwner?: boolean }) {
  const qc = useQueryClient();
  const types = useServiceTypes(vehicleId);
  const [err, setErr] = React.useState<string | null>(null);
  const named = suggest?.trim();
  const match = named ? types.data?.find((t) => !t.archived && t.name.toLowerCase() === named.toLowerCase()) : undefined;
  const { register, handleSubmit, setError, control, watch, formState } = useForm<Values>({
    defaultValues: {
      kind: record?.repair || fixes ? "repair" : "maintenance",
      service_type_id: String(record?.service_type_id ?? defaultTypeId ?? match?.id ?? (named && isOwner ? "new" : "")),
      service_date: record?.service_date ?? todayISO(),
      odometer: record?.odometer?.toString() ?? "",
      performed_by: record?.performed_by ?? "diy",
      shop_name: record?.shop_name ?? "",
      cost: centsToInput(record?.cost_cents ?? null),
      notes: record?.notes ?? "",
      parts: record?.parts.map((p) => ({ name: p.name, brand: p.brand ?? "", part_number: p.part_number ?? "", quantity: String(p.quantity), unit_cost: centsToInput(p.unit_cost_cents) })) ?? [],
      complete_reminders: true,
      new_type: named && !defaultTypeId && !match ? named : "",
      fixes: fixes ? [String(fixes)] : [],
    },
  });
  const parts = useFieldArray({ control, name: "parts" });
  const performedBy = watch("performed_by");
  const typeId = watch("service_type_id");

  // Only issues known by the day of the service, and that the caller may change.
  const issues = useIssues(vehicleId), shown = useShown(), date = watch("service_date"), ticked = watch("fixes");
  const open = record || !shown("issues") ? [] : (issues.data ?? []).filter((x) => !x.fixed_on && x.can_edit && x.noticed_on <= date);

  const submit = handleSubmit(async (v) => {
    setErr(null);
    // Read the numbers before anything is created.
    const bad = Object.entries(serviceBody(v, 0).errors);
    if (bad.length) {
      for (const [k, message] of bad) setError((k === "cost" ? "cost" : k) as never, { message });
      return;
    }
    try {
      let stId = Number(v.service_type_id);
      if (v.service_type_id === "new") {
        const t = await post<{ id: number }>("api/service-types", { name: v.new_type });
        stId = t.id;
        qc.invalidateQueries({ queryKey: ["service-types"] });
      }
      const { body } = serviceBody(v, stId);
      if (record) await put(`api/service/${record.id}`, body);
      else {
        const res = await post<{ skipped_reminders: { title: string }[] | null }>(`api/vehicles/${vehicleId}/service`,
          { ...body, complete_reminder_id: reminderId, fixes_issue_ids: open.filter((x) => ticked.includes(String(x.id))).map((x) => x.id) });
        const left = res.skipped_reminders?.map((r) => `"${r.title}"`).join(", ");
        if (left) window.alert(`Saved. This record is older than the current schedule for ${left}, so the schedule was not changed. If it should count, use "Mark done" on it, without a record.`);
      }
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
      <fieldset className="grid grid-cols-2 gap-1 rounded-md border border-input p-1">
        <legend className="sr-only">Maintenance or repair</legend>
        {(["maintenance", "repair"] as const).map((k) => (
          <label key={k} className="grid h-9 pointer-coarse:h-11 cursor-pointer place-items-center rounded-sm text-sm text-muted-foreground hover:bg-accent has-checked:bg-primary has-checked:font-medium has-checked:text-primary-foreground has-focus-visible:ring-2 has-focus-visible:ring-ring">
            <input type="radio" value={k} className="sr-only" {...register("kind")} />
            {k === "repair" ? "Repair" : "Maintenance"}
          </label>
        ))}
      </fieldset>
      <Field label="Service" htmlFor="service_type_id" error={e.service_type_id?.message}>
        <Select id="service_type_id" {...register("service_type_id", { required: "Choose a service" })}>
          <option value="">Choose…</option>
          {types.data?.filter((t) => !t.archived || String(t.id) === typeId).map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
          {isOwner && <option value="new">+ New service type…</option>}
        </Select>
      </Field>
      {typeId === "new" && (
        <Field label="New service type name" htmlFor="new_type" error={e.new_type?.message}><Input id="new_type" {...register("new_type", { required: "Enter a name" })} /></Field>
      )}
      <div className="grid grid-cols-2 gap-3">
        <Field label="Date" htmlFor="service_date" error={e.service_date?.message}><Input id="service_date" type="date" {...register("service_date")} /></Field>
        <Field label="Odometer" htmlFor="odometer" error={e.odometer?.message} hint={reminderId ? "Left empty, the schedule counts from the latest reading" : undefined}><Input id="odometer" inputMode="numeric" {...register("odometer")} /></Field>
      </div>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Done by" htmlFor="performed_by">
          <Select id="performed_by" {...register("performed_by")}><option value="diy">Me (DIY)</option><option value="shop">Shop</option></Select>
        </Field>
        <Field label="Total cost" htmlFor="cost" error={e.cost?.message ?? (e as Record<string, { message?: string }>).cost_cents?.message}><Input id="cost" inputMode="decimal" placeholder="0.00" {...register("cost")} /></Field>
      </div>
      {performedBy === "shop" && <Field label="Shop name" htmlFor="shop_name"><Input id="shop_name" {...register("shop_name")} /></Field>}

      <div className="grid gap-2">
        <div className="flex items-center justify-between">
          <span className="text-sm font-medium">Parts used</span>
          <Button data-changes size="sm" variant="outline" onClick={() => parts.append({ name: "", brand: "", part_number: "", quantity: "1", unit_cost: "" })}><Plus /> Add part</Button>
        </div>
        {parts.fields.map((f, i) => (
          <div key={f.id} className="grid grid-cols-12 gap-2 rounded-md border p-2">
            <Input className="col-span-12 sm:col-span-4" placeholder="Part name" aria-label="Part name" {...register(`parts.${i}.name`)} />
            <Input className="col-span-6 sm:col-span-2" placeholder="Brand" aria-label="Brand" {...register(`parts.${i}.brand`)} />
            <Input className="col-span-6 sm:col-span-2" placeholder="Part #" aria-label="Part number" {...register(`parts.${i}.part_number`)} />
            <Input className="col-span-3 sm:col-span-1" placeholder="Qty" aria-label="Quantity" inputMode="numeric" {...register(`parts.${i}.quantity`)} />
            <Input className="col-span-6 sm:col-span-2" placeholder="Unit cost" aria-label="Unit cost" inputMode="decimal" {...register(`parts.${i}.unit_cost`)} />
            <Button data-changes className="col-span-3 sm:col-span-1" variant="ghost" size="icon" aria-label="Remove part" onClick={() => parts.remove(i)}><Trash2 /></Button>
          </div>
        ))}
        {e.parts && <p className="text-xs text-destructive" role="alert">{(e.parts as { message?: string }).message ?? "Check the parts list: quantity and unit cost must be numbers."}</p>}
      </div>

      <Field label="Notes" htmlFor="notes"><Textarea id="notes" {...register("notes")} /></Field>
      {!record && <Checkbox label={reminderId ? "Also mark other scheduled services of this type as done" : "Mark matching scheduled services as done (and schedule the next one)"} {...register("complete_reminders")} />}
      {open.length > 0 && (
        <fieldset className="grid gap-1">
          <legend className="mb-1 text-sm font-medium">Issues this fixed</legend>
          {open.map((x) => <Checkbox key={x.id} label={x.title} value={x.id} {...register("fixes")} />)}
        </fieldset>
      )}
      <FormActions>
        <SubmitErrors errors={e} />
        <Button type="submit" disabled={formState.isSubmitting}>{record ? "Save service" : "Log service"}</Button>
      </FormActions>
    </form>
  );
}
