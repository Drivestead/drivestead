import { loadError } from "@/lib/loadError";
import { FormActions } from "@/components/ui/form-actions";
import * as React from "react";
import { useForm } from "react-hook-form";
import { Link } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { Check, Pencil, Plus, Trash2, TriangleAlert } from "lucide-react";
import { applyFieldErrors, del, post, put, upload } from "@/lib/api";
import { civilDate, distanceLabel, num, todayISO } from "@/lib/format";
import { shrinkPhoto } from "@/lib/photo";
import { dataKeys, useIssues, useService } from "@/lib/queries";
import type { Issue, Vehicle } from "@/lib/types";
import { useUser } from "@/features/auth/auth";
import { ServiceForm } from "@/features/service/ServiceForm";
import { Attachments } from "@/features/vehicles/Attachments";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Dialog, useConfirm } from "@/components/ui/dialog";
import { Input, Select, Textarea } from "@/components/ui/input";
import { Badge, EmptyState, ErrorBox, Field, Loading } from "@/components/ui/misc";
import { SubmitErrors } from "@/components/ui/submit-errors";
import { TitledBox } from "@/components/ui/titled-box";
import { PRIORITIES, issueBody, issueValues, isOpen, type IssueValues } from "./model";

function useRefresh() {
  const qc = useQueryClient();
  return () => dataKeys.forEach((k) => void qc.invalidateQueries({ queryKey: [k] }));
}

export function PriorityBadge({ x }: { x: Pick<Issue, "priority"> }) {
  if (x.priority === "normal") return null;
  return <Badge variant={x.priority === "high" ? "destructive" : "secondary"} className="shrink-0">{PRIORITIES[x.priority]} priority</Badge>;
}

const noticed = (x: Issue, unit: string) =>
  `Noticed ${civilDate(x.noticed_on)}${x.odometer != null ? ` at ${num(x.odometer)} ${distanceLabel(unit)}` : ""}`;

type Open = { add: true } | { edit: Issue; photosFailed?: boolean } | { fix: Issue } | { photos: Issue } | null;

