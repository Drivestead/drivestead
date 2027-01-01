import * as React from "react";
import { vehicleTitle } from "@/lib/format";
import type { Vehicle } from "@/lib/types";
import { Select } from "@/components/ui/input";
import { Field } from "@/components/ui/misc";
import { ServiceForm } from "./ServiceForm";

/** Logging a service from a page that isn't about one vehicle: choose it first. */
export function LogService({ vehicles, onSaved }: { vehicles: Vehicle[]; onSaved: (v: Vehicle) => void }) {
  const [id, setId] = React.useState(vehicles.length === 1 ? String(vehicles[0].id) : "");
  const v = vehicles.find((x) => String(x.id) === id);
  return (
    <div className="grid gap-4">
      {vehicles.length > 1 && (
        <Field label="Vehicle" htmlFor="log_vehicle">
          <Select id="log_vehicle" value={id} onChange={(e) => setId(e.target.value)}>
            <option value="">Choose…</option>
            {vehicles.map((x) => <option key={x.id} value={x.id}>{vehicleTitle(x)}</option>)}
          </Select>
        </Field>
      )}
      {/* The service types belong to the vehicle's owner, so a shared car starts the form afresh. */}
      {v && <ServiceForm key={v.access === "owner" ? "own" : v.id} vehicleId={v.id} isOwner={v.access === "owner"} onSaved={() => onSaved(v)} />}
    </div>
  );
}
