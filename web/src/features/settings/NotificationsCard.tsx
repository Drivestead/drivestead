import { APP_NAME } from "@/lib/brand";
import * as React from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Bell, BellOff, Smartphone, Trash2 } from "lucide-react";
import { del, get, post } from "@/lib/api";
import { date, dateTime } from "@/lib/format";
import { browserSubscription, confirmPush, enablePush, needsHomeScreen, pushSupported } from "@/lib/push";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { useConfirm } from "@/components/ui/dialog";
import { Badge, ErrorBox, Loading, Notice } from "@/components/ui/misc";

type Sub = { id: number; name: string; current: boolean; created_at: number; last_success_at: number | null };
type Status = { public_key: string; subscriptions: Sub[] };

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
    <Card>
      <CardHeader><CardTitle>Notifications</CardTitle></CardHeader>
      <CardContent className="grid gap-3 text-sm">
        <p className="text-muted-foreground">
          Get service and document reminders as notifications, alongside email or instead of it (untick the email box above).
          Each device is turned on separately. Vehicle and item names can show on a locked screen.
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
              <Button type="button" className="justify-self-start" disabled={busy || !status.data} onClick={turnOn}>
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
                        Added {date(s.created_at)} · {s.last_success_at ? `last sent ${dateTime(s.last_success_at)}` : "nothing sent yet"}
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
      </CardContent>
    </Card>
  );
}