export function IssuesTab({ v }: { v: Vehicle }) {
  const user = useUser();
  const list = useIssues(v.id);
  const [open, setOpen] = React.useState<Open>(null);
  const [all, setAll] = React.useState(false);
  const [err, setErr] = React.useState<unknown>(null);
  const confirm = useConfirm();
  const refresh = useRefresh();
  if (list.isLoading) return <Loading />;
  if (loadError(list)) return <ErrorBox error={loadError(list)} />;
  const rows = list.data ?? [];
  const current = rows.filter(isOpen), fixed = rows.filter((x) => !isOpen(x));
  const canAdd = v.access !== "view";

  const act = async (send: () => Promise<unknown>) => {
    setErr(null);
    try { await send(); refresh(); setOpen(null); } catch (e) { setErr(e); }
  };
  const remove = (x: Issue) => {
    if (confirm(`Delete "${x.title}"${x.files ? " and its photos" : ""}? This cannot be undone.`)) void act(() => del(`api/issues/${x.id}`));
  };
  const reopen = (x: Issue) => void act(() => put(`api/issues/${x.id}`, issueBody({ ...issueValues(x), fixed_on: "" }).body));

  const row = (x: Issue) => (
    <li key={x.id} className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 py-3">
      <div className="min-w-0 flex-[1_1_14rem] wrap-anywhere">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1"><h3 className="font-semibold">{x.title}</h3>{isOpen(x) && <PriorityBadge x={x} />}</div>
        <p className="text-sm text-muted-foreground">{noticed(x, v.odometer_unit)}{x.logged_by && x.created_by !== user.id && `, logged by ${x.logged_by}`}</p>
        {!isOpen(x) && (
          <p className="text-sm text-muted-foreground">Fixed {civilDate(x.fixed_on)}
            {x.service_record_id && <>{" "}with <Link to="?tab=service" className="underline underline-offset-4">{x.service_name}</Link></>}
          </p>
        )}
        {x.notes && <p className="mt-1 whitespace-pre-wrap text-sm">{x.notes}</p>}
        {x.files > 0 && <button type="button" className="min-h-11 text-sm font-medium underline underline-offset-4" onClick={() => setOpen({ photos: x })}>
          View {x.files === 1 ? "photo" : `${x.files} photos`}<span className="sr-only"> of {x.title}</span></button>}
      </div>
      {x.can_edit && (
        <div className="ml-auto flex items-center gap-1">
          {isOpen(x)
            ? <Button variant="outline" size="sm" className="min-h-11" aria-label={`Mark fixed: ${x.title}`} onClick={() => setOpen({ fix: x })}><Check /> Mark fixed</Button>
            : <Button variant="ghost" size="sm" className="min-h-11" aria-label={`Open again: ${x.title}`} onClick={() => reopen(x)}>Open again</Button>}
          <Button variant="ghost" size="icon" aria-label={`Edit ${x.title}`} title="Edit" onClick={() => setOpen({ edit: x })}><Pencil /></Button>
          <Button variant="ghost" size="icon" aria-label={`Delete ${x.title}`} title="Delete" onClick={() => remove(x)}><Trash2 /></Button>
        </div>
      )}
    </li>
  );
  const editing = open && "edit" in open ? rows.find((x) => x.id === open.edit.id) ?? open.edit : null;

  return (
    <>
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <p className="text-sm text-muted-foreground">{rows.length > 0 && (current.length ? `${current.length} open` : "Nothing open")}</p>
        {canAdd && <Button className="ml-auto" onClick={() => setOpen({ add: true })}><Plus /> Add issue</Button>}
      </div>
      <ErrorBox error={err} />
      {rows.length === 0 ? (
        <EmptyState icon={<TriangleAlert className="size-8" />} title="No issues">
          {canAdd ? "Note a noise, a leak or a warning light here, so it isn't forgotten at the next service." : "Nothing has been noted on this vehicle."}
        </EmptyState>
      ) : (
        <div className="grid gap-6">
          {current.length > 0 && <Card><ul className="divide-y">{current.map(row)}</ul></Card>}
          {fixed.length > 0 && (
            <section>
              <h2 className="mb-1 text-lg font-semibold">Fixed</h2>
              <Card><ul className="divide-y">{fixed.slice(0, all ? undefined : 10).map(row)}</ul></Card>
              {fixed.length > 10 && !all && <Button variant="outline" className="mt-3" onClick={() => setAll(true)}>Show all {fixed.length} fixed</Button>}
            </section>
          )}
        </div>
      )}

      <Dialog open={!!open && ("add" in open || "edit" in open)} onClose={() => setOpen(null)} title={editing ? "Edit issue" : "Add issue"}>
        {open && "add" in open && <IssueForm v={v} onSaved={(x, photosFailed) => setOpen(photosFailed ? { edit: x, photosFailed } : null)} />}
        {editing && open && "edit" in open && (
          <>
            {open.photosFailed && <div className="mb-4"><ErrorBox error={new Error("The issue was saved, but not every photo was uploaded. Add the missing ones below.")} /></div>}
            <IssueForm key={editing.id} v={v} issue={editing} onSaved={() => setOpen(null)} />
            <div className="mt-6 border-t pt-4">
              <h3 className="mb-2 text-sm font-semibold">Photos</h3>
              <Attachments vehicleId={v.id} issueId={editing.id} kind="photo" canUpload={editing.can_edit} />
            </div>
          </>
        )}
      </Dialog>
      <FixDialog v={v} issue={open && "fix" in open ? open.fix : null} onClose={() => setOpen(null)} />
      <Dialog open={!!open && "photos" in open} onClose={() => setOpen(null)} title={open && "photos" in open ? open.photos.title : ""}>
        {open && "photos" in open && <Attachments vehicleId={v.id} issueId={open.photos.id} kind="photo" canUpload={false} />}
      </Dialog>
    </>
  );
}

