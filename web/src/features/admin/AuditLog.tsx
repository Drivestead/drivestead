import { auditWords } from "./auditWords";
import { loadError } from "@/lib/loadError";
import * as React from "react";
import { keepPreviousData, useInfiniteQuery, useQuery, useQueryClient } from "@tanstack/react-query";
import { CalendarClock, Download, ScrollText } from "lucide-react";
import { apiUrl, ensureStepUp, get, put } from "@/lib/api";
import { clockTime, date } from "@/lib/format";
import { Button } from "@/components/ui/button";
import { TitledBox } from "@/components/ui/titled-box";
import { useConfirm } from "@/components/ui/dialog";
import { Input, Select } from "@/components/ui/input";
import { Badge, ErrorBox, Field, Loading, Notice } from "@/components/ui/misc";

type AuditEvent = {
  id: number; username: string | null; username_attempted: string | null; event: string;
  detail: string | null; ip: string | null; vehicle_name: string | null; created_at: number;
};
type Page = { events: AuditEvent[]; next_before: number | null };
type Choices = { users: { value: string; label: string }[]; vehicles: { value: string; label: string }[] };
type Settings = {
  retention_days: number; max_entries: number; retention_choices: number[]; max_choices: number[];
  entries: number; protected_days: number; limit_blocked: boolean;
};

const RETENTION: Record<number, string> = { 90: "3 months", 180: "6 months", 365: "1 year", 730: "2 years", 1825: "5 years" };

export function AuditTab() {
  const [category, setCategory] = React.useState("security");
  const [user, setUser] = React.useState("");
  const [vehicle, setVehicle] = React.useState("");
  const [text, setText] = React.useState("");
  const [q, setQ] = React.useState("");
  const [exportError, setExportError] = React.useState<unknown>(null);
  // Search once typing pauses, not on every key.
  React.useEffect(() => {
    const t = window.setTimeout(() => setQ(text.trim()), 300);
    return () => window.clearTimeout(t);
  }, [text]);

  const filters = new URLSearchParams(
    Object.entries({ category: category === "all" ? "" : category, user, vehicle, q }).filter(([, v]) => v !== ""),
  ).toString();

  const events = useInfiniteQuery({
    queryKey: ["admin", "audit", "events", filters],
    queryFn: ({ pageParam }) => get<Page>(`api/admin/audit?${filters}${pageParam ? `&before=${pageParam}` : ""}`),
    initialPageParam: 0,
    getNextPageParam: (last) => last.next_before ?? undefined,
    placeholderData: keepPreviousData,
  });
  const choices = useQuery({ queryKey: ["admin", "audit", "filters"], queryFn: () => get<Choices>("api/admin/audit/filters") });

  const download = async () => {
    setExportError(null);
    try {
      if (!(await ensureStepUp())) return;
      const a = document.createElement("a");
      a.href = apiUrl(`api/admin/audit/export?${filters}`);
      a.download = "";
      document.body.appendChild(a); a.click(); a.remove();
    } catch (e) { setExportError(e); }
  };

  const list = events.data?.pages.flatMap((p) => p.events) ?? [];
  const tone = (ev: string) => (/fail|lock|denied|reject/.test(ev) ? "destructive" : ev.endsWith(".delete") ? "warning" : "secondary");

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
      <TitledBox title="Events" hint="Who did what, and when" icon={ScrollText}
        aside={<Button variant="outline" size="sm" onClick={download}><Download /> Export CSV</Button>}>
        <div className="space-y-4">
          <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
            <Select value={category} onChange={(e) => setCategory(e.target.value)} aria-label="Kind of event">
              <option value="security">Admin and security</option>
              <option value="activity">Everyday activity</option>
              <option value="all">All events</option>
            </Select>
            <Select value={user} onChange={(e) => setUser(e.target.value)} aria-label="User">
              <option value="">All users</option>
              {choices.data?.users.map((c) => <option key={c.value} value={c.value}>{c.label}</option>)}
            </Select>
            <Select value={vehicle} onChange={(e) => setVehicle(e.target.value)} aria-label="Vehicle">
              <option value="">All vehicles</option>
              {choices.data?.vehicles.map((c) => <option key={c.value} value={c.value}>{c.label}</option>)}
            </Select>
            <Input placeholder="Search text" value={text} onChange={(e) => setText(e.target.value)} aria-label="Search audit log" />
          </div>
          {exportError ? <ErrorBox error={exportError} /> : null}
          {loadError(events) ? <ErrorBox error={loadError(events)} /> : events.isLoading ? <Loading /> : (
            <>
              <div className="relative overflow-x-auto" role="region" aria-label="Events" tabIndex={0}>
                <table className="w-full text-sm">
                  <thead className="border-b border-foreground/60 text-left text-sm text-muted-foreground">
                    <tr><th className="p-2">Time</th><th className="p-2">Event</th><th className="p-2">User</th><th className="hidden p-2 md:table-cell">IP</th><th className="hidden p-2 md:table-cell">Detail</th></tr>
                  </thead>
                  <tbody className="divide-y">
                    {list.map((e) => (
                      <tr key={e.id} className="align-top">
                        <td className="p-2 whitespace-nowrap">{date(e.created_at)}<span className="max-md:hidden">,</span> <span className="max-md:block">{clockTime(e.created_at * 1000)}</span></td>
                        <td className="p-2">
                          <Badge variant={tone(e.event)} title={e.event}>{auditWords(e.event)}</Badge>
                          {/* On a phone the detail sits under the event. */}
                          {e.detail ? <div className="mt-1 break-words text-xs text-muted-foreground md:hidden">{e.detail}</div> : null}
                        </td>
                        <td className="p-2">{e.username ?? e.username_attempted ?? "—"}</td>
                        <td className="hidden p-2 font-mono text-xs md:table-cell">{e.ip ?? "—"}</td>
                        <td className="hidden break-words p-2 text-muted-foreground md:table-cell">{e.detail ?? ""}</td>
                      </tr>
                    ))}
                    {list.length === 0 && <tr><td colSpan={5} className="p-4 text-center text-muted-foreground">No matching events.</td></tr>}
                  </tbody>
                </table>
              </div>
              {events.hasNextPage && (
                <Button variant="outline" disabled={events.isFetchingNextPage} onClick={() => void events.fetchNextPage()}>Show older events</Button>
              )}
            </>
          )}
        </div>
      </TitledBox>
      <AuditSettings />
    </div>
  );
}

