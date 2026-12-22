import * as React from "react";
import { useForm } from "react-hook-form";
import { useQueryClient } from "@tanstack/react-query";
import { applyFieldErrors, post, put } from "@/lib/api";
import { dataKeys } from "@/lib/queries";
import { centsToInput, todayISO, toCents } from "@/lib/format";
import type { Expense, ExpenseList, ExpenseRecurrence } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Input, Select, Textarea } from "@/components/ui/input";
import { SubmitErrors } from "@/components/ui/submit-errors";
import { ErrorBox, Field } from "@/components/ui/misc";

const opt = (s: string) => (s.trim() === "" ? null : s.trim());

export const intervalLabel = (m: number) =>
  ({ 1: "Monthly", 3: "Every 3 months", 6: "Every 6 months", 12: "Yearly" })[m] ?? `Every ${m} months`;

type Values = {
  category_id: string; new_category: string; new_category_shared: boolean;
  expense_date: string; amount: string; odometer: string; vendor: string; notes: string;
  repeat: "" | "1" | "3" | "6" | "12"; end_date: string;
};

function useRefreshData() {
  const qc = useQueryClient();
  return () => {
    dataKeys.forEach((k) => qc.invalidateQueries({ queryKey: [k] }));
    qc.invalidateQueries({ queryKey: ["expense-categories"] });
  };
}

/** Category picker; owners can add a category inline. */
function CategoryField({ list, register, current, error, allowNew }: {
  list: ExpenseList; register: ReturnType<typeof useForm<Values>>["register"]; current?: { id: number; name: string };
  error?: string; allowNew: boolean;
}) {
  const options = [...list.categories];
  if (current && !options.some((c) => c.id === current.id)) options.unshift({ ...current, shared: false });
  return (
    <Field label="Category" htmlFor="category_id" error={error}>
      <Select id="category_id" {...register("category_id", { required: "Choose a category" })}>
        <option value="">Choose…</option>
        {options.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
        {allowNew && <option value="new">+ New category…</option>}
      </Select>
    </Field>
  );
}

/** Add or edit a one-off expense. Owners adding a new one can make it repeat. */
export function ExpenseForm({ vehicleId, list, expense, onSaved }: {
  vehicleId: number; list: ExpenseList; expense?: Expense; onSaved: () => void;
}) {
  const refresh = useRefreshData();
  const owner = list.access === "owner";
  const [err, setErr] = React.useState<string | null>(null);
  const { register, handleSubmit, setError, watch, formState } = useForm<Values>({
    defaultValues: {
      category_id: String(expense?.category_id ?? ""), new_category: "", new_category_shared: false,
      expense_date: expense?.expense_date ?? todayISO(), amount: centsToInput(expense?.amount_cents ?? null),
      odometer: expense?.odometer?.toString() ?? "", vendor: expense?.vendor ?? "", notes: expense?.notes ?? "",
      repeat: "", end_date: "",
    },
  });
  const categoryId = watch("category_id");
  const repeat = watch("repeat");

  const submit = handleSubmit(async (v) => {
    setErr(null);
    try {
      let catId = Number(v.category_id);
      if (v.category_id === "new") {
        const c = await post<{ id: number }>("api/expense-categories", { name: v.new_category, shared: v.new_category_shared });
        catId = c.id;
      }
      const amount_cents = toCents(v.amount);
      if (amount_cents == null) {
        setError("amount", { message: "Enter an amount" });
        return;
      }
      if (v.repeat && !expense) {
        await post(`api/vehicles/${vehicleId}/expense-recurrences`, {
          category_id: catId, amount_cents, interval_months: Number(v.repeat), start_date: v.expense_date,
          end_date: opt(v.end_date), vendor: opt(v.vendor), notes: opt(v.notes),
        });
      } else {
        const body = {
          category_id: catId, expense_date: v.expense_date, amount_cents,
          odometer: v.odometer.trim() ? Math.round(Number(v.odometer)) : null, vendor: opt(v.vendor), notes: opt(v.notes),
        };
        if (expense) await put(`api/expenses/${expense.id}`, body);
        else await post(`api/vehicles/${vehicleId}/expenses`, body);
      }
      refresh();
      onSaved();
    } catch (e) {
      const m = applyFieldErrors(e, (name, er) => {
        // Map API field names onto form fields.
        const map: Record<string, keyof Values> = { amount_cents: "amount", start_date: "expense_date", interval_months: "repeat" };
        setError((map[name as string] ?? name) as never, er);
      });
      if (m) setErr(m);
    }
  });
  const e = formState.errors;
  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      {err && <ErrorBox error={new Error(err)} />}
      <CategoryField list={list} register={register} allowNew={owner} error={e.category_id?.message}
        current={expense ? { id: expense.category_id, name: expense.category_name } : undefined} />
      {categoryId === "new" && (
        <div className="grid gap-2 rounded-md border p-3">
          <Field label="New category name" htmlFor="new_category" error={e.new_category?.message}>
            <Input id="new_category" {...register("new_category", { required: "Enter a name" })} />
          </Field>
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" className="size-4 accent-primary" {...register("new_category_shared")} />
            People I share a vehicle with can see and add these
          </label>
        </div>
      )}
      <div className="grid grid-cols-2 gap-3">
        <Field label={repeat ? "First payment" : "Date"} htmlFor="expense_date" error={e.expense_date?.message}>
          <Input id="expense_date" type="date" {...register("expense_date")} />
        </Field>
        <Field label="Amount" htmlFor="amount" error={e.amount?.message}>
          <Input id="amount" inputMode="decimal" placeholder="0.00" {...register("amount")} />
        </Field>
      </div>
      {owner && !expense && (
        <div className="grid grid-cols-2 gap-3">
          <Field label="Repeats" htmlFor="repeat" error={e.repeat?.message}>
            <Select id="repeat" {...register("repeat")}>
              <option value="">Doesn't repeat</option>
              {[1, 3, 6, 12].map((m) => <option key={m} value={m}>{intervalLabel(m)}</option>)}
            </Select>
          </Field>
          {repeat && (
            <Field label="Last payment" htmlFor="end_date" hint="Optional" error={e.end_date?.message}>
              <Input id="end_date" type="date" {...register("end_date")} />
            </Field>
          )}
        </div>
      )}
      {repeat && (
        <p className="text-xs text-muted-foreground">
          An entry is added on each due date. Past dates since the first payment are added now. You can edit or delete any single entry.
        </p>
      )}
      <div className="grid grid-cols-2 gap-3">
        <Field label="Paid to" htmlFor="vendor" hint="Optional"><Input id="vendor" {...register("vendor")} /></Field>
        {!repeat && (
          <Field label="Odometer" htmlFor="odometer" hint="Optional" error={e.odometer?.message}>
            <Input id="odometer" inputMode="numeric" {...register("odometer")} />
          </Field>
        )}
      </div>
      <Field label="Notes" htmlFor="notes"><Textarea id="notes" {...register("notes")} /></Field>
      <SubmitErrors errors={e} />
      <Button type="submit" disabled={formState.isSubmitting}>
        {expense ? "Save expense" : repeat ? "Add repeating expense" : "Add expense"}
      </Button>
    </form>
  );
}

