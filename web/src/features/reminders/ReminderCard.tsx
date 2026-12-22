import { civilDate, num } from "@/lib/format";
import type { Reminder } from "@/lib/types";
import { Card, CardContent } from "@/components/ui/card";
import { Badge } from "@/components/ui/misc";
import { cn } from "@/lib/utils";
import { StatusBadge, reasonText } from "./status";
import { expectedDate } from "./schedule";

const plural = (n: number, word: string) => `${num(n)} ${word}${n === 1 ? "" : "s"}`;
const inDays = (d: number) => (d === 0 ? "today" : d > 0 ? `in ${plural(d, "day")}` : `${plural(-d, "day")} ago`);

function Fact({ label, value, children, className }: { label: string; value: React.ReactNode; children?: React.ReactNode; className?: string }) {
  return (
    <div className={cn("min-w-0", className)}>
      <dt className="text-xs font-medium uppercase tracking-wide text-muted-foreground">{label}</dt>
      <dd className="font-semibold tabular-nums">{value}</dd>
      {children && <dd className="text-xs text-muted-foreground">{children}</dd>}
    </div>
  );
}

/** One scheduled service: what, when it is due, when to expect it and how often it repeats. */
export function ReminderCard({ r, actions }: { r: Reminder; actions: React.ReactNode }) {
  const u = r.odometer_unit;
  const byMileage = r.due_mode !== "date" && r.due_odometer != null;
  const byDate = r.due_mode !== "distance" && !!r.due_date;
  const expected = r.completed ? null : expectedDate(r);
  const left = r.completed ? null : r.distance_remaining;
  const reached = !expected && left != null && left <= 0;
  const repeats = [
    r.interval_distance && `${num(r.interval_distance)} ${u}`,
    r.interval_months && plural(r.interval_months, "month"),
  ].filter(Boolean).join(" or ");

  return (
    <Card className={r.completed ? "opacity-60" : ""}>
      <CardContent className="grid gap-3 py-3">
        <div className="flex items-start justify-between gap-2">
          <h3 className="min-w-0 break-words text-base font-semibold leading-snug">{r.title}</h3>
          {r.completed ? <Badge variant="secondary">Done</Badge> : <StatusBadge status={r.status} estimated={r.status_estimated} />}
        </div>

        <dl className="grid grid-cols-2 gap-x-4 gap-y-2 sm:grid-cols-3">
          <Fact label="Due" value={byMileage ? `${num(r.due_odometer)} ${u}` : byDate ? civilDate(r.due_date) : "—"}>
            {byMileage && byDate && <span className="block">or {civilDate(r.due_date)}</span>}
            {left != null && (
              <span className="block">
                {left >= 0 ? `${num(left)} ${u} left` : `${num(-left)} ${u} over`}{r.estimate ? " at last reading" : ""}
              </span>
            )}
          </Fact>
          {!r.completed && (
            <Fact label={expected?.estimated ? "Expected (est.)" : "Expected"} value={expected ? civilDate(expected.date) : reached ? "Now" : "—"}>
              {expected ? (
                <>
                  {expected.days < 0 && expected.estimated ? "likely passed " : ""}{inDays(expected.days)}
                  {expected.estimated && r.estimate?.confidence === "low" && " · rough estimate"}
                </>
              ) : (
                reached ? "mileage reached" : r.estimate_unavailable && `No estimate: ${reasonText[r.estimate_unavailable] ?? "not enough data"}`
              )}
            </Fact>
          )}
          <Fact label="Repeats" className="col-span-2 sm:col-span-1" value={repeats ? `Every ${repeats}` : "One time"} />
        </dl>

        {actions && <div className="flex flex-wrap items-center gap-1 border-t pt-2">{actions}</div>}
      </CardContent>
    </Card>
  );
}
