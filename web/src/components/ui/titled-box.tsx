import * as React from "react";
import type { LucideIcon } from "lucide-react";
import { cn } from "@/lib/utils";

/** The edge the boxes on Home and a vehicle's overview share. On phones a box reaches into the page's margin, so its content keeps its width. */
export const BOX = "rounded-lg border border-input/60 max-sm:-mx-2";

/** A section of a page in a box, under a filled strip with its title and, with hint, a line on what it is for. */
export function TitledBox({ title, note, hint, icon: Icon, aside, children, className }: {
  title: string; note?: React.ReactNode; hint?: string; icon: LucideIcon; aside?: React.ReactNode; children: React.ReactNode; className?: string;
}) {
  return (
    <section className={cn(BOX, "min-w-0", className)}>
      <div className="flex min-h-12 flex-wrap items-center gap-x-2.5 rounded-t-[calc(var(--radius-lg)-1px)] bg-secondary px-3 md:px-5">
        <Icon className="size-5 shrink-0 text-primary" aria-hidden />
        {hint ? (
          <div className="min-w-0 flex-1 basis-44 py-2">
            <div className="flex flex-wrap items-center gap-x-2.5"><h2 className="text-xl font-semibold leading-tight">{title}</h2>{note}</div>
            <p className="text-sm text-muted-foreground">{hint}</p>
          </div>
        ) : (
          <>
            <h2 className="py-2 text-xl font-semibold leading-tight">{title}</h2>
            {note && <span className="text-sm text-muted-foreground">{note}</span>}
          </>
        )}
        {aside && <div className={cn("ml-auto", hint && "py-1.5")}>{aside}</div>}
      </div>
      <div className="px-3 py-2.5 md:px-5 md:py-4">{children}</div>
    </section>
  );
}

/** Labelled figures side by side. Those without a value are left out. */
export function Facts({ items, className }: { items: (readonly [label: string, value: string] | false)[]; className?: string }) {
  const shown = items.filter((x) => x !== false);
  if (!shown.length) return null;
  return (
    <dl className={cn("grid grid-cols-[repeat(auto-fit,minmax(min(100%,6.25rem),1fr))] gap-x-4 gap-y-2", className)}>
      {shown.map(([label, value]) => (
        <div key={label}>
          <dt className="text-sm text-muted-foreground">{label}</dt>
          <dd className="text-lg font-semibold tabular-nums">{value}</dd>
        </div>
      ))}
    </dl>
  );
}
