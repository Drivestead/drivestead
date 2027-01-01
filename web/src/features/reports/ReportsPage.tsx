import { loadError } from "@/lib/loadError";
import * as React from "react";
import { HiddenNote } from "@/components/HiddenNote";
import { Link, useNavigate } from "react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { FileChartColumn, History, Pencil, Plus, Send, Trash2 } from "lucide-react";
import { del, post } from "@/lib/api";
import type { Report, ReportRun, ReportsResponse } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { useConfirm } from "@/components/ui/dialog";
import { Badge, EmptyState, ErrorBox, Loading, Notice, PageHeader } from "@/components/ui/misc";
import { useReports } from "./queries";
import { periodText, scheduleText } from "./reportFormat";

export function zonedDateTime(unix: number, tz: string): string {
  try {
    return new Date(unix * 1000).toLocaleString(undefined, { timeZone: tz, dateStyle: "medium", timeStyle: "short" });
  } catch {
    return new Date(unix * 1000).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
  }
}

export function StatusBadge({ status }: { status: Report["last_status"] }) {
  if (!status) return null;
  if (status === "sent") return <Badge variant="success">Sent</Badge>;
  if (status === "failed") return <Badge variant="destructive">Send failed</Badge>;
  return <Badge variant="secondary">Not emailed</Badge>;
}

export function sendResultText(run: ReportRun): string {
  if (run.status === "sent") return "Report sent to your email.";
  if (run.status === "failed") return `Report generated, but the email failed: ${run.error ?? "unknown error"}`;
  return `Report generated and saved in history. ${run.error ?? ""}`.trim();
}

export function ReportsPage() {
  const q = useReports();
  const navigate = useNavigate();
  if (q.isLoading) return <Loading />;
  if (loadError(q)) return <ErrorBox error={loadError(q)} />;
  const data = q.data!;
  const full = data.reports.length >= data.max_reports;
  return (
    <>
      <PageHeader
        title="Reports"
        actions={<Button disabled={full} title={full ? `Up to ${data.max_reports} reports` : undefined} onClick={() => navigate("/reports/new")}><Plus /> New report</Button>}
      />
      <HiddenNote feature="reports" />
      <p className="mb-4 text-sm text-muted-foreground">Pick the figures, vehicles and period, then get them by email on a schedule or on demand.</p>
      {!data.email_ready && data.email_note && (
        <Notice className="mb-4">{data.email_note} Until then, reports are saved in their history but not emailed.</Notice>
      )}
      {data.reports.length === 0 ? (
        <EmptyState icon={<FileChartColumn className="size-8" />} title="No reports yet">
          Start from a monthly summary (distance, fuel economy, fuel spend and total spend, sent on the 1st) and change anything you like.
          <div className="mt-3"><Button asChild><Link to="/reports/new">Create monthly summary</Link></Button></div>
        </EmptyState>
      ) : (
        <div className="grid gap-3">
          {data.reports.map((r) => <ReportCard key={r.id} r={r} data={data} />)}
        </div>
      )}
    </>
  );
}

function ReportCard({ r, data }: { r: Report; data: ReportsResponse }) {
  const qc = useQueryClient();
  const confirm = useConfirm();
  const [msg, setMsg] = React.useState<{ text: string; error?: boolean } | null>(null);
  const send = useMutation({
    mutationFn: () => post<ReportRun>(`api/reports/${r.id}/send`),
    onSuccess: (run) => { setMsg({ text: sendResultText(run), error: run.status === "failed" }); qc.invalidateQueries({ queryKey: ["reports"] }); },
    onError: (e) => setMsg({ text: e instanceof Error ? e.message : "Send failed", error: true }),
  });
  const remove = useMutation({
    mutationFn: () => del(`api/reports/${r.id}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["reports"] }),
  });
  const labels = new Map(data.catalogue.map((m) => [m.key, m.label]));
  const metrics = r.metrics.map((k) => labels.get(k) ?? k);
  const vehicles = r.vehicle_scope === "all" ? "All vehicles" : `${r.vehicle_ids.length} vehicle${r.vehicle_ids.length === 1 ? "" : "s"}`;
  return (
    <Card>
      <CardContent className="grid gap-3 pt-4 sm:grid-cols-[1fr_auto] sm:items-start">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2">
            <Link to={`/reports/${r.id}`} className="font-semibold hover:underline">{r.name}</Link>
            <StatusBadge status={r.last_status} />
          </div>
          <p className="text-sm text-muted-foreground">{periodText(r)}, {vehicles}, {scheduleText(r)}</p>
          <p className="mt-1 truncate text-sm">{metrics.join(", ")}</p>
          {r.next_run_at && <p className="mt-1 text-xs text-muted-foreground">Next send: {zonedDateTime(r.next_run_at, data.timezone)}</p>}
          {msg && <p role="status" className={`mt-2 text-sm ${msg.error ? "text-destructive" : "text-success"}`}>{msg.text}</p>}
        </div>
        <div className="flex flex-wrap gap-2 sm:justify-end">
          <Button variant="outline" size="sm" onClick={() => send.mutate()} disabled={send.isPending}><Send /> {send.isPending ? "Sending…" : "Send now"}</Button>
          <Button variant="outline" size="sm" asChild><Link to={`/reports/${r.id}`}><Pencil /> Edit</Link></Button>
          <Button variant="outline" size="sm" asChild><Link to={`/reports/${r.id}?tab=history`} aria-label="History"><History /><span className="hidden sm:inline">History</span></Link></Button>
          <Button variant="ghost" size="sm" aria-label={`Delete ${r.name}`} disabled={remove.isPending}
            onClick={() => { if (confirm(`Delete "${r.name}" and its history?`)) remove.mutate(); }}><Trash2 /></Button>
        </div>
      </CardContent>
    </Card>
  );
}
