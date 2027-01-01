import { loadError } from "@/lib/loadError";
import { APP_NAME } from "@/lib/brand";
import * as React from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { get, put } from "@/lib/api";
import type { AdminVehicle, GrantLevel, User, VehicleAccessConfig, VehicleAccessSummary } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/input";
import { ErrorBox, Loading, Notice } from "@/components/ui/misc";

type Mode = VehicleAccessConfig["mode"];

/** One-line description of a user's vehicle access for the admin user list. */
export function vehicleAccessLabel(a?: VehicleAccessSummary): string | null {
  if (!a || a.mode === "own") return null;
  if (a.mode === "all") return `All vehicles (${a.all_level === "log" ? "can log" : "view only"})`;
  return `${a.vehicle_count} shared vehicle${a.vehicle_count === 1 ? "" : "s"}`;
}

const MODES: { value: Mode; label: string; help: string }[] = [
  { value: "own", label: "Own vehicles only", help: "The default. They see only vehicles they added themselves." },
  { value: "specific", label: "Specific vehicles", help: "Pick which other vehicles they can see, and whether they can log on each." },
  { value: "all", label: "All vehicles", help: `Every vehicle in ${APP_NAME}, including ones other users own and any added later.` },
];

/**
 * Admin form: which other people's vehicles a user can reach. Adding or
 * raising access asks for the admin's password (step-up) when it's been a
 * while; the API client handles that prompt and retries.
 */
export function VehicleAccessForm({ user, onDone }: { user: User; onDone: () => void }) {
  const qc = useQueryClient();
  const q = useQuery({
    queryKey: ["admin", "vehicle-access", user.id],
    queryFn: () => get<{ access: VehicleAccessConfig; vehicles: AdminVehicle[] }>(`api/admin/users/${user.id}/vehicle-access`),
    staleTime: 0,
  });
  const [mode, setMode] = React.useState<Mode>("own");
  const [allLevel, setAllLevel] = React.useState<GrantLevel>("log");
  const [grants, setGrants] = React.useState<Record<number, GrantLevel>>({});
  const [busy, setBusy] = React.useState(false);
  const [err, setErr] = React.useState<unknown>(null);

  React.useEffect(() => {
    if (!q.data) return;
    const a = q.data.access;
    setMode(a.mode);
    setAllLevel(a.all_level ?? "log");
    setGrants(Object.fromEntries(a.grants.map((g) => [g.vehicle_id, g.level])));
  }, [q.data]);

  if (q.isLoading) return <Loading />;
  if (loadError(q) || !q.data) return <ErrorBox error={loadError(q) ?? new Error("Could not load")} />;
  const vehicles = q.data.vehicles;
  const byOwner = new Map<string, AdminVehicle[]>();
  for (const v of vehicles) byOwner.set(v.owner_username, [...(byOwner.get(v.owner_username) ?? []), v]);

  const save = async () => {
    setBusy(true);
    setErr(null);
    try {
      await put(`api/admin/users/${user.id}/vehicle-access`, {
        mode,
        all_level: mode === "all" ? allLevel : null,
        grants: mode === "specific" ? Object.entries(grants).map(([id, level]) => ({ vehicle_id: Number(id), level })) : [],
      });
      qc.invalidateQueries({ queryKey: ["admin", "users"] });
      qc.invalidateQueries({ queryKey: ["admin", "vehicle-access", user.id] });
      onDone();
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="grid gap-4">
      <ErrorBox error={err} />
      <fieldset className="grid gap-2">
        <legend className="mb-1 text-sm font-medium">Which vehicles can {user.username} reach?</legend>
        {MODES.map((m) => (
          <label key={m.value} className="flex items-start gap-2 rounded-md border p-3 has-[:checked]:border-primary">
            <input type="radio" name="va_mode" value={m.value} checked={mode === m.value} onChange={() => setMode(m.value)} className="mt-1" />
            <span>
              <span className="block text-sm font-medium">{m.label}</span>
              <span className="block text-xs text-muted-foreground">{m.help}</span>
            </span>
          </label>
        ))}
      </fieldset>

      {mode === "all" && (
        <div className="grid gap-1.5">
          <label htmlFor="va_all_level" className="text-sm font-medium">Access level for every vehicle</label>
          <Select id="va_all_level" value={allLevel} onChange={(e) => setAllLevel(e.target.value as GrantLevel)}>
            <option value="view">View only</option>
            <option value="log">Can log fill-ups and service</option>
          </Select>
          <Notice className="text-xs">This covers every other user's vehicles too, including ones added later. Use Specific vehicles to limit it.</Notice>
        </div>
      )}

      {mode === "specific" && (
        vehicles.length === 0 ? (
          <p className="text-sm text-muted-foreground">No other vehicles exist yet.</p>
        ) : (
          <div className="grid max-h-80 gap-3 overflow-y-auto">
            {[...byOwner.entries()].map(([owner, list]) => (
              <div key={owner}>
                <div className="mb-1 text-sm font-semibold">Owned by {owner}</div>
                <ul className="grid gap-1">
                  {list.map((v) => (
                    <li key={v.id} className="flex items-center justify-between gap-2 rounded-md border px-3 py-2 text-sm">
                      <span className={v.archived ? "text-muted-foreground" : ""}>{v.name}{v.archived ? " (archived)" : ""}</span>
                      <Select aria-label={`Access to ${v.name}`} className="w-48" value={grants[v.id] ?? ""}
                        onChange={(e) => {
                          const val = e.target.value as GrantLevel | "";
                          setGrants((g) => {
                            const next = { ...g };
                            if (val) next[v.id] = val;
                            else delete next[v.id];
                            return next;
                          });
                        }}>
                        <option value="">No access</option>
                        <option value="view">View only</option>
                        <option value="log">Can log</option>
                      </Select>
                    </li>
                  ))}
                </ul>
              </div>
            ))}
          </div>
        )
      )}

      <p className="text-xs text-muted-foreground">
        View only: sees the vehicle's history, photos and receipts, but not its purchase price. Can log: also adds fill-ups
        and service, edits or deletes only their own entries, and marks scheduled services done. Only the owner edits the
        vehicle, its photos, upgrades and schedule. Removing access takes effect immediately; entries they logged stay on the vehicle.
      </p>
      <Button onClick={save} disabled={busy}>Save access</Button>
    </div>
  );
}
