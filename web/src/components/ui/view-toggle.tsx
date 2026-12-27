import * as React from "react";
import { LayoutGrid, List } from "lucide-react";
import { cn } from "@/lib/utils";

export type ViewMode = "grid" | "list";

/** The layout choice is a per-browser preference, like the theme. */
function readView(key: string): ViewMode {
  try {
    return localStorage.getItem(key) === "list" ? "list" : "grid";
  } catch {
    return "grid"; // storage blocked (e.g. some private modes)
  }
}

export function useViewMode(key: string) {
  const [view, setView] = React.useState<ViewMode>(() => readView(key));
  const update = React.useCallback((v: ViewMode) => {
    setView(v);
    try {
      localStorage.setItem(key, v);
    } catch {
      /* not persisted; the choice still applies for this visit */
    }
  }, [key]);
  return [view, update] as const;
}

export function ViewToggle({ label, view, onChange }: { label: string; view: ViewMode; onChange: (v: ViewMode) => void }) {
  const opts = [
    { value: "grid" as const, label: "Grid view", Icon: LayoutGrid },
    { value: "list" as const, label: "List view", Icon: List },
  ];
  return (
    // The outline is a ring (box-shadow), not a border, and the buttons fill the
    // group edge to edge: on touch screens the global 44px min-height makes the
    // buttons taller, and the group now grows with them instead of overflowing.
    <div role="group" aria-label={label} className="inline-flex overflow-hidden rounded-md ring-1 ring-input ring-inset">
      {opts.map(({ value, label, Icon }) => (
        <button
          key={value}
          type="button"
          aria-pressed={view === value}
          aria-label={label}
          title={label}
          onClick={() => onChange(value)}
          className={cn(
            "inline-flex h-10 w-10 items-center justify-center text-muted-foreground transition-colors pointer-coarse:w-11",
            "hover:bg-accent hover:text-accent-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring",
            view === value && "bg-primary text-primary-foreground hover:bg-primary hover:text-primary-foreground",
          )}
        >
          <Icon className="size-4" aria-hidden="true" />
        </button>
      ))}
    </div>
  );
}
