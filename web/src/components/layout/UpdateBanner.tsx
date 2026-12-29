import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import { post } from "@/lib/api";
import { APP_NAME } from "@/lib/brand";
import { useUpdates } from "@/lib/updates";
import { Button } from "@/components/ui/button";

/** Tells admins about a newer release, once they have turned the check on. */
export function UpdateBanner() {
  const q = useUpdates();
  const qc = useQueryClient();
  const [busy, setBusy] = React.useState(false);
  const u = q.data;
  if (!u?.banner || !u.available || u.dismissed) return null;
  const dismiss = async () => {
    setBusy(true);
    try {
      qc.setQueryData(["admin", "updates"], await post("api/admin/updates/dismiss", { version: u.latest }));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div role="status" className="pull-along border-b bg-muted text-sm">
      <div className="mx-auto flex max-w-6xl flex-wrap items-center gap-x-4 gap-y-1 px-4 py-2">
      <p className="min-w-0 flex-1">
        <strong>{APP_NAME} {u.latest} is available.</strong> You are running {u.current}.{" "}
        <a href={u.url} target="_blank" rel="noreferrer" className="underline underline-offset-4">Release notes</a>
      </p>
      <Button type="button" variant="ghost" size="sm" className="min-h-10" disabled={busy} onClick={dismiss}>Dismiss</Button>
      </div>
    </div>
  );
}
