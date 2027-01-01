import * as React from "react";
import { useBlocker } from "react-router";

export const DISCARD = "Discard what you typed?";

// What would be lost if the page went away, for when the session ends under
// it (see SignInAgain): guarded forms, and any other form someone has typed in.
const guards = new Set<React.RefObject<boolean>>();
const typed = new Set<Element>();

function noteTyping(e: Event) {
  const form = e.target instanceof Element ? e.target.closest("form") : null;
  if (form && !form.closest("[data-signin]")) typed.add(form);
}
if (typeof document !== "undefined") {
  document.addEventListener("input", noteTyping, true);
  document.addEventListener("change", noteTyping, true);
}

export function hasUnsaved(): boolean {
  for (const f of typed) if (!f.isConnected) typed.delete(f);
  return typed.size > 0 || [...guards].some((g) => g.current);
}

/** For giving the entries up: nothing should ask about them after this. */
export function forgetUnsaved() {
  typed.clear();
  for (const g of guards) g.current = false;
}

/**
 * Asks before the page is left (a link, the phone's back gesture, reload or
 * closing the tab). Mount it only while there is something to lose: the router
 * supports one blocker at a time. dirty is read at the moment of leaving, so a
 * form that has just saved can clear it and navigate at once.
 */
export function LeaveGuard({ dirty }: { dirty: React.RefObject<boolean> }) {
  const blocker = useBlocker(React.useCallback(
    ({ currentLocation: a, nextLocation: b }: { currentLocation: { pathname: string; search: string }; nextLocation: { pathname: string; search: string } }) =>
      !!dirty.current && a.pathname + a.search !== b.pathname + b.search,
    [dirty],
  ));
  React.useEffect(() => {
    guards.add(dirty);
    return () => { guards.delete(dirty); };
  }, [dirty]);
  React.useEffect(() => {
    if (blocker.state !== "blocked") return;
    if (window.confirm(DISCARD)) blocker.proceed();
    else blocker.reset();
  }, [blocker]);
  React.useEffect(() => {
    const warn = (e: BeforeUnloadEvent) => { if (dirty.current) e.preventDefault(); };
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);
  return null;
}
