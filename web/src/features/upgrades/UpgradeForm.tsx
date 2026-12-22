import * as React from "react";
import { useForm } from "react-hook-form";
import { useQueryClient } from "@tanstack/react-query";
import { applyFieldErrors, post, put } from "@/lib/api";
import { centsToInput, toCents, todayISO } from "@/lib/format";
import { dataKeys } from "@/lib/queries";
import type { Upgrade } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Input, Select, Textarea } from "@/components/ui/input";
import { SubmitErrors } from "@/components/ui/submit-errors";
import { ErrorBox, Field } from "@/components/ui/misc";

type Values = {
  category: string; name: string; brand: string; part_number: string; cost: string;
  status: Upgrade["status"]; install_date: string; install_odometer: string;
  removed_date: string; removed_odometer: string; notes: string;
};
const opt = (s: string) => (s.trim() === "" ? null : s.trim());
const optInt = (s: string) => (s.trim() === "" ? null : Math.round(Number(s)));

export function UpgradeForm({ vehicleId, upgrade, categories, onSaved }: { vehicleId: number; upgrade?: Upgrade; categories: string[]; onSaved: () => void }) {
  const qc = useQueryClient();
  const [err, setErr] = React.useState<string | null>(null);
  const { register, handleSubmit, setError, watch, formState } = useForm<Values>({
    defaultValues: {
      category: upgrade?.category ?? "", name: upgrade?.name ?? "", brand: upgrade?.brand ?? "",
      part_number: upgrade?.part_number ?? "", cost: centsToInput(upgrade?.cost_cents),
      status: upgrade?.status ?? "installed", install_date: upgrade?.install_date ?? todayISO(),
      install_odometer: upgrade?.install_odometer?.toString() ?? "", removed_date: upgrade?.removed_date ?? "",
      removed_odometer: upgrade?.removed_odometer?.toString() ?? "", notes: upgrade?.notes ?? "",
    },
  });
  const status = watch("status");
  const submit = handleSubmit(async (v) => {
    setErr(null);
    const body = {
      category: v.category, name: v.name, brand: opt(v.brand), part_number: opt(v.part_number),
      cost_cents: toCents(v.cost) ?? null, status: v.status,
      install_date: v.status === "planned" ? null : opt(v.install_date),
      install_odometer: v.status === "planned" ? null : optInt(v.install_odometer),
      removed_date: v.status === "removed" ? opt(v.removed_date) : null,
      removed_odometer: v.status === "removed" ? optInt(v.removed_odometer) : null,
      notes: opt(v.notes),
    };
    try {
      if (upgrade) await put(`api/upgrades/${upgrade.id}`, body);
      else await post(`api/vehicles/${vehicleId}/upgrades`, body);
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
      <div className="grid grid-cols-2 gap-3">
        <Field label="Category" htmlFor="category" error={e.category?.message}>
          <Input id="category" list="upgrade-cats" placeholder="e.g. Suspension" {...register("category")} />
          <datalist id="upgrade-cats">{categories.map((c) => <option key={c} value={c} />)}</datalist>
        </Field>
        <Field label="Status" htmlFor="status">
          <Select id="status" {...register("status")}>
            <option value="planned">Planned</option><option value="installed">Installed</option><option value="removed">Removed</option>
          </Select>
        </Field>
      </div>
      <Field label="Part / description" htmlFor="name" error={e.name?.message}><Input id="name" {...register("name")} /></Field>
      <div className="grid grid-cols-3 gap-3">
        <Field label="Brand" htmlFor="brand"><Input id="brand" {...register("brand")} /></Field>
        <Field label="Part #" htmlFor="part_number"><Input id="part_number" {...register("part_number")} /></Field>
        <Field label="Cost" htmlFor="cost" error={(e as Record<string, { message?: unknown }>).cost_cents?.message as string | undefined}><Input id="cost" inputMode="decimal" {...register("cost")} /></Field>
      </div>
      {status !== "planned" && (
        <div className="grid grid-cols-2 gap-3">
          <Field label="Install date" htmlFor="install_date" error={e.install_date?.message}><Input id="install_date" type="date" {...register("install_date")} /></Field>
          <Field label="Install odometer" htmlFor="install_odometer" error={e.install_odometer?.message}><Input id="install_odometer" inputMode="numeric" {...register("install_odometer")} /></Field>
        </div>
      )}
      {status === "removed" && (
        <div className="grid grid-cols-2 gap-3">
          <Field label="Removed date" htmlFor="removed_date"><Input id="removed_date" type="date" {...register("removed_date")} /></Field>
          <Field label="Removed odometer" htmlFor="removed_odometer"><Input id="removed_odometer" inputMode="numeric" {...register("removed_odometer")} /></Field>
        </div>
      )}
      <Field label="Notes" htmlFor="notes"><Textarea id="notes" {...register("notes")} /></Field>
      <SubmitErrors errors={e} />
      <Button type="submit" disabled={formState.isSubmitting}>{upgrade ? "Save upgrade" : "Add upgrade"}</Button>
    </form>
  );
}
