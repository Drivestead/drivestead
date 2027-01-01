import { loadError } from "@/lib/loadError";
import * as React from "react";
import { HiddenNote } from "@/components/HiddenNote";
import { useNavigate, useParams, useSearchParams } from "react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, Eye, Send } from "lucide-react";
import { ApiError, apiUrl, post, put } from "@/lib/api";
import { useVehicles } from "@/lib/queries";
import { civilDate, vehicleTitle } from "@/lib/format";
import type { Frequency, PeriodKind, ReportInput, ReportMetric, ReportLayout, ReportResult, ReportRun, Report } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog } from "@/components/ui/dialog";
import { Checkbox, Input, Select } from "@/components/ui/input";
import { BackLink } from "@/components/ui/back-link";
import { ErrorBox, Field, Loading, Notice, PageHeader, Spinner, Tabs } from "@/components/ui/misc";
import { useReport, useReportRun, useReportRuns, useReports } from "./queries";
import { EmailPreview } from "./EmailPreview";
import { ReportView } from "./ReportView";
import { StatusBadge, sendResultText, zonedDateTime } from "./ReportsPage";
import { frequencyLabels, hourLabel, monthlyPreset, ordinal, periodLabels, scheduleText, toInput, weekdays } from "./reportFormat";
import { LeaveGuard } from "@/lib/leave";

