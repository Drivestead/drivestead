/**
 * What each form sends. Kept apart from the components so that the handling
 * of typed numbers can be tested. A form with anything in errors is not sent.
 */
import { numberReader } from "./numbers";

const opt = (s: string) => (s.trim() === "" ? null : s.trim());

export interface FillUpValues {
  odometer: string; trip_distance: string; volume: string; price_per_unit: string; total_cost: string;
  volume_unit: string; is_full: boolean; missed_previous: boolean; unusual_tank: boolean;
  station: string; fuel_grade: string; notes: string;
}

export function fillUpBody(v: FillUpValues, filledAt: number) {
  const n = numberReader();
  const body = {
    filled_at: filledAt,
    odometer: n.get("odometer", v.odometer, "whole"),
    trip_distance: n.get("trip_distance", v.trip_distance, "distance"),
    volume: n.get("volume", v.volume, "decimal"),
    price_per_unit: n.get("price_per_unit", v.price_per_unit, "decimal"),
    total_cost: n.get("total_cost", v.total_cost, "money"),
    volume_unit: v.volume_unit,
    is_full: v.is_full,
    missed_previous: v.missed_previous,
    unusual_tank: v.unusual_tank,
    station: v.station || null,
    fuel_grade: v.fuel_grade || null,
    notes: v.notes || null,
  };
  return { body, errors: n.errors };
}

export interface PartValues { name: string; brand: string; part_number: string; quantity: string; unit_cost: string }

export function serviceBody(v: {
  service_date: string; odometer: string; performed_by: "diy" | "shop"; shop_name: string;
  cost: string; notes: string; parts: PartValues[]; complete_reminders: boolean; kind: "maintenance" | "repair";
}, serviceTypeId: number) {
  const n = numberReader();
  const parts = v.parts.flatMap((p, i) => (p.name.trim() === "" ? [] : [{
    name: p.name.trim(), brand: opt(p.brand), part_number: opt(p.part_number),
    quantity: Math.max(1, n.get(`parts.${i}.quantity`, p.quantity, "whole") ?? 1),
    unit_cost_cents: n.cents(`parts.${i}.unit_cost`, p.unit_cost),
  }]));
  const body = {
    service_type_id: serviceTypeId, service_date: v.service_date,
    odometer: n.get("odometer", v.odometer, "whole"),
    performed_by: v.performed_by, shop_name: v.performed_by === "shop" ? opt(v.shop_name) : null,
    cost_cents: n.cents("cost", v.cost) ?? 0, notes: opt(v.notes), parts,
    complete_reminders: v.complete_reminders, repair: v.kind === "repair",
  };
  return { body, errors: n.errors };
}

export function expenseBody(v: {
  expense_date: string; amount: string; odometer: string; vendor: string; notes: string; repeat: string; end_date: string;
}, categoryId: number, repeats: boolean) {
  const n = numberReader();
  const amount = n.cents("amount", v.amount);
  if (amount === null && !n.errors.amount) n.errors.amount = "Enter an amount";
  const common = { category_id: categoryId, amount_cents: amount ?? 0, vendor: opt(v.vendor), notes: opt(v.notes) };
  const body = repeats
    ? { ...common, interval_months: Number(v.repeat), start_date: v.expense_date, end_date: opt(v.end_date) }
    : { ...common, expense_date: v.expense_date, odometer: n.get("odometer", v.odometer, "whole") };
  return { body, errors: n.errors };
}

export function recurrenceBody(v: { category_id: string; amount: string; end_date: string; vendor: string; notes: string }) {
  const n = numberReader();
  const amount = n.cents("amount", v.amount);
  if (amount === null && !n.errors.amount) n.errors.amount = "Enter an amount";
  const body = { category_id: Number(v.category_id), amount_cents: amount ?? 0, end_date: opt(v.end_date), vendor: opt(v.vendor), notes: opt(v.notes) };
  return { body, errors: n.errors };
}

