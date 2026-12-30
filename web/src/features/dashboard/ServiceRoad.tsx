import * as React from "react";
import { Wrench } from "lucide-react";
import { num } from "@/lib/format";
import type { Reminder } from "@/lib/types";
import { cn } from "@/lib/utils";
import { roadTo } from "./road";

const tone = { ok: undefined, upcoming: "text-warning", due: "text-destructive", overdue: "text-destructive" };

/** A road to the vehicle's next service by mileage, with the car as far along as it has come. The text says the same. */
export function ServiceRoad({ reminders, vehicleId, second, children }: {
  /** Undefined while loading. */
  reminders?: Reminder[]; vehicleId: number; second: boolean; children: React.ReactNode;
}) {
  const road = roadTo(reminders ?? [], vehicleId);
  return (
    <div className="mt-1">
      <div className="service-road" aria-hidden>
        <div className="service-road-track">
          {/* Drawn again once the distance is known, so that it drives there from the start. */}
          <svg key={road ? "road" : "parked"} viewBox="0 0 60 26" className="service-car" style={{ "--at": road?.at ?? 0 } as React.CSSProperties}>
            <path d="M3 20v-6l8-3 9-7h15l10 7 10 2 2 7Z" fill={second ? "#e2725b" : "#6ea3d1"} />
            <path d="M15 11l6-5h6v5Zm14 0V6h5l7 5Z" fill="#dbe7ef" />
            {[15, 46].map((x) => <g key={x}><circle cx={x} cy="20" r="5" fill="#0c0f13" /><circle cx={x} cy="20" r="2.2" fill="#c5c9d1" /></g>)}
          </svg>
        </div>
        {road && <span className="service-sign"><Wrench className="size-3.5" /></span>}
      </div>
      <div className="mt-1 flex flex-wrap justify-between gap-x-3 text-sm leading-tight tabular-nums">
        <p className={cn("min-w-0 wrap-anywhere", road ? tone[road.next.status] : "text-muted-foreground")}>
          {road
            ? road.left >= 0
              ? `${road.next.title} in ${num(road.left)} ${road.next.odometer_unit}`
              : `${road.next.title} ${num(-road.left)} ${road.next.odometer_unit} past due`
            : reminders ? "No service set by mileage" : "\u00a0"}
        </p>
        {children}
      </div>
    </div>
  );
}
