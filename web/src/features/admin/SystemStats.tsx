import { loadError } from "@/lib/loadError";
import * as React from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Archive, Car, CheckCircle2, Database, HardDrive, KeyRound, RefreshCw, Server, TriangleAlert, type LucideIcon } from "lucide-react";
import { get, post } from "@/lib/api";
import { bytes, dateTime, num } from "@/lib/format";
import { Button } from "@/components/ui/button";
import { TitledBox } from "@/components/ui/titled-box";
import { Badge, ErrorBox, Loading } from "@/components/ui/misc";
import { UpdatesCard } from "./Updates";

type SystemStats = {
  records: {
    users: number; users_disabled: number; vehicles: number; fuel_logs: number; service_records: number;
    upgrades: number; expenses: number; documents: number; reminders: number; reports: number; audit_events: number;
  };
  storage: {
    database_bytes: number; photos: number; receipts: number; document_files: number; file_bytes: number;
    data_free_bytes: number | null;
  };
  backups: {
    schedule_on: boolean; count: number | null; total_bytes: number; last_success_at: number; last_error_at: number;
    free_bytes: number | null; separate_volume: boolean; cloud_on: boolean; cloud_last_upload_at: number; cloud_failing: boolean;
  };
  database: { sqlite_version: string; schema_version: number; schema_current: boolean };
  activity: {
    active_sessions: number; remembered_devices: number; api_keys_active: number; api_keys_expiring: number;
    failed_sign_ins_day: number; failed_sign_ins_week: number; lockouts_week: number;
  };
  app: {
    version: string; started_at: number; memory_bytes: number; email_configured: boolean;
    jobs_ran_at: number; jobs_ok: boolean;
  };
};

type CheckResult = { ok: boolean; problems: string[]; duration_ms: number; checked_at: number };

const when = (unix: number) => (unix > 0 ? dateTime(unix) : "Never");

function Section({ title, hint, icon, rows, children }: { title: string; hint: string; icon: LucideIcon; rows: [string, React.ReactNode][]; children?: React.ReactNode }) {
  return (
    <TitledBox title={title} hint={hint} icon={icon}>
      <div className="grid gap-3 text-sm">
        <dl className="grid grid-cols-[1fr_auto] gap-x-4 gap-y-2">
          {rows.map(([label, value]) => (
            <div key={label} className="contents">
              <dt className="text-muted-foreground">{label}</dt>
              <dd className="text-right tabular-nums">{value}</dd>
            </div>
          ))}
        </dl>
        {children}
      </div>
    </TitledBox>
  );
}

