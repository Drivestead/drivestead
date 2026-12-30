import * as React from "react";
import type { Reminder } from "@/lib/types";
import { Badge } from "@/components/ui/misc";
import { cn } from "@/lib/utils";
import { scheduleFacts } from "./scheduleFacts";
import { StatusBadge } from "./status";

const COLUMNS = "lg:grid lg:grid-cols-[minmax(0,1.5fr)_repeat(3,minmax(0,1fr))_14rem] lg:items-center lg:gap-x-5";

/** Scheduled services one under the other, with the same facts and buttons as the tiles. Columns on a computer, lines on a phone. */
export function ReminderRows({ items, actions }: { items: Reminder[]; actions: (r: Reminder) => React.ReactNode }) {
  return (
    <div>
      <div aria-hidden className={cn("hidden border-b border-foreground/60 pb-2 text-sm text-muted-foreground", COLUMNS)}>
        <span>Service</span><span>Due</span><span>Expected</span><span>Repeats</span>
      </div>
      <ul className="divide-y max-lg:border-t">
        {items.map((r) => {
          const { due, expected, repeats } = scheduleFacts(r);
          return (
            <li key={r.id} className={cn("py-3 lg:py-2", COLUMNS, r.completed && "text-muted-foreground")}>
              <div className="flex flex-wrap items-center justify-between gap-x-3 lg:flex-col lg:items-start">
                <h3 className="min-w-0 font-semibold leading-snug wrap-anywhere">{r.title}</h3>
                {r.completed ? <Badge variant="secondary">Done</Badge> : <StatusBadge status={r.status} estimated={r.status_estimated} />}
              </div>
              {/* On a phone the buttons share the last line, unless enlarged text leaves no room. */}
              <div className="flex flex-wrap items-center gap-x-3 lg:contents">
                <dl className="contents">
                  <Line label="Due" value={due.value} note={due.notes.join(", ")} wide />
                  {expected ? <Line label={expected.label} value={expected.value} note={expected.note} wide /> : <div className="max-lg:hidden" />}
                  <Line label="Repeats" value={repeats} />
                </dl>
                <div className="flex ml-auto shrink-0 items-center gap-1 lg:ml-0 lg:col-start-5">{actions(r)}</div>
              </div>
            </li>
          );
        })}
      </ul>
    </div>
  );
}

function Line({ label, value, note, wide }: { label: string; value: string; note?: string; wide?: boolean }) {
  return (
    <div className={cn("min-w-0 text-sm tabular-nums", wide ? "max-lg:basis-full" : "max-lg:flex-[1_1_8rem]")}>
      {/* On a computer the column has a heading. */}
      <dt className="mr-1 inline text-muted-foreground lg:sr-only">{label}</dt>
      <dd className="inline font-semibold lg:block lg:text-base">
        {value}{label.endsWith("(est.)") && <span aria-hidden className="ml-1 text-sm font-normal text-muted-foreground max-lg:hidden">(est.)</span>}
      </dd>
      {note && <dd className="inline text-muted-foreground max-lg:before:content-[',_'] lg:block">{note}</dd>}
    </div>
  );
}