function IssueForm({ v, issue, onSaved }: { v: Vehicle; issue?: Issue; onSaved: (x: Issue, photosFailed: boolean) => void }) {
  const refresh = useRefresh();
  const [err, setErr] = React.useState<string | null>(null);
  const [files, setFiles] = React.useState<File[]>([]);
  const { register, handleSubmit, setError, watch, formState } = useForm<IssueValues>({
    defaultValues: issue ? issueValues(issue) : { title: "", notes: "", priority: "normal", noticed_on: todayISO(), odometer: "", fixed_on: "", service_record_id: "" },
  });
  const e = formState.errors;
  const submit = handleSubmit(async (values) => {
    setErr(null);
    const { body, errors } = issueBody(values);
    if (Object.keys(errors).length) {
      for (const [k, message] of Object.entries(errors)) setError(k as keyof IssueValues, { message });
      return;
    }
    try {
      const saved = issue ? await put<Issue>(`api/issues/${issue.id}`, body) : await post<Issue>(`api/vehicles/${v.id}/issues`, body);
      let failed = false;
      for (const f of files) {
        const fd = new FormData();
        fd.append("kind", "photo");
        fd.append("issue_id", String(saved.id));
        fd.append("file", await shrinkPhoto(f));
        try { await upload(`api/vehicles/${v.id}/attachments`, fd); } catch { failed = true; }
      }
      refresh();
      onSaved(saved, failed);
    } catch (x) {
      setErr(applyFieldErrors(x, setError));
    }
  });
  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      {err && <ErrorBox error={new Error(err)} />}
      <Field label="What is wrong" htmlFor="title" error={e.title?.message}><Input id="title" maxLength={120} placeholder="Squeak from the front left wheel" {...register("title")} /></Field>
      <Field label="Notes" htmlFor="notes" error={e.notes?.message}><Textarea id="notes" maxLength={4000} {...register("notes")} /></Field>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Noticed on" htmlFor="noticed_on" error={e.noticed_on?.message}><Input id="noticed_on" type="date" {...register("noticed_on")} /></Field>
        <Field label={`Odometer (${distanceLabel(v.odometer_unit)})`} htmlFor="odometer" error={e.odometer?.message}><Input id="odometer" inputMode="numeric" placeholder="Optional" {...register("odometer")} /></Field>
      </div>
      <Field label="Priority" htmlFor="priority" hint="High priority issues also show on Home." error={e.priority?.message}>
        <Select id="priority" {...register("priority")}>{Object.entries(PRIORITIES).map(([k, label]) => <option key={k} value={k}>{label}</option>)}</Select>
      </Field>
      {issue?.fixed_on && (
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Fixed on" htmlFor="fixed_on" hint="Leave empty to open it again." error={e.fixed_on?.message}><Input id="fixed_on" type="date" {...register("fixed_on")} /></Field>
          <ServiceField vehicleId={v.id} from={watch("noticed_on")} chosen={watch("service_record_id")} error={e.service_record_id?.message} {...register("service_record_id")} />
        </div>
      )}
      {!issue && (
        <Field label="Photos" htmlFor="issue_photos" hint={files.length > 1 ? `${files.length} photos chosen.` : undefined}>
          <Input id="issue_photos" type="file" multiple accept="image/jpeg,image/png,image/webp,image/heic,image/heif" className="h-auto min-h-11 py-2"
            onChange={(x) => setFiles(Array.from(x.target.files ?? []))} />
        </Field>
      )}
      <FormActions>
        <SubmitErrors errors={e} />
        <Button type="submit" disabled={formState.isSubmitting}>{formState.isSubmitting ? "Saving…" : issue ? "Save issue" : "Add issue"}</Button>
      </FormActions>
    </form>
  );
}

/** Picks the service that fixed an issue, from those done since it was noticed. */
const ServiceField = React.forwardRef<HTMLSelectElement, { vehicleId: number; from: string; chosen: string; error?: string } & React.SelectHTMLAttributes<HTMLSelectElement>>(
  function ServiceField({ vehicleId, from, chosen, error, ...props }, ref) {
    const services = (useService(vehicleId).data ?? []).filter((r) => r.service_date >= from || String(r.id) === chosen);
    // Filled in once the list is there: a select drops a value it has no option for.
    return (
      <Field label="Fixed with this service" htmlFor="service_record_id" error={error}>
        <Select id="service_record_id" key={services.length} ref={ref} {...props} defaultValue={chosen}>
          <option value="">No service record</option>
          {services.map((r) => <option key={r.id} value={r.id}>{r.type_name}, {civilDate(r.service_date)}</option>)}
        </Select>
      </Field>
    );
  });