/** Debounce a value so the live preview doesn't fire on every keystroke. */
function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = React.useState(value);
  React.useEffect(() => {
    const t = setTimeout(() => setV(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return v;
}

export function ReportEditorPage() {
  const { id: idParam } = useParams();
  const id = idParam && idParam !== "new" ? Number(idParam) : undefined;
  const list = useReports();
  const existing = useReport(id);
  const [params, setParams] = useSearchParams();
  const tab = (params.get("tab") === "history" && id ? "history" : "setup") as "setup" | "history";

  if (list.isLoading || (id && existing.isLoading)) return <Loading />;
  if (loadError(list)) return <ErrorBox error={loadError(list)} />;
  if (loadError(existing)) return <ErrorBox error={loadError(existing)} />;
  const report = existing.data;
  return (
    <>
      <PageHeader
        back={<BackLink to="/reports">Reports</BackLink>}
        title={report ? report.name : "New report"}
        description={report ? scheduleText(report) : undefined}
        tabs={id && (
          <Tabs value={tab} onChange={(t) => setParams(t === "history" ? { tab: "history" } : {}, { replace: true })}
            tabs={[{ value: "setup", label: "Setup" }, { value: "history", label: "History" }]} />
        )}
      />
      <HiddenNote feature="reports" />
      {tab === "history" && id
        ? <RunHistory reportId={id} timezone={list.data!.timezone} />
        : <ReportForm key={report?.id ?? "new"} report={report} catalogue={list.data!.catalogue} groups={list.data!.groups}
            emailReady={list.data!.email_ready} emailNote={list.data!.email_note} timezone={list.data!.timezone} />}
    </>
  );
}

function ReportForm({ report, catalogue, groups, emailReady, emailNote, timezone }: {
  report?: Report; catalogue: ReportMetric[]; groups: string[]; emailReady: boolean; emailNote: string; timezone: string;
}) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const vehicles = useVehicles();
  const [draft, setDraft] = React.useState<ReportInput>(() => (report ? toInput(report) : monthlyPreset));
  const [errors, setErrors] = React.useState<Record<string, string>>({});
  const [formError, setFormError] = React.useState<string | null>(null);
  const [sendMsg, setSendMsg] = React.useState<{ text: string; error?: boolean } | null>(null);
  const [showPreview, setShowPreview] = React.useState(false);
  const set = <K extends keyof ReportInput>(k: K, v: ReportInput[K]) => setDraft((d) => ({ ...d, [k]: v }));

  const byGroup = groups.map((g) => ({ group: g, metrics: catalogue.filter((m) => m.group === g) })).filter((g) => g.metrics.length);
  const toggleMetric = (key: string, on: boolean) =>
    set("metrics", on ? [...draft.metrics, key] : draft.metrics.filter((k) => k !== key));
  const toggleVehicle = (vid: number, on: boolean) =>
    set("vehicle_ids", on ? [...draft.vehicle_ids, vid] : draft.vehicle_ids.filter((x) => x !== vid));

  // Live preview of the unsaved definition.
  const debounced = useDebounced(draft, 400);
  const previewable = debounced.metrics.length > 0 && (debounced.vehicle_scope === "all" || debounced.vehicle_ids.length > 0) &&
    (debounced.period_kind !== "last_n_days" || (debounced.period_days ?? 0) > 0);
  const preview = useQuery({
    queryKey: ["report-preview", debounced],
    queryFn: () => post<ReportResult & { view: ReportLayout }>("api/reports/preview", { ...debounced, name: debounced.name.trim() || "Untitled report" }),
    enabled: previewable,
    placeholderData: (prev) => prev,
    retry: false,
  });

  // Ask before leaving with edits that aren't saved.
  const [baseline, setBaseline] = React.useState(() => JSON.stringify(draft));
  const changed = JSON.stringify(draft) !== baseline;
  const changedRef = React.useRef(false);
  changedRef.current = changed;

  const save = useMutation({
    mutationFn: (body: ReportInput) => (report ? put<Report>(`api/reports/${report.id}`, body) : post<Report>("api/reports", body)),
    onSuccess: (saved) => {
      qc.invalidateQueries({ queryKey: ["reports"] });
      setBaseline(JSON.stringify(draft));
      changedRef.current = false;
      if (!report) navigate(`/reports/${saved.id}`, { replace: true });
      else setSendMsg({ text: "Saved." });
    },
    onError: (e) => {
      if (e instanceof ApiError && Object.keys(e.fields).length) {
        setErrors(e.fields);
        setFormError("Check the highlighted fields.");
      } else setFormError(e instanceof Error ? e.message : "Save failed");
    },
  });
  const send = useMutation({
    mutationFn: () => post<ReportRun>(`api/reports/${report!.id}/send`),
    onSuccess: (run) => { setSendMsg({ text: sendResultText(run), error: run.status === "failed" }); qc.invalidateQueries({ queryKey: ["reports"] }); },
    onError: (e) => setSendMsg({ text: e instanceof Error ? e.message : "Send failed", error: true }),
  });

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    setErrors({});
    setFormError(null);
    setSendMsg(null);
    save.mutate({ ...draft, metrics: draft.metrics.filter((k) => catalogue.some((m) => m.key === k)) });
  };
  const dirty = report ? JSON.stringify(toInput(report)) !== JSON.stringify(draft) : true;
  const activeVehicles = (vehicles.data ?? []).filter((v) => !v.archived || draft.vehicle_ids.includes(v.id));

  const previewPanel = (
    <Card className="lg:sticky lg:top-20 lg:border-t-0">
      <CardHeader className="flex-row items-center justify-between">
        <CardTitle>Preview</CardTitle>
        {preview.isFetching && <Spinner className="size-4" />}
      </CardHeader>
      <CardContent>
        {!previewable ? <p className="text-sm text-muted-foreground">Pick at least one metric and vehicle to see a preview.</p>
          : loadError(preview) ? <ErrorBox error={loadError(preview)} />
          : preview.data ? <EmailPreview view={preview.data.view} />
          : <Loading />}
        <p className="mt-3 text-xs text-muted-foreground">Computed from your data as of now. Nothing is saved or sent.</p>
      </CardContent>
    </Card>
  );

  return (
    <div className="grid gap-x-10 gap-y-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,26rem)]">
      <form onSubmit={submit} className="sections grid content-start gap-4" noValidate>
        {changed && <LeaveGuard dirty={changedRef} />}
        {formError && <ErrorBox error={new Error(formError)} />}
        <Card>
          <CardHeader><CardTitle>Report</CardTitle></CardHeader>
          <CardContent className="grid gap-4">
            <Field label="Name" htmlFor="name" error={errors.name}>
              <Input id="name" value={draft.name} maxLength={120} onChange={(e) => set("name", e.target.value)} aria-invalid={!!errors.name} />
            </Field>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label="Period" htmlFor="period_kind" error={errors.period_kind}
                hint={draft.period_kind.startsWith("previous") ? "The last complete one before the send date." : undefined}>
                <Select id="period_kind" value={draft.period_kind}
                  onChange={(e) => {
                    const k = e.target.value as PeriodKind;
                    setDraft((d) => ({ ...d, period_kind: k, period_days: k === "last_n_days" ? d.period_days ?? 30 : null }));
                  }}>
                  {(Object.keys(periodLabels) as PeriodKind[]).map((k) => <option key={k} value={k}>{periodLabels[k]}</option>)}
                </Select>
              </Field>
              {draft.period_kind === "last_n_days" && (
                <Field label="Number of days" htmlFor="period_days" error={errors.period_days} hint="Full days before the send date.">
                  <Input id="period_days" inputMode="numeric" value={draft.period_days ?? ""}
                    onChange={(e) => { const digits = e.target.value.replace(/\D/g, ""); set("period_days", digits === "" ? null : Number(digits)); }} />
                </Field>
              )}
            </div>
            <Checkbox label="Compare with the period before" checked={draft.compare_previous} onChange={(e) => set("compare_previous", e.target.checked)} />
          </CardContent>
        </Card>

        <Card>
          <CardHeader><CardTitle>Metrics</CardTitle></CardHeader>
          <CardContent className="grid gap-4">
            {errors.metrics && <p className="text-xs font-medium text-destructive" role="alert">{errors.metrics}</p>}
            {byGroup.map(({ group, metrics }) => (
              <fieldset key={group} className="grid gap-2">
                <legend className="mb-1 text-sm font-semibold">{group}</legend>
                <div className="grid gap-2 sm:grid-cols-2">
                  {metrics.map((m) => (
                    <Checkbox key={m.key} label={<span title={m.help || undefined}>{m.label}</span>}
                      checked={draft.metrics.includes(m.key)} onChange={(e) => toggleMetric(m.key, e.target.checked)} />
                  ))}
                </div>
              </fieldset>
            ))}
            {draft.metrics.some((k) => !catalogue.find((m) => m.key === k)) && (
              <Notice>Some metrics in this report are no longer available (for example a removed expense category). Saving drops them.</Notice>
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader><CardTitle>Vehicles</CardTitle></CardHeader>
          <CardContent className="grid gap-3">
            <Select aria-label="Vehicle scope" value={draft.vehicle_scope} onChange={(e) => set("vehicle_scope", e.target.value as ReportInput["vehicle_scope"])}>
              <option value="all">All vehicles</option>
              <option value="selected">Only the vehicles I pick</option>
            </Select>
            {draft.vehicle_scope === "all" && <p className="text-xs text-muted-foreground">Includes vehicles shared with you. Ones you add or are given later are included automatically.</p>}
            {draft.vehicle_scope === "selected" && (
              <div className="grid gap-2 sm:grid-cols-2">
                {activeVehicles.map((v) => (
                  <Checkbox key={v.id} label={vehicleTitle(v) + (v.access === "owner" ? "" : " (shared)") + (v.archived ? " (archived)" : "")}
                    checked={draft.vehicle_ids.includes(v.id)} onChange={(e) => toggleVehicle(v.id, e.target.checked)} />
                ))}
                {activeVehicles.length === 0 && <p className="text-sm text-muted-foreground">No vehicles yet.</p>}
              </div>
            )}
            {errors.vehicle_ids && <p className="text-xs font-medium text-destructive" role="alert">{errors.vehicle_ids}</p>}
            <Checkbox label="Break totals down per vehicle" checked={draft.per_vehicle} onChange={(e) => set("per_vehicle", e.target.checked)} />
          </CardContent>
        </Card>

        <Card>
          <CardHeader><CardTitle>Schedule and delivery</CardTitle></CardHeader>
          <CardContent className="grid gap-4">
            {!emailReady && emailNote && <Notice>{emailNote}</Notice>}
            <div className="grid gap-3 sm:grid-cols-3">
              <Field label="Send" htmlFor="frequency" error={errors.frequency}>
                <Select id="frequency" value={draft.frequency}
                  onChange={(e) => {
                    const f = e.target.value as Frequency;
                    setDraft((d) => ({
                      ...d, frequency: f,
                      day_of_week: f === "weekly" ? d.day_of_week ?? 1 : null,
                      day_of_month: f === "monthly" || f === "quarterly" || f === "yearly" ? d.day_of_month ?? 1 : null,
                    }));
                  }}>
                  {(Object.keys(frequencyLabels) as Frequency[]).map((k) => <option key={k} value={k}>{frequencyLabels[k]}</option>)}
                </Select>
              </Field>
              {draft.frequency === "weekly" && (
                <Field label="On" htmlFor="day_of_week" error={errors.day_of_week}>
                  <Select id="day_of_week" value={draft.day_of_week ?? 1} onChange={(e) => set("day_of_week", Number(e.target.value))}>
                    {weekdays.map((d, i) => <option key={d} value={i}>{d}</option>)}
                  </Select>
                </Field>
              )}
              {(draft.frequency === "monthly" || draft.frequency === "quarterly" || draft.frequency === "yearly") && (
                <Field label="On day" htmlFor="day_of_month" error={errors.day_of_month}>
                  <Select id="day_of_month" value={draft.day_of_month ?? 1} onChange={(e) => set("day_of_month", Number(e.target.value))}>
                    {Array.from({ length: 28 }, (_, i) => i + 1).map((d) => <option key={d} value={d}>{ordinal(d)}</option>)}
                    <option value={0}>Last day</option>
                  </Select>
                </Field>
              )}
              {draft.frequency !== "none" && (
                <Field label="At" htmlFor="send_hour" error={errors.send_hour}>
                  <Select id="send_hour" value={draft.send_hour} onChange={(e) => set("send_hour", Number(e.target.value))}>
                    {Array.from({ length: 24 }, (_, h) => <option key={h} value={h}>{hourLabel(h)}</option>)}
                  </Select>
                </Field>
              )}
            </div>
            {draft.frequency !== "none" && (
              <p className="text-xs text-muted-foreground">Times are in your time zone ({timezone}), set in Settings.</p>
            )}
            {draft.frequency !== "none" && (
              <Checkbox label="Schedule is on" checked={draft.enabled} onChange={(e) => set("enabled", e.target.checked)} />
            )}
            <Checkbox label="Attach the figures as a CSV file" checked={draft.attach_csv} onChange={(e) => set("attach_csv", e.target.checked)} />
            <p className="text-xs text-muted-foreground">Reports are emailed only to your own verified address.</p>
            {report?.next_run_at && !dirty && <p className="text-sm">Next send: {zonedDateTime(report.next_run_at, timezone)}</p>}
          </CardContent>
        </Card>

        <div className="flex flex-wrap items-center gap-2">
          <Button type="submit" disabled={save.isPending || (!!report && !dirty)}>{save.isPending ? "Saving…" : report ? "Save changes" : "Create report"}</Button>
          {report && (
            <Button variant="outline" onClick={() => send.mutate()} disabled={send.isPending || dirty} title={dirty ? "Save your changes first" : undefined}>
              <Send /> {send.isPending ? "Sending…" : "Send now"}
            </Button>
          )}
          <Button variant="outline" className="lg:hidden" onClick={() => setShowPreview(true)}><Eye /> Preview</Button>
          {sendMsg && <p role="status" className={`text-sm ${sendMsg.error ? "text-destructive" : "text-success"}`}>{sendMsg.text}</p>}
        </div>
      </form>
      <div className="hidden lg:block">{previewPanel}</div>
      <Dialog open={showPreview} onClose={() => setShowPreview(false)} title="Preview" wide>
        {showPreview && (!previewable ? <p className="text-sm text-muted-foreground">Pick at least one metric and vehicle to see a preview.</p>
          : loadError(preview) ? <ErrorBox error={loadError(preview)} /> : preview.data ? <EmailPreview view={preview.data.view} /> : <Loading />)}
      </Dialog>
    </div>
  );
}

function RunHistory({ reportId, timezone }: { reportId: number; timezone: string }) {
  const runs = useReportRuns(reportId);
  const [open, setOpen] = React.useState<number | null>(null);
  const run = useReportRun(open);
  if (runs.isLoading) return <Loading />;
  if (loadError(runs)) return <ErrorBox error={loadError(runs)} />;
  if (!runs.data?.length) return <p className="text-sm text-muted-foreground">No reports generated yet. Use Send now, or wait for the schedule.</p>;
  return (
    <>
      <Card>
        <CardContent className="pt-4">
          <table className="w-full text-sm">
            <thead>
              <tr className="border-b text-left text-sm text-muted-foreground">
                <th className="py-2 pr-2 font-medium">Period</th>
                <th className="hidden py-2 pr-2 font-medium sm:table-cell">Generated</th>
                <th className="py-2 pr-2 font-medium">Status</th>
                <th className="py-2 font-medium"><span className="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody>
              {runs.data.map((r) => (
                <tr key={r.id} className="border-b last:border-0">
                  <td className="py-2 pr-2">{civilDate(r.period_start)} to {civilDate(r.period_end)}</td>
                  <td className="hidden py-2 pr-2 text-muted-foreground sm:table-cell">
                    {zonedDateTime(r.created_at, timezone)}, {r.source === "schedule" ? "scheduled" : "sent manually"}
                  </td>
                  <td className="py-2 pr-2"><span title={r.error ?? undefined}><StatusBadge status={r.status} /></span></td>
                  <td className="py-2 text-right">
                    <div className="flex justify-end gap-1">
                      <Button variant="ghost" size="sm" onClick={() => setOpen(r.id)}><Eye /> View</Button>
                      <Button variant="ghost" size="sm" asChild>
                        <a href={apiUrl(`api/report-runs/${r.id}/csv`)} aria-label="Download CSV"><Download /></a>
                      </Button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </CardContent>
      </Card>
      <p className="mt-2 text-xs text-muted-foreground">The last 36 reports are kept. Each one is a snapshot: editing old records later doesn't change it.</p>
      <Dialog open={open != null} onClose={() => setOpen(null)} title="Report" wide>
        {open != null && (run.isLoading ? <Loading /> : loadError(run) ? <ErrorBox error={loadError(run)} /> : run.data?.result && run.data.view && (
          <>
            {run.data.error && <Notice className="mb-3">{run.data.error}</Notice>}
            <EmailPreview view={run.data.view} />
            {/* The email keeps some earlier figures for its text part; the full table has them all. */}
            <details className="mt-4">
              <summary className="flex min-h-11 w-fit items-center text-sm font-medium underline underline-offset-4">All figures</summary>
              <div className="mt-3"><ReportView result={run.data.result} /></div>
            </details>
          </>
        ))}
      </Dialog>
    </>
  );
}
