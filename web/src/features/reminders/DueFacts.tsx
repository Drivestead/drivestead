import { civilDate, num } from "@/lib/format";
import type { Reminder } from "@/lib/types";
import { expectedDate } from "./schedule";
import { readingPrompt } from "./status";

/** At what mileage a service is due, and roughly when. */
export function DueFacts({ r }: { r: Reminder }) {
  const when = expectedDate(r);
  const prompt = readingPrompt(r);
  const byMileage = r.due_mode !== "date" && r.due_odometer != null;
  return (
    <dl className="grid-pair grid gap-x-4 gap-y-2">
      {byMileage && (
        <div>
          <dt className="text-sm text-muted-foreground">Due at</dt>
          <dd className="text-lg font-semibold tabular-nums">{num(r.due_odometer)} {r.odometer_unit}</dd>
        </div>
      )}
      {when && (
        <div>
          <dt className="text-sm text-muted-foreground">{when.estimated ? r.estimate?.confidence === "low" ? "Rough estimate" : "Estimated date" : "Due date"}</dt>
          <dd className="text-lg font-semibold tabular-nums">{civilDate(when.date)}</dd>
        </div>
      )}
      {prompt && (
        <div className="col-span-full">
          <dt className="sr-only">Mileage</dt>
          <dd className="text-sm text-muted-foreground">{prompt}</dd>
        </div>
      )}
    </dl>
  );
}
