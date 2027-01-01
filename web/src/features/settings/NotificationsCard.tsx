import { loadError } from "@/lib/loadError";
import { APP_NAME } from "@/lib/brand";
import { parseNumber } from "@/lib/numbers";
import * as React from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Bell, BellOff, Smartphone, Trash2, TrendingDown } from "lucide-react";
import { del, get, post, put } from "@/lib/api";
import { date, dateTime } from "@/lib/format";
import { useShown } from "@/lib/features";
import { useUser } from "@/features/auth/auth";
import { browserSubscription, confirmPush, enablePush, needsHomeScreen, pushSupported } from "@/lib/push";
import { Button } from "@/components/ui/button";
import { TitledBox } from "@/components/ui/titled-box";
import { useConfirm } from "@/components/ui/dialog";
import { Checkbox, Input, Select } from "@/components/ui/input";
import { Badge, ErrorBox, Field, Loading, Notice } from "@/components/ui/misc";

type Sub = { id: number; name: string; current: boolean; created_at: number; last_success_at: number | null };
type Status = { public_key: string; subscriptions: Sub[] };

type Kind = "service" | "document" | "warranty" | "economy" | "backup";
type Channels = { email: boolean; push: boolean };
type Choices = {
  alerts: Partial<Record<Kind, Channels>>;
  email_ready: boolean;
  push_devices: number;
  backup_email_on: boolean;
  economy: Economy;
};
type Economy = { enabled: boolean; percent: number };

const PERCENTS = [10, 15, 20, 25];

const KINDS: { kind: Kind; label: string; hint: string }[] = [
  { kind: "service", label: "Service due", hint: "Approaching, due or past due" },
  { kind: "document", label: "Document expiry", hint: "Registration, insurance and the like" },
  { kind: "warranty", label: "Warranty ending", hint: "Once when the end is near, once when it ends" },
  { kind: "economy", label: "Fuel economy drop", hint: "A vehicle uses noticeably more fuel than usual" },
  { kind: "backup", label: "Backup failures", hint: "Admins: a backup failed or is overdue" },
];

/** The switch and threshold of the fuel economy drop alert. */
function EconomyChoices({ value, unit, disabled, onChange }: {
  value: Economy; unit: string; disabled: boolean; onChange: (v: Economy) => void;
}) {
  const [other, setOther] = React.useState(false);
  const [typed, setTyped] = React.useState<string | null>(null);
  const [bad, setBad] = React.useState(false);
  const custom = other || !PERCENTS.includes(value.percent);
  // For L/100 km a worse figure is a higher one.
  const label = unit === "l_100km" ? "Alert me when fuel use rises by" : "Alert me when economy drops by";
  const commit = () => {
    if (typed === null) return;
    const n = parseNumber(typed, "whole");
    // Keep what was typed on screen, marked, when it can't be used.
    if (n === undefined || n === null || n < 5 || n > 50) {
      setBad(true);
      return;
    }
    setBad(false);
    setTyped(null);
    if (n !== value.percent) onChange({ ...value, percent: n });
  };
  return (
    <fieldset className="grid gap-2">
      <legend className="sr-only">Fuel economy drop</legend>
      <Checkbox className="min-h-11" label="Watch my vehicles for a drop in fuel economy" disabled={disabled}
        checked={value.enabled} onChange={(e) => onChange({ ...value, enabled: e.target.checked })} />
      {value.enabled && (
        <div className="flex flex-wrap items-end gap-3">
          <Field label={label} htmlFor="drop_pct">
            <Select id="drop_pct" className="w-32" disabled={disabled} value={custom ? "other" : String(value.percent)}
              onChange={(e) => {
                setOther(e.target.value === "other");
                if (e.target.value !== "other") onChange({ ...value, percent: Number(e.target.value) });
              }}>
              {PERCENTS.map((p) => <option key={p} value={p}>{p}%</option>)}
              <option value="other">Other</option>
            </Select>
          </Field>
          {custom && (
            <Field label="Percent, 5 to 50" htmlFor="drop_pct_other" error={bad ? "Enter a number from 5 to 50" : undefined}>
              <Input id="drop_pct_other" className="w-28" inputMode="numeric" pattern="[0-9]*" disabled={disabled}
                value={typed ?? String(value.percent)} onChange={(e) => setTyped(e.target.value)} onBlur={commit}
                onKeyDown={(e) => { if (e.key === "Enter") commit(); }} />
            </Field>
          )}
        </div>
      )}
      <p className="text-xs text-muted-foreground">
        Compares a vehicle's last three full tanks with the usual for the ten before them, when you log a full tank. It needs at least
        eight full tanks with a figure. A lower percentage catches problems sooner and raises more false alarms.
      </p>
    </fieldset>
  );
}

