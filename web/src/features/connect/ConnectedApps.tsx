import * as React from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { del, get } from "@/lib/api";
import { dateTime } from "@/lib/format";
import type { ConnectedApp } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { useConfirm } from "@/components/ui/dialog";
import { ErrorBox } from "@/components/ui/misc";

/** Apps that signed in: the caller's own, or everyone's for an admin. */
export function useConnectedApps(admin: boolean) {
  const path = admin ? "api/admin/apps" : "api/account/apps";
  return useQuery({ queryKey: ["apps", path], queryFn: () => get<ConnectedApp[]>(path) });
}

export function ConnectedAppList({ apps, admin }: { apps: ConnectedApp[]; admin: boolean }) {
  const qc = useQueryClient();
  const confirm = useConfirm();
  const [err, setErr] = React.useState<unknown>(null);
  const disconnect = async (a: ConnectedApp) => {
    if (!confirm(`Disconnect "${a.name}"? It stops reading immediately.`)) return;
    setErr(null);
    try {
      await del(`${admin ? "api/admin/apps" : "api/account/apps"}/${a.id}`);
      void qc.invalidateQueries({ queryKey: ["apps"] });
    } catch (e) { setErr(e); }
  };
  return (
    <div className="grid gap-2">
      {err != null && <ErrorBox error={err} />}
      <ul className="divide-y">
        {apps.map((a) => (
          <li key={a.id} className="flex flex-wrap items-center justify-between gap-2 py-2">
            <div className="min-w-0 wrap-anywhere">
              <div className="font-medium">{a.name}</div>
              <div className="text-xs text-muted-foreground">
                {a.local ? "An app on a computer (localhost)" : a.host}
                {admin ? `, acts as ${a.username}` : ""}, connected {dateTime(a.created_at)}
                {a.last_used_at ? `, last used ${dateTime(a.last_used_at)}` : ", never used"}
              </div>
            </div>
            <Button variant="ghost" size="sm" onClick={() => void disconnect(a)}>Disconnect</Button>
          </li>
        ))}
      </ul>
    </div>
  );
}
