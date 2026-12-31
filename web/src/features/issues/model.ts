import type { Issue } from "@/lib/types";
import { numberReader } from "@/lib/numbers";

export const PRIORITIES = { low: "Low", normal: "Normal", high: "High" } as const;

export const isOpen = (x: Issue) => x.fixed_on === null;

export interface IssueValues {
  title: string; notes: string; priority: string; noticed_on: string; odometer: string; fixed_on: string; service_record_id: string;
}

export function issueBody(v: IssueValues) {
  const n = numberReader();
  const body = {
    title: v.title.trim(), notes: v.notes.trim() || null, priority: v.priority, noticed_on: v.noticed_on || null,
    odometer: n.get("odometer", v.odometer, "whole"),
    fixed_on: v.fixed_on || null,
    // Only a fixed issue can point to the service that fixed it.
    service_record_id: v.fixed_on && v.service_record_id ? Number(v.service_record_id) : null,
  };
  if (!body.title) n.errors.title = "Enter what is wrong";
  if (!body.noticed_on) n.errors.noticed_on = "Enter a date";
  if (body.noticed_on && body.fixed_on && body.fixed_on < body.noticed_on) n.errors.fixed_on = "Must not be before the day it was noticed";
  return { body, errors: n.errors };
}

/** What the form starts with for an issue that exists. */
export const issueValues = (x: Issue): IssueValues => ({
  title: x.title, notes: x.notes ?? "", priority: x.priority, noticed_on: x.noticed_on, odometer: x.odometer?.toString() ?? "",
  fixed_on: x.fixed_on ?? "", service_record_id: x.service_record_id?.toString() ?? "",
});
