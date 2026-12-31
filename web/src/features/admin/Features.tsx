import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import { put } from "@/lib/api";
import { FEATURES, useShown, type Feature } from "@/lib/features";
import type { Me } from "@/lib/types";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { ErrorBox } from "@/components/ui/misc";

/** Which optional parts of the app are on the screen, for everyone. Each tick is saved at once. */
export function FeaturesTab() {
  const qc = useQueryClient();
  const shown = useShown();
  const [err, setErr] = React.useState<unknown>(null);
  const [busy, setBusy] = React.useState(false);
  const set = async (name: Feature, on: boolean) => {
    if (busy) return;
    setErr(null); setBusy(true);
    try {
      const { hidden_features } = await put<Pick<Me, "hidden_features">>("api/admin/settings/features", { name, shown: on });
      qc.setQueryData<Me | null>(["me"], (me) => me && { ...me, hidden_features });
      // The line about the tires comes and goes with its feature.
      if (name === "tires") ["reminders", "dashboard"].forEach((k) => void qc.invalidateQueries({ queryKey: [k] }));
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Card>
      <CardHeader><CardTitle>Feature visibility</CardTitle></CardHeader>
      <CardContent className="grid gap-3 text-sm">
        <p className="max-w-3xl text-muted-foreground">
          Untick what you don't use, for a simpler app. This applies to everyone on this server; others see it the next time the app loads.
        </p>
        <ErrorBox error={err} />
        <ul className="divide-y border-y" aria-busy={busy}>
          {FEATURES.map((f) => (
            <li key={f.name}>
              <label className="flex cursor-pointer items-start gap-3 py-3">
                <input type="checkbox" className="mt-0.5 size-5 shrink-0 rounded border-input accent-[var(--primary)]"
                  aria-describedby={`feature-${f.name}`} aria-label={f.label}
                  checked={shown(f.name)} onChange={(e) => void set(f.name, e.target.checked)} />
                <span className="min-w-0">
                  <span className="block font-medium">{f.label}</span>
                  <span id={`feature-${f.name}`} className="block text-muted-foreground">{f.where}</span>
                </span>
              </label>
            </li>
          ))}
        </ul>
        <p className="max-w-3xl text-muted-foreground">
          Hiding deletes nothing. Records still count in the totals, show up in search, and are exported and backed up. Tick a feature to bring it back as it was.
        </p>
        <p className="max-w-3xl text-muted-foreground">
          This isn't a way to keep people out: anyone with a link can still open a hidden page. To limit who sees a vehicle, use Users.
        </p>
      </CardContent>
    </Card>
  );
}