type RValues = { category_id: string; amount: string; end_date: string; vendor: string; notes: string };

/** Edit a repeating expense. Changes apply to entries added from now on. */
export function RecurrenceForm({ list, recurrence, onSaved }: { list: ExpenseList; recurrence: ExpenseRecurrence; onSaved: () => void }) {
  const refresh = useRefreshData();
  const [err, setErr] = React.useState<string | null>(null);
  const { register, handleSubmit, setError, formState } = useForm<RValues>({
    defaultValues: {
      category_id: String(recurrence.category_id), amount: centsToInput(recurrence.amount_cents),
      end_date: recurrence.end_date ?? "", vendor: recurrence.vendor ?? "", notes: recurrence.notes ?? "",
    },
  });
  const options = [...list.categories];
  if (!options.some((c) => c.id === recurrence.category_id)) {
    options.unshift({ id: recurrence.category_id, name: recurrence.category_name, shared: false });
  }
  const submit = handleSubmit(async (v) => {
    setErr(null);
    const amount_cents = toCents(v.amount);
    if (amount_cents == null) {
      setError("amount", { message: "Enter an amount" });
      return;
    }
    try {
      await put(`api/expense-recurrences/${recurrence.id}`, {
        category_id: Number(v.category_id), amount_cents, end_date: opt(v.end_date), vendor: opt(v.vendor), notes: opt(v.notes),
      });
      refresh();
      onSaved();
    } catch (e) {
      const m = applyFieldErrors(e, (name, er) => setError((name === ("amount_cents" as never) ? "amount" : name) as never, er));
      if (m) setErr(m);
    }
  });
  const e = formState.errors;
  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      {err && <ErrorBox error={new Error(err)} />}
      <p className="text-sm text-muted-foreground">
        {intervalLabel(recurrence.interval_months)} since {recurrence.start_date}. Changes apply to entries added from now on; entries already added stay as they are.
      </p>
      <Field label="Category" htmlFor="r_category" error={e.category_id?.message}>
        <Select id="r_category" {...register("category_id")}>
          {options.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
        </Select>
      </Field>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Amount" htmlFor="r_amount" error={e.amount?.message}><Input id="r_amount" inputMode="decimal" {...register("amount")} /></Field>
        <Field label="Last payment" htmlFor="r_end" hint="Optional" error={e.end_date?.message}><Input id="r_end" type="date" {...register("end_date")} /></Field>
      </div>
      <Field label="Paid to" htmlFor="r_vendor"><Input id="r_vendor" {...register("vendor")} /></Field>
      <Field label="Notes" htmlFor="r_notes"><Textarea id="r_notes" {...register("notes")} /></Field>
      <SubmitErrors errors={e} />
      <Button type="submit" disabled={formState.isSubmitting}>Save</Button>
    </form>
  );
}