/** Totals and health for admins. It never shows anyone's records. */
export function SystemTab() {
  const q = useQuery({
    queryKey: ["admin", "system"],
    queryFn: () => get<SystemStats>("api/admin/system"),
    staleTime: 0,
  });
  const check = useMutation({ mutationFn: () => post<CheckResult>("api/admin/system/integrity-check") });
  if (q.isLoading) return <Loading />;
  if (loadError(q)) return <ErrorBox error={loadError(q)} />;
  const { records: r, storage: s, backups: b, database: d, activity: a, app } = q.data!;
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4 lg:grid-cols-2">
      <div className="flex justify-end lg:col-span-full">
        <Button variant="outline" size="sm" onClick={() => q.refetch()} disabled={q.isFetching}>
          <RefreshCw className={q.isFetching ? "size-4 animate-spin" : "size-4"} /> Refresh
        </Button>
      </div>
      <UpdatesCard />
      <Section
        title="Records"
        hint="How much is stored, for all users"
        icon={Car}
        rows={[
          ["Users", r.users_disabled > 0 ? `${num(r.users)} (${num(r.users_disabled)} disabled)` : num(r.users)],
          ["Vehicles", num(r.vehicles)],
          ["Fill-ups", num(r.fuel_logs)],
          ["Services", num(r.service_records)],
          ["Upgrades", num(r.upgrades)],
          ["Other expenses", num(r.expenses)],
          ["Documents", num(r.documents)],
          ["Scheduled services", num(r.reminders)],
          ["Reports", num(r.reports)],
          ["Audit log entries", num(r.audit_events)],
        ]}
      />
      <Section
        title="Storage"
        hint="The space it takes"
        icon={HardDrive}
        rows={[
          ["Database size", bytes(s.database_bytes)],
          ["Uploaded files", bytes(s.file_bytes)],
          ["Vehicle photos", num(s.photos)],
          ["Receipts", num(s.receipts)],
          ["Document files", num(s.document_files)],
          ["Free space for data", bytes(s.data_free_bytes)],
        ]}
      />
      <Section
        title="Backups"
        hint="The state of your copies"
        icon={Archive}
        rows={[
          ["Scheduled backups", b.schedule_on ? "On" : "Off"],
          ["Saved backups", b.count == null ? "Folder unreadable" : num(b.count)],
          ["Total size", b.count == null ? "—" : bytes(b.total_bytes)],
          ["Last successful backup", when(b.last_success_at)],
          ["Free space for backups", bytes(b.free_bytes)],
          ["Cloud copies", !b.cloud_on ? "Off" : b.cloud_failing ? <Badge variant="destructive">Failing</Badge> : "On"],
          ...(b.cloud_on ? ([["Last cloud upload", when(b.cloud_last_upload_at)]] as [string, React.ReactNode][]) : []),
        ]}
      >
        {!b.separate_volume && (
          <p className="text-muted-foreground">The backup folder has a warning. See the Backup tab.</p>
        )}
        {b.last_error_at > b.last_success_at && (
          <p className="text-destructive">The last backup attempt failed on {dateTime(b.last_error_at)}. See the Backup tab.</p>
        )}
      </Section>
      <Section
        title="Sign-ins and access"
        hint="Who and what can get in"
        icon={KeyRound}
        rows={[
          ["Active sessions", num(a.active_sessions)],
          ["Remembered devices", num(a.remembered_devices)],
          ["Active API keys", num(a.api_keys_active)],
          ["API keys expiring within 30 days", num(a.api_keys_expiring)],
          ["Failed sign-ins, last 24 hours", num(a.failed_sign_ins_day)],
          ["Failed sign-ins, last 7 days", num(a.failed_sign_ins_week)],
          ["Lockouts, last 7 days", num(a.lockouts_week)],
        ]}
      />
      <Section
        title="App"
        hint="The running program"
        icon={Server}
        rows={[
          ["Version", app.version],
          ["Running since", dateTime(app.started_at)],
          ["Memory in use", bytes(app.memory_bytes)],
          ["Email", app.email_configured ? "Set up" : "Not set up"],
          ["Scheduled jobs", app.jobs_ok ? "Running" : <Badge variant="destructive">Not running</Badge>],
        ]}
      />
      <Section
        title="Database"
        hint="Its version and health"
        icon={Database}
        rows={[
          ["SQLite version", d.sqlite_version],
          ["Schema version", d.schema_current ? num(d.schema_version) : <Badge variant="destructive">Migrations pending</Badge>],
        ]}
      >
        <div className="grid gap-2">
          <Button variant="outline" className="justify-self-start" onClick={() => check.mutate()} disabled={check.isPending}>
            <Database className="size-4" /> {check.isPending ? "Checking…" : "Check integrity"}
          </Button>
          <div aria-live="polite">
            <ErrorBox error={check.error} />
            {check.data?.ok && (
              <p className="flex items-center gap-2 text-success">
                <CheckCircle2 className="size-5" /> No problems found ({dateTime(check.data.checked_at)}).
              </p>
            )}
            {check.data && !check.data.ok && (
              <div className="rounded-md border border-destructive/40 bg-destructive/10 p-3">
                <p className="flex items-center gap-2 font-medium text-destructive">
                  <TriangleAlert className="size-4" /> Problems found. Back up the current data before changing anything.
                </p>
                <ul className="mt-2 list-disc pl-5 font-mono text-xs">
                  {check.data.problems.map((p) => <li key={p}>{p}</li>)}
                </ul>
              </div>
            )}
          </div>
        </div>
      </Section>
    </div>
  );
}
