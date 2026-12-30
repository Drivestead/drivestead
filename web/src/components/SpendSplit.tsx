import { money } from "@/lib/format";
import { cn } from "@/lib/utils";

/** One bar and the labelled amounts it is made of. */
export function Split({ parts, currency, className = "sm:grid-cols-4" }: {
  parts: { name: string; cents: number; color: string }[]; currency: string; className?: string;
}) {
  const paid = parts.filter((p) => p.cents > 0);
  return (
    <>
      {paid.length > 0 && (
        <div className="flex h-7 gap-0.5 overflow-hidden rounded-sm" aria-hidden>
          {paid.map((p) => <div key={p.name} style={{ flexGrow: p.cents, background: p.color }} />)}
        </div>
      )}
      <dl className={cn("grid-pair grid gap-x-6 gap-y-2", className)}>
        {parts.map((p) => (
          <div key={p.name}>
            <dt className="flex items-center gap-2 text-sm text-muted-foreground">
              <span aria-hidden className="size-2.5 rounded-[2px]" style={{ background: p.color }} />{p.name}
            </dt>
            <dd className="text-lg font-semibold tabular-nums">{money(p.cents, currency)}</dd>
          </div>
        ))}
      </dl>
    </>
  );
}
