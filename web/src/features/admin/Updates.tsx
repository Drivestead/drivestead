import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import { BellRing } from "lucide-react";
import { put } from "@/lib/api";
import { APP_NAME } from "@/lib/brand";
import { dateTime } from "@/lib/format";
import { useUpdates, type Updates } from "@/lib/updates";
import { TitledBox } from "@/components/ui/titled-box";
import { Checkbox } from "@/components/ui/input";
import { ErrorBox, Loading } from "@/components/ui/misc";

/** The version check: its two switches and what it last found. */
export function UpdatesCard() {
  const q = useUpdates();
  const qc = useQueryClient();
  const [err, setErr] = React.useState<unknown>(null);
  const [busy, setBusy] = React.useState(false);
  const u = q.data;
  const set = async (body: { check?: boolean; banner?: boolean }) => {
    setErr(null); setBusy(true);
    try {
      qc.setQueryData(["admin", "updates"], await put<Updates>("api/admin/updates", body));
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <TitledBox title="New versions" hint="Hear about a new release" icon={BellRing} className="lg:col-span-full">
      <div className="grid gap-3 text-sm">
        {q.isLoading && <Loading />}
        <ErrorBox error={err ?? q.error} />
        {u && (
          <>
            <Checkbox className="min-h-11" label="Check for new versions once a day" checked={u.check} disabled={busy}
              onChange={(e) => void set({ check: e.target.checked })} />
            <Checkbox className="min-h-11" label="Show admins a banner when there is one" checked={u.check && u.banner} disabled={busy || !u.check}
              onChange={(e) => void set({ banner: e.target.checked })} />
            {u.check && <p role="status">{statusText(u)}{u.url && <> <a href={u.url} target="_blank" rel="noreferrer" className="underline underline-offset-4">Release notes</a></>}</p>}
            <p className="text-xs text-muted-foreground">
              The server asks api.github.com for the latest release number. It sends nothing about this install, though GitHub sees the
              server's IP address. {APP_NAME} never updates itself.
            </p>
          </>
        )}
      </div>
    </TitledBox>
  );
}

function statusText(u: Updates) {
  const when = u.checked_at ? `Last checked ${dateTime(u.checked_at)}.` : "Not checked yet.";
  if (u.error) return `${when} The check failed: ${u.error}.`;
  if (!u.latest) return when;
  if (!u.release_build) return `${when} The latest release is ${u.latest}. This build (${u.current}) isn't a release, so it isn't compared.`;
  return u.available ? `${when} Version ${u.latest} is available.` : `${when} You have the latest release.`;
}
