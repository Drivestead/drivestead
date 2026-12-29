import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import { TrendingDown } from "lucide-react";
import { post } from "@/lib/api";
import { date, economyLabel, num } from "@/lib/format";
import type { DropAlert, FuelLog } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { ErrorBox } from "@/components/ui/misc";

const why = "Tire pressure, a dragging brake or a dirty air filter are common causes. Cold weather, towing and short trips " +
  "lower economy too. A mistyped odometer or volume looks the same, so check these fill-ups first.";

/** The fuel economy drop alert at the top of a vehicle's fuel log. */
export function DropNotice({ vehicleId, alert, logs, onCheck }: {
  vehicleId: number; alert: DropAlert; logs: FuelLog[]; onCheck: (l: FuelLog) => void;
}) {
  const qc = useQueryClient();
  const [err, setErr] = React.useState<unknown>(null);
  const [busy, setBusy] = React.useState(false);
  const unit = economyLabel(alert.economy_unit);
  const tanks = alert.fill_ids.flatMap((id) => logs.find((l) => l.id === id) ?? []);
  const dismiss = async () => {
    setErr(null); setBusy(true);
    try {
      await post(`api/vehicles/${vehicleId}/economy-alert/dismiss`);
      await qc.invalidateQueries({ queryKey: ["fuel", vehicleId] });
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <section aria-labelledby="drop-title" className="mb-6 grid gap-2 rounded-md border-2 border-warning p-4 text-sm">
      <h2 id="drop-title" className="flex items-start gap-2 text-base font-semibold">
        <TrendingDown className="mt-0.5 size-5 shrink-0 text-warning" aria-hidden />
        Fuel economy has dropped
      </h2>
      <p>
        The last {alert.fill_ids.length} full tanks averaged <strong>{num(alert.recent, 1)} {unit}</strong>. The usual is {num(alert.usual, 1)}.
      </p>
      {/* On a phone the explanation is folded, so the log stays in view. */}
      <p className="hidden text-muted-foreground sm:block">{why}</p>
      <details className="sm:hidden">
        <summary className="min-h-9 cursor-pointer py-1.5 font-medium">Why?</summary>
        <p className="text-muted-foreground">{why}</p>
      </details>
      <ErrorBox error={err} />
      <div className="flex flex-wrap items-center gap-2">
        {tanks.map((l) => (
          <Button key={l.id} type="button" variant="outline" size="sm" className="min-h-10" onClick={() => onCheck(l)}>
            Check {date(l.filled_at)}
          </Button>
        ))}
        <Button type="button" variant="ghost" size="sm" className="ml-auto min-h-10" disabled={busy} onClick={dismiss}>Dismiss</Button>
      </div>
    </section>
  );
}
