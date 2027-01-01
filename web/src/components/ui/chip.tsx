import type * as React from "react";
import { cn } from "@/lib/utils";

/** One choice in a row of filters. */
export function Chip({ on, onClick, children }: { on: boolean; onClick: () => void; children: React.ReactNode }) {
  return (
    <button type="button" aria-pressed={on} onClick={onClick}
      className={cn("min-h-11 rounded-full border px-4 text-sm font-medium focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
        on ? "border-primary bg-primary text-primary-foreground" : "border-input hover:bg-accent")}>{children}</button>
  );
}
