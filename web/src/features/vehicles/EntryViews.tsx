import * as React from "react";
import { Card, CardContent } from "@/components/ui/card";
import type { ViewMode } from "@/components/ui/view-toggle";

/** One record on a vehicle tab, such as an upgrade or a service visit. */
export interface Entry {
  key: number;
  title: string;
  badge?: React.ReactNode;
  /** Short facts under the title, shown in both layouts. */
  details: string;
  /** Further lines under the details, shown in both layouts. */
  note?: React.ReactNode;
  /** Longer content shown in full on a card. */
  body?: React.ReactNode;
  /** A plain-text version of body, cut to one line in the list. */
  summary?: string;
  cost: string;
  actions: React.ReactNode;
}

/** The card and list layouts shared by the Service and Upgrades tabs. */
export function EntryViews({ view, entries }: { view: ViewMode; entries: Entry[] }) {
  if (view === "list") {
    return (
      <Card>
        <ul className="divide-y">
          {entries.map((e) => (
            <li key={e.key} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-3">
              <div className="min-w-0 flex-1 wrap-anywhere">
                <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                  <span className="font-semibold">{e.title}</span>
                  {e.badge}
                </div>
                <div className="text-sm text-muted-foreground">{e.details}</div>
                {e.note}
                {e.summary && <div className="truncate text-sm text-muted-foreground">{e.summary}</div>}
                {/* Phone: the cost stacks under the details; wider screens give it a column. */}
                <div className="text-sm font-semibold tabular-nums sm:hidden">{e.cost}</div>
              </div>
              <span className="hidden w-28 shrink-0 text-right font-semibold tabular-nums sm:block">{e.cost}</span>
              <div className="flex shrink-0 justify-end max-sm:basis-full sm:min-w-56">{e.actions}</div>
            </li>
          ))}
        </ul>
      </Card>
    );
  }
  return (
    <div className="grid gap-x-10 sm:grid-cols-2">
      {entries.map((e) => (
        <Card key={e.key} className="flex flex-col">
          <CardContent className="flex flex-1 flex-col pt-4 wrap-anywhere">
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0">
                <div className="font-semibold">{e.title}</div>
                <div className="text-sm text-muted-foreground">{e.details}</div>
                {e.note}
              </div>
              {e.badge}
            </div>
            {e.body}
            {/* mt-auto keeps cost and actions level across cards in a row. */}
            <div className="mt-auto flex flex-wrap items-center justify-between gap-x-2 pt-2">
              <span className="font-semibold tabular-nums">{e.cost}</span>
              {e.actions}
            </div>
          </CardContent>
        </Card>
      ))}
    </div>
  );
}
