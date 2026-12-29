import * as React from "react";
import { useBlocker } from "react-router";

export const DISCARD = "Discard what you typed?";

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
