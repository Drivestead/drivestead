import * as React from "react";
import { X } from "lucide-react";
import { Button } from "./button";

/**
 * Modal built on the native <dialog> element: focus trapping, Escape and
 * backdrop come from the browser, with no JS-injected styles (strict CSP).
 */
export function Dialog({
  open, onClose, title, children, wide,
}: { open: boolean; onClose: () => void; title: string; children: React.ReactNode; wide?: boolean }) {
  const ref = React.useRef<HTMLDialogElement>(null);
  const titleId = React.useId();
  React.useEffect(() => {
    const d = ref.current;
    if (!d) return;
    if (open && !d.open) d.showModal();
    if (!open && d.open) d.close();
  }, [open]);
  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      onClose={onClose}
      onCancel={(e) => { e.preventDefault(); onClose(); }}
      className={`m-auto w-[calc(100%-1rem)] ${wide ? "max-w-2xl" : "max-w-lg"} rounded-lg border bg-card p-0 text-card-foreground shadow-xl backdrop:bg-black/50`}
    >
      {open && (
        <div className="flex max-h-[90dvh] flex-col">
          <div className="flex items-center justify-between border-b px-4 py-3">
            <h2 id={titleId} className="text-lg font-semibold">{title}</h2>
            <Button variant="ghost" size="icon" onClick={onClose} aria-label="Close"><X /></Button>
          </div>
          <div className="overflow-y-auto p-4">{children}</div>
        </div>
      )}
    </dialog>
  );
}

export function useConfirm() {
  return React.useCallback((msg: string) => window.confirm(msg), []);
}