function AuditSettings() {
  const settings = useQuery({ queryKey: ["admin", "audit", "settings"], queryFn: () => get<Settings>("api/admin/audit/settings") });
  if (loadError(settings)) return <ErrorBox error={loadError(settings)} />;
  if (!settings.data) return null;
  // Keyed so the form starts again from what was saved.
  return <AuditSettingsForm key={`${settings.data.retention_days}-${settings.data.max_entries}`} saved={settings.data} />;
}

function AuditSettingsForm({ saved }: { saved: Settings }) {
  const qc = useQueryClient();
  const confirm = useConfirm();
  const [days, setDays] = React.useState(saved.retention_days);
  const [max, setMax] = React.useState(saved.max_entries);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState<unknown>(null);

  const save = async () => {
    setError(null); setBusy(true);
    try {
      if (!(await ensureStepUp())) return;
      const body = { retention_days: days, max_entries: max };
      const { removed } = await put<{ removed: number }>("api/admin/audit/settings", { ...body, dry_run: true });
      if (removed > 0 && !confirm(`This permanently deletes ${removed.toLocaleString()} audit log entries now. Continue?`)) return;
      await put("api/admin/audit/settings", body);
      await qc.invalidateQueries({ queryKey: ["admin", "audit"] });
    } catch (e) { setError(e); } finally { setBusy(false); }
  };

  return (
    <TitledBox title="How long the log is kept" hint="Older entries are removed by themselves" icon={CalendarClock}>
      <div className="space-y-3">
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label="Keep entries for" htmlFor="audit-days">
            <Select id="audit-days" value={days} onChange={(e) => setDays(Number(e.target.value))}>
              {saved.retention_choices.map((d) => <option key={d} value={d}>{RETENTION[d] ?? `${d} days`}</option>)}
            </Select>
          </Field>
          <Field label="Maximum number of entries" htmlFor="audit-max">
            <Select id="audit-max" value={max} onChange={(e) => setMax(Number(e.target.value))}>
              {saved.max_choices.map((n) => <option key={n} value={n}>{n === 0 ? "No limit" : n.toLocaleString()}</option>)}
            </Select>
          </Field>
        </div>
        <p className="text-xs text-muted-foreground">
          {saved.entries.toLocaleString()} entries now. Over the maximum, the oldest everyday entries are removed first. Admin and security events are
          always kept for {saved.protected_days} days, whatever the maximum. Checked every 10 minutes.
        </p>
        {saved.limit_blocked && (
          <Notice>The maximum can't be met: there are more admin and security events from the last {saved.protected_days} days than it allows.</Notice>
        )}
        {error ? <ErrorBox error={error} /> : null}
        <Button disabled={busy || (days === saved.retention_days && max === saved.max_entries)} onClick={() => void save()}>Save</Button>
      </div>
    </TitledBox>
  );
}