function FixDialog({ v, issue, onClose }: { v: Vehicle; issue: Issue | null; onClose: () => void }) {
  const [logging, setLogging] = React.useState(false);
  React.useEffect(() => { if (!issue) setLogging(false); }, [issue]);
  return (
    <Dialog open={!!issue} onClose={onClose} title={logging ? "Log service" : "Mark fixed"} wide={logging}>
      {issue && (logging
        ? <ServiceForm vehicleId={v.id} isOwner={v.access === "owner"} fixes={issue.id} onSaved={onClose} />
        : <FixForm v={v} issue={issue} onSaved={onClose} onLog={() => setLogging(true)} />)}
    </Dialog>
  );
}

function FixForm({ v, issue, onSaved, onLog }: { v: Vehicle; issue: Issue; onSaved: () => void; onLog: () => void }) {
  const refresh = useRefresh();
  const services = useService(v.id);
  const [err, setErr] = React.useState<string | null>(null);
  const { register, handleSubmit, setError, setValue, watch, formState } = useForm<IssueValues>({ defaultValues: { ...issueValues(issue), fixed_on: todayISO() } });
  const e = formState.errors;
  const service = register("service_record_id");
  const submit = handleSubmit(async (values) => {
    setErr(null);
    const { body, errors } = issueBody(values);
    if (!values.fixed_on) errors.fixed_on = "Enter a date";
    if (Object.keys(errors).length) {
      for (const [k, message] of Object.entries(errors)) setError(k as keyof IssueValues, { message });
      return;
    }
    try {
      await put(`api/issues/${issue.id}`, body);
      refresh();
      onSaved();
    } catch (x) {
      setErr(applyFieldErrors(x, setError));
    }
  });
  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      <p className="font-medium wrap-anywhere">{issue.title}</p>
      {err && <ErrorBox error={new Error(err)} />}
      <ServiceField vehicleId={v.id} from={issue.noticed_on} chosen={watch("service_record_id")} error={e.service_record_id?.message} {...service}
        onChange={(x) => {
          void service.onChange(x);
          const picked = services.data?.find((r) => String(r.id) === x.target.value);
          if (picked) setValue("fixed_on", picked.service_date);
        }} />
      <Field label="Fixed on" htmlFor="fixed_on" error={e.fixed_on?.message}><Input id="fixed_on" type="date" {...register("fixed_on")} /></Field>
      <SubmitErrors errors={e} />
      <Button type="submit" disabled={formState.isSubmitting}>Mark fixed</Button>
      <p className="text-sm text-muted-foreground">Service not logged yet? <button type="button" className="min-h-11 font-medium text-foreground underline underline-offset-4" onClick={onLog}>Log it now</button></p>
    </form>
  );
}

/** Open issues in brief, for the vehicle's overview. Nothing while there are none. */
export function IssuesBox({ v, onOpen, className }: { v: Vehicle; onOpen: () => void; className?: string }) {
  const open = (useIssues(v.id).data ?? []).filter(isOpen);
  if (!open.length) return null;
  return (
    <TitledBox title="Open issues" icon={TriangleAlert} className={className}
      aside={<button type="button" className="min-h-11 text-sm font-medium underline underline-offset-4" onClick={onOpen}>View issues</button>}>
      <ul className="-my-1 divide-y">
        {open.slice(0, 4).map((x) => (
          <li key={x.id} className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 py-2">
            <span className="min-w-0 font-medium wrap-anywhere">{x.title}<span className="block text-sm font-normal text-muted-foreground">{noticed(x, v.odometer_unit)}</span></span>
            <PriorityBadge x={x} />
          </li>
        ))}
      </ul>
      {open.length > 4 && <p className="mt-2 text-sm text-muted-foreground">And {open.length - 4} more.</p>}
    </TitledBox>
  );
}