/** Email and push for each kind of alert. Each tick is saved at once. */
function AlertChoices({ children }: { children: React.ReactNode }) {
  const qc = useQueryClient();
  const choices = useQuery({ queryKey: ["notifications"], queryFn: () => get<Choices>("api/account/notifications"), staleTime: 0 });
  const [err, setErr] = React.useState<unknown>(null);
  const [busy, setBusy] = React.useState(false);
  const shown = useShown();
  const user = useUser();
  if (choices.isLoading) return <Loading />;
  if (loadError(choices) || !choices.data) return <ErrorBox error={loadError(choices)} />;
  const d = choices.data;
  const save = async (body: { alerts?: Choices["alerts"]; economy?: Economy }) => {
    setErr(null); setBusy(true);
    try {
      qc.setQueryData(["notifications"], await put<Choices>("api/account/notifications", body));
      // A vehicle's alert depends on the switch and the threshold.
      if (body.economy) void qc.invalidateQueries({ queryKey: ["fuel"] });
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };
  const set = (kind: Kind, c: Channels) => save({ alerts: { [kind]: c } });
  const box = "size-5 rounded border-input accent-[var(--primary)]";
  return (
    <>
    <TitledBox title="Notifications" hint="What we alert you about. Saved as you choose" icon={Bell}>
    <div className="grid gap-2 text-sm">
      {err != null && <ErrorBox error={err} />}
      {!d.email_ready && <Notice>Email can't reach you yet: add and verify an address on the Profile tab, and the server needs email set up by an administrator.</Notice>}
      {d.push_devices === 0 && <Notice>Push isn't set up on any device yet. Turn it on under Push devices.</Notice>}
      <table className="w-full">
        <thead>
          <tr className="text-left text-xs text-muted-foreground">
            <th className="py-1 font-medium">Alert</th>
            <th className="w-14 py-1 text-center font-medium">Email</th>
            <th className="w-14 py-1 text-center font-medium">Push</th>
          </tr>
        </thead>
        <tbody className="divide-y">
          {KINDS.map(({ kind, label, hint }) => {
            const c = d.alerts[kind];
            if (!c) return null;
            return (
              <tr key={kind}>
                <th scope="row" className="py-2 pr-2 text-left font-medium">
                  {label}
                  <span className="block text-xs font-normal text-muted-foreground">{hint}</span>
                  {kind === "backup" && !d.backup_email_on && (
                    <span className="block text-xs font-normal text-muted-foreground">Backup alert email is off under Admin, Backup.</span>
                  )}
                </th>
                <td className="text-center">
                  <input type="checkbox" className={box} aria-label={`${label} by email`} disabled={busy}
                    checked={c.email} onChange={(e) => void set(kind, { ...c, email: e.target.checked })} />
                </td>
                <td className="text-center">
                  <input type="checkbox" className={box} aria-label={`${label} by push`} disabled={busy}
                    checked={c.push} onChange={(e) => void set(kind, { ...c, push: e.target.checked })} />
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
      <p className="text-xs text-muted-foreground">
        {shown("reports") && "Scheduled reports are set up on the Reports page. "}Sign-in codes and security emails, such as a locked account or a changed password, are always sent.
      </p>
    </div>
    </TitledBox>
    <div className="grid grid-cols-[minmax(0,1fr)] content-start gap-4">
      <TitledBox title="Fuel economy drop" hint="When a vehicle starts to use more fuel" icon={TrendingDown}>
        <div className="text-sm"><EconomyChoices value={d.economy} unit={user.economy_unit} disabled={busy} onChange={(economy) => void save({ economy })} /></div>
      </TitledBox>
      {children}
    </div>
    </>
  );
}

export function NotificationsCard() {
  const qc = useQueryClient();
  const confirm = useConfirm();
  const status = useQuery({
    queryKey: ["push"],
    queryFn: async () => {
      // Confirm first, so "This device" is accurate.
      const here = await confirmPush().catch(() => false);
      return { ...(await get<Status>("api/account/push")), here };
    },
  });
  const [err, setErr] = React.useState<unknown>(null);
  const [msg, setMsg] = React.useState<string | null>(null);
  const [busy, setBusy] = React.useState(false);
  const list = status.data?.subscriptions ?? [];
  const here = status.data?.here ? list.find((s) => s.current) : undefined;

  const run = async (fn: () => Promise<void>) => {
    setErr(null); setMsg(null); setBusy(true);
    try {
      await fn();
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
      await qc.invalidateQueries({ queryKey: ["push"] });
      await qc.invalidateQueries({ queryKey: ["notifications"] });
    }
  };
  const turnOn = () => run(async () => {
    await enablePush(status.data!.public_key);
    setMsg("Notifications are on for this device.");
  });
  const remove = (s: Sub) => {
    const mine = s.id === here?.id;
    if (!confirm(mine ? "Turn off notifications on this device?" : `Stop sending notifications to "${s.name}"?`)) return;
    void run(async () => {
      await del(`api/account/push/subscriptions/${s.id}`);
      if (mine) await (await browserSubscription())?.unsubscribe();
    });
  };
  const test = (s: Sub) => run(async () => {
    await post(`api/account/push/subscriptions/${s.id}/test`);
    setMsg("Test sent. It should appear within a minute.");
  });

  return (
    <AlertChoices>
    <TitledBox title="Push devices" hint="The phones and computers that get alerts" icon={Smartphone}>
      <div className="grid gap-3 text-sm">
        <p className="text-muted-foreground">
          Push goes to the devices listed here. Each one is turned on separately. Vehicle and item names can show on a locked screen.
        </p>
        {err != null && <ErrorBox error={err} />}
        {msg && <Notice>{msg}</Notice>}
        {status.error && <ErrorBox error={status.error} />}
        {status.isLoading ? <Loading /> : (
          <>
            {!here && (needsHomeScreen() ? (
              <Notice>On iPhone and iPad, add {APP_NAME} to your Home Screen (Share, then Add to Home Screen), open it from there and turn notifications on here. Needs iOS 16.4 or later.</Notice>
            ) : !pushSupported() ? (
              <Notice>This browser doesn't support notifications.</Notice>
            ) : (
              <Button type="button" className="h-auto min-h-10 whitespace-normal justify-self-start" disabled={busy || !status.data} onClick={turnOn}>
                <Bell /> Turn on notifications
              </Button>
            ))}
            {list.length > 0 && (
              <ul className="divide-y">
                {list.map((s) => (
                  <li key={s.id} className="flex flex-wrap items-center gap-2 py-2">
                    <Smartphone className="size-4 shrink-0 text-muted-foreground" aria-hidden />
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2">
                        <span className="truncate font-medium">{s.name}</span>
                        {s.id === here?.id && <Badge className="shrink-0 whitespace-nowrap">This device</Badge>}
                      </div>
                      <div className="text-xs text-muted-foreground">
                        Added {date(s.created_at)}, {s.last_success_at ? `last sent ${dateTime(s.last_success_at)}` : "nothing sent yet"}
                      </div>
                    </div>
                    <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => test(s)}>Send test</Button>
                    <Button type="button" variant="ghost" size="icon" disabled={busy} aria-label={`Turn off notifications for ${s.name}`} onClick={() => remove(s)}>
                      {s.id === here?.id ? <BellOff /> : <Trash2 />}
                    </Button>
                  </li>
                ))}
              </ul>
            )}
          </>
        )}
      </div>
    </TitledBox>
    </AlertChoices>
  );
}
