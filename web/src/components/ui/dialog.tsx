import * as React from "react";
import { X } from "lucide-react";
import { DISCARD, LeaveGuard } from "@/lib/leave";
import { Button } from "./button";

const SavedContext = React.createContext<() => void>(() => {});

/**
 * For a form that navigates away once it has saved: call it first, so the
 * dialog doesn't ask about changes that are no longer unsaved.
 */
export const useMarkSaved = () => React.useContext(SavedContext);

/**
 * Modal built on the native <dialog> element: focus trapping, Escape and
 * backdrop come from the browser, with no JS-injected styles (strict CSP).
 *
 * Once something in a form inside it has been changed, closing it (×, Escape,
 * the back gesture) asks first. guard={false} is for prompts where there is
 * nothing worth keeping, such as confirming a password.
 */
export function Dialog({
  open, onClose, title, children, wide, guard = true,
}: { open: boolean; onClose: () => void; title: string; children: React.ReactNode; wide?: boolean; guard?: boolean }) {
  const ref = React.useRef<HTMLDialogElement>(null);
  const titleId = React.useId();
  const dirtyRef = React.useRef(false);
  const [dirty, setDirty] = React.useState(false);
  const mark = React.useCallback((v: boolean) => { dirtyRef.current = v; setDirty(v); }, []);
  const saved = React.useCallback(() => mark(false), [mark]);
  const openRef = React.useRef(open);
  openRef.current = open;
  React.useEffect(() => {
    const d = ref.current;
    if (!d) return;
    mark(false);
    if (open && !d.open) {
      d.showModal();
      // The browser would start on the Close button. Start in the first field,
      // or on the title where that would bring up a keyboard over the form.
      const typing = !window.matchMedia("(pointer: coarse)").matches;
      const first = typing ? d.querySelector<HTMLElement>("form :is(input, select, textarea):not([type=hidden], [type=file], :disabled)") : null;
      (first ?? d.querySelector<HTMLElement>("h2"))?.focus();
    }
    if (!open && d.open) d.close();
  }, [open, mark]);

  const requestClose = () => {
    if (dirtyRef.current && !window.confirm(DISCARD)) return false;
    mark(false);
    onClose();
    return true;
  };
  const touched = (t: EventTarget) => {
    if (guard && !dirtyRef.current && t instanceof Element && t.closest("form")) mark(true);
  };
  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      onClose={() => {
        // The browser can close it without asking (a second Escape).
        if (openRef.current && !requestClose()) ref.current?.showModal();
      }}
      onCancel={(e) => { e.preventDefault(); requestClose(); }}
      className={`m-auto w-[calc(100%-1rem)] ${wide ? "max-w-2xl" : "max-w-lg"} rounded-lg border bg-card p-0 text-card-foreground shadow-xl backdrop:bg-black/50`}
    >
      {open && (
        <div className="flex max-h-[90dvh] flex-col">
          {dirty && <LeaveGuard dirty={dirtyRef} />}
          <div className="flex items-center justify-between border-b px-4 py-3">
            <h2 id={titleId} tabIndex={-1} className="text-lg font-semibold outline-none">{title}</h2>
            <Button variant="ghost" size="icon" onClick={requestClose} aria-label="Close"><X /></Button>
          </div>
          <div className="overflow-y-auto p-4 has-data-form-actions:scroll-pb-24"
            onInput={(e) => touched(e.target)} onChange={(e) => touched(e.target)}
            // Buttons that change the form without typing, such as removing a part.
            onClickCapture={(e) => { if ((e.target as Element).closest("[data-changes]")) touched(e.target); }}>
            <SavedContext.Provider value={saved}>{children}</SavedContext.Provider>
          </div>
        </div>
      )}
    </dialog>
  );
}

export function useConfirm() {
  return React.useCallback((msg: string) => window.confirm(msg), []);
}
