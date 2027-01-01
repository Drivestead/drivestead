import type { Reminder } from "@/lib/types";
import { Card, CardContent } from "@/components/ui/card";
import { Badge } from "@/components/ui/misc";
import { cn } from "@/lib/utils";
import { scheduleFacts } from "./scheduleFacts";
import { StatusBadge } from "./status";

function Fact({ label, value, children, className }: { label: string; value: React.ReactNode; children?: React.ReactNode; className?: string }) {
  return (
    <div className={cn("min-w-0", className)}>
      <dt className="text-sm text-muted-foreground">{label}</dt>
      <dd className="font-semibold tabular-nums">{value}</dd>
      {children && <dd className="text-xs text-muted-foreground">{children}</dd>}
    </div>
  );
}

/** One scheduled service: what, when it is due, when to expect it and how often it repeats. */
/** bare: without the title and status, where a fold above already shows them. */
export function ReminderCard({ r, actions, bare }: { r: Reminder; actions: React.ReactNode; bare?: boolean }) {
  const { due, expected, repeats } = scheduleFacts(r);
  return (
    <Card className={r.completed ? "opacity-60" : ""}>
      <CardContent className="grid gap-3 pb-4 pt-3">
        {!bare && (
          <div className="flex items-start justify-between gap-2">
            <h3 className="min-w-0 break-words text-base font-semibold leading-snug">{r.title}</h3>
            {r.completed ? <Badge variant="secondary">Done</Badge> : <StatusBadge status={r.status} estimated={r.status_estimated} />}
          </div>
        )}

        <dl className="grid-pair grid gap-x-4 gap-y-2 sm:grid-cols-3">
          <Fact label="Due" value={due.value}>
            {due.notes.map((n) => <span key={n} className="block">{n}</span>)}
          </Fact>
          {expected && <Fact label={expected.label} value={expected.value}>{expected.note}</Fact>}
          <Fact label="Repeats" className="col-span-full sm:col-span-1" value={repeats} />
        </dl>

        {actions && <div className="flex flex-wrap items-center gap-1">{actions}</div>}
      </CardContent>
    </Card>
  );
}
