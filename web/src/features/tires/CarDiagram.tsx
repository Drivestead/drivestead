import * as React from "react";
import { cn } from "@/lib/utils";
import { POSITION, ROAD, fromUm, type Position, type Road, type Tire, type TreadUnit } from "./model";

/** A depth with its unit in small type. */
export const Depth = ({ um, u, className }: { um: number; u: TreadUnit; className?: string }) => <span className={cn("tabular-nums", className)}>{fromUm(um, u)}<span className="text-[.7em] font-medium">{u.suffix}</span></span>;

/** Red at the limit, amber within 1/32" of it. */
export const treadTone = (um: number, limit: number) => (um <= limit ? "text-destructive" : um <= limit + 800 ? "text-warning" : undefined);

/** A car from above, front at the top, with something beside each tire. `tire` colors it. */
export function CarDiagram({ side, tire, className }: { side: (p: Road) => React.ReactNode; tire?: (p: Road) => string | undefined; className?: string }) {
  return (
    <div className={cn("grid grid-cols-[minmax(0,1fr)_min(5.5rem,22vw)_minmax(0,1fr)] grid-rows-2 gap-x-2 sm:gap-x-3 sm:grid-cols-[minmax(0,1fr)_6.5rem_minmax(0,1fr)]", className)}>
      <svg viewBox="0 0 104 190" aria-hidden className="col-start-2 row-span-2 row-start-1 h-auto w-full self-center">
        {/* wheels first, so that the body covers their inner edge */}
        {([["front_left", 3, 32], ["front_right", 87, 32], ["rear_left", 3, 126], ["rear_right", 87, 126]] as const).map(([p, x, y]) => (
          <rect key={p} x={x} y={y} width="14" height="34" rx="4" className={cn("fill-current", tire?.(p) ?? "text-foreground")} />
        ))}
        <path d="M52 6c17 0 29 6 32 20 2 10 1 24 1 38v78c0 16-2 28-8 34-6 6-15 8-25 8s-19-2-25-8c-6-6-8-18-8-34V64c0-14-1-28 1-38C23 12 35 6 52 6Z" fill="var(--secondary)" stroke="var(--input)" strokeWidth="1.5" />
        <path d="M27 66c6-9 15-12 25-12s19 3 25 12l-6 16c-6-3-12-4-19-4s-13 1-19 4Z" fill="var(--background)" stroke="var(--input)" />
        <path d="M30 150c6 7 13 9 22 9s16-2 22-9l-4-13c-5 2-11 3-18 3s-13-1-18-3Z" fill="var(--background)" stroke="var(--input)" />
        <path d="M27 73l5 14v44l-5 13Zm50 0-5 14v44l5 13Z" fill="var(--background)" stroke="var(--input)" />
        <path d="M27 17l9-3M77 17l-9-3" stroke="var(--chart-4)" strokeWidth="3" strokeLinecap="round" />
      </svg>
      {ROAD.map((p) => (
        <div key={p} className={cn("flex min-w-0 flex-col justify-center py-1", p.endsWith("left") ? "col-start-1 items-end text-right" : "col-start-3 items-start", p.startsWith("front") ? "row-start-1" : "row-start-2")}>
          {side(p)}
        </div>
      ))}
    </div>
  );
}

/** The latest tread of each tire around the car, and the spare under it. */
export function TreadDiagram({ on, u }: { on: Map<Position, Tire>; u: TreadUnit }) {
  const spare = on.get("spare");
  const tone = (t?: Tire) => (t?.tread ? treadTone(t.tread.depth_um, t.replace_at_um) : undefined);
  const three = (t: Tire) => (t.tread?.inner_um == null ? null : [t.tread.inner_um, t.tread.center_um!, t.tread.outer_um!]);
  return (
    <>
      <CarDiagram tire={(p) => tone(on.get(p))} side={(p) => {
        const t = on.get(p), d = t && three(t);
        return (
          <>
            <span className="text-sm text-muted-foreground">{POSITION[p]}</span>
            {t?.tread
              ? <Depth um={t.tread.depth_um} u={u} className={cn("text-[min(1.5rem,7vw)] font-semibold leading-tight", tone(t))} />
              : <span className="text-sm">{t ? "Not measured" : "No tire"}</span>}
            {d && (
              <span className={cn("mt-1 flex flex-wrap gap-x-2 text-center text-xs text-muted-foreground tabular-nums", p.endsWith("left") && "flex-row-reverse")}>
                {["In", "Mid", "Out"].map((l, i) => <span key={l}>{l}<b className="block text-sm font-semibold text-foreground">{fromUm(d[i], u)}</b></span>)}
              </span>
            )}
          </>
        );
      }} />
      {spare && <p className="mt-1 text-center text-sm text-muted-foreground">Spare: {spare.tread ? <Depth um={spare.tread.depth_um} u={u} className={cn("font-semibold", tone(spare) ?? "text-foreground")} /> : "not measured"}</p>}
    </>
  );
}