export function upgradeBody(v: {
  category: string; name: string; brand: string; part_number: string; cost: string; status: string;
  install_date: string; install_odometer: string; removed_date: string; removed_odometer: string; notes: string;
}) {
  const n = numberReader();
  const installed = v.status !== "planned", removed = v.status === "removed";
  const body = {
    category: v.category, name: v.name, brand: opt(v.brand), part_number: opt(v.part_number),
    cost_cents: n.cents("cost", v.cost), status: v.status,
    install_date: installed ? opt(v.install_date) : null,
    install_odometer: installed ? n.get("install_odometer", v.install_odometer, "whole") : null,
    removed_date: removed ? opt(v.removed_date) : null,
    removed_odometer: removed ? n.get("removed_odometer", v.removed_odometer, "whole") : null,
    notes: opt(v.notes),
  };
  return { body, errors: n.errors };
}

export function reminderBody(v: {
  title: string; service_type_id: string; due_mode: string; due_odometer: string; due_date: string;
  interval_distance: string; interval_months: string; notes: string;
}, completed: boolean) {
  const n = numberReader();
  // A field the chosen mode hides is still in the values; only read what shows.
  const distance = v.due_mode !== "date", time = v.due_mode !== "distance";
  const body = {
    title: v.title, service_type_id: v.service_type_id ? Number(v.service_type_id) : null, due_mode: v.due_mode,
    due_odometer: distance ? n.get("due_odometer", v.due_odometer, "whole") : null,
    due_date: time ? v.due_date || null : null,
    interval_distance: distance ? n.get("interval_distance", v.interval_distance, "whole") : null,
    interval_months: time ? n.get("interval_months", v.interval_months, "whole") : null,
    notes: v.notes.trim() || null, completed,
  };
  return { body, errors: n.errors };
}

export function warrantyBody(v: { covers: string; name: string; end_date: string; end_odometer: string; notes: string }) {
  const n = numberReader();
  const id = Number(v.covers.slice(1));
  const body = {
    service_record_id: v.covers.startsWith("s") ? id : null,
    upgrade_id: v.covers.startsWith("u") ? id : null,
    name: v.name, end_date: v.end_date || null,
    end_odometer: n.get("end_odometer", v.end_odometer, "whole"),
    notes: v.notes.trim() || null,
  };
  return { body, errors: n.errors };
}

export function vehicleBody(v: {
  year: string; make: string; model: string; trim: string; vin: string; plate: string; odometer_unit: string;
  purchase_date: string; purchase_price: string; purchase_odometer: string; notes: string; archived: boolean;
}) {
  const n = numberReader();
  const body = {
    year: v.year ? Number(v.year) : null,
    make: v.make, model: v.model, trim: opt(v.trim), vin: opt(v.vin), plate: opt(v.plate),
    odometer_unit: v.odometer_unit, purchase_date: opt(v.purchase_date),
    purchase_price_cents: n.cents("purchase_price", v.purchase_price),
    purchase_odometer: n.get("purchase_odometer", v.purchase_odometer, "whole"),
    notes: opt(v.notes), archived: v.archived,
  };
  return { body, errors: n.errors };
}

/** Lead and grace windows of scheduled services; an empty box means none. */
export function reminderWindows(v: {
  reminder_lead_distance: string; reminder_lead_days: string;
  reminder_overdue_distance: string; reminder_overdue_days: string;
}) {
  const n = numberReader();
  const body = {
    reminder_lead_distance: n.get("reminder_lead_distance", v.reminder_lead_distance, "whole") ?? 0,
    reminder_lead_days: n.get("reminder_lead_days", v.reminder_lead_days, "whole") ?? 0,
    reminder_overdue_distance: n.get("reminder_overdue_distance", v.reminder_overdue_distance, "whole") ?? 0,
    reminder_overdue_days: n.get("reminder_overdue_days", v.reminder_overdue_days, "whole") ?? 0,
  };
  return { body, errors: n.errors };
}
