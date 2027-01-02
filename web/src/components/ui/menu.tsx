import * as React from "react";
import { MoreHorizontal } from "lucide-react";
import { Button } from "./button";

/**
 * "More": a button that opens further actions under it. Plain buttons in a
 * list, so no menu roles to get wrong. Escape, a tap elsewhere and choosing
 * one close it.
 */
export function More({ label = "More", name, children, className }: { label?: string; /** For screen readers, when several share the visible label. */ name?: string; children: React.ReactNode; className?: string }) {
  const [open, setOpen] = React.useState(false);
  const ref = React.useRef<HTMLDivElement>(null);
  const id = React.useId();
  React.useEffect(() => {
    if (!open) return;
    const away = (e: PointerEvent) => { if (!ref.current?.contains(e.target as Node)) setOpen(false); };
    document.addEventListener("pointerdown", away);
    return () => document.removeEventListener("pointerdown", away);
  }, [open]);
  return (
    <div ref={ref} className="relative"
      onKeyDown={(e) => { if (e.key === "Escape" && open) { e.stopPropagation(); setOpen(false); ref.current?.querySelector("button")?.focus(); } }}>
      <Button variant="outline" size="sm" className={className} aria-expanded={open} aria-controls={id} aria-label={name} onClick={() => setOpen(!open)}>
        <MoreHorizontal /> {label}
      </Button>
      {open && (
        <div id={id} onClick={() => setOpen(false)}
          className="absolute right-0 z-20 mt-1 grid min-w-48 gap-1 rounded-md border bg-card p-1 text-card-foreground shadow-lg [&>*]:w-full [&>*]:justify-start [&>*]:border-transparent">
          {children}
        </div>
      )}
    </div>
  );
}
