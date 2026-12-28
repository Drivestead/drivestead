import * as React from "react";
import { useLocation } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { api, ApiError } from "@/lib/api";
import { useMediaQuery } from "@/lib/useMediaQuery";
import { APP_NAME } from "@/lib/brand";
import { canRefresh, isPull, pullDistance, THRESHOLD } from "./pull";

/** ready: letting go refreshes. leaving: done, the car drives off. note: a problem, in words. */
type Phase = "idle" | "pull" | "ready" | "busy" | "leaving" | "note";

const wait = (ms: number) => new Promise((done) => setTimeout(done, ms));

/** Whether something on the page could lose its state, or has the finger's attention already. */
function occupied(target: Element): boolean {
  if (document.querySelector("dialog[open], header details[open], main form")) return true;
  if (document.activeElement?.matches("input, select, textarea") || target.closest("input, select, textarea")) return true;
  if ([...document.querySelectorAll<HTMLInputElement>("main :is(input:not([type=checkbox], [type=radio]), textarea)")].some((f) => f.value)) return true;
  for (let el: Element | null = target; el && el !== document.body; el = el.parentElement) if (el.scrollTop > 0) return true;
  return false;
}

/**
 * The strip above the header. It fills the gap when the page is pulled down
 * past its top, in the header's color. In the installed app, which has no
 * reload button, pulling also refreshes the data on the page (never the page
 * itself). A browser tab keeps the browser's own gesture.
 */
export function PullToRefresh() {
  const qc = useQueryClient();
  const path = useLocation().pathname;
  const installed = useMediaQuery("(display-mode: standalone)");
  const [phase, setPhase] = React.useState<Phase>("idle");
  const [note, setNote] = React.useState("");
  const [said, setSaid] = React.useState("");
  const enabled = installed && canRefresh(path);

  React.useEffect(() => {
    if (!enabled) return;
    const root = document.documentElement;
    let gone = false;
    let resting = true;
    let start: { x: number; y: number } | null = null;
    let from: number | null = null; // where the pull began, once it is one
    let shown = 0;

    const move = (px: number, how: "follow" | "glide") => {
      shown = px;
      root.dataset.pull = how;
      root.style.setProperty("--pull", `${px}px`);
      root.style.setProperty("--pulled", String(Math.min(px / THRESHOLD, 1)));
    };
    const rest = () => {
      delete root.dataset.pull;
      root.style.removeProperty("--pull");
      root.style.removeProperty("--pulled");
      resting = true;
    };
    const settle = async () => {
      move(0, "glide");
      await wait(320);
      if (gone) return;
      setPhase("idle");
      rest();
    };

    const refresh = async () => {
      setPhase("busy");
      setSaid("Refreshing");
      move(THRESHOLD, "glide");
      let problem = "";
      try {
        if (!navigator.onLine) throw new TypeError("offline");
        // Ask for something small first: with no answer, what is on the page stays.
        await Promise.all([api("api/auth/me", { signal: AbortSignal.timeout(10_000) }), wait(900)]);
        await Promise.race([qc.invalidateQueries(), wait(15_000)]);
      } catch (e) {
        problem = !navigator.onLine ? "You're offline. Nothing was refreshed."
          : e instanceof ApiError ? "Couldn't refresh. Try again shortly."
          : `Can't reach ${APP_NAME}. Nothing was refreshed.`;
      }
      if (gone) return;
      setSaid(problem || "Up to date");
      setNote(problem);
      setPhase(problem ? "note" : "leaving");
      await wait(problem ? 2600 : 380);
      if (!gone) await settle();
    };

    const down = (e: TouchEvent) => {
      if (from !== null) return up(e); // a second finger calls it off
      start = null;
      if (!resting || e.touches.length !== 1 || window.scrollY > 0 || occupied(e.target as Element)) return;
      start = { x: e.touches[0].clientX, y: e.touches[0].clientY };
    };
    const drag = (e: TouchEvent) => {
      if (!start) return;
      const { clientX: x, clientY: y } = e.touches[0];
      if (from === null) {
        // The first move decides whose gesture it is, before the browser scrolls.
        if (!e.cancelable || !isPull(x - start.x, y - start.y)) { start = null; return; }
        from = y;
        resting = false;
        setSaid("");
      }
      e.preventDefault();
      move(pullDistance(y - from), "follow");
      setPhase(shown >= THRESHOLD ? "ready" : "pull");
    };
    const up = (e: TouchEvent) => {
      if (from === null) return;
      start = from = null;
      void (e.type === "touchend" && shown >= THRESHOLD ? refresh() : settle());
    };

    document.addEventListener("touchstart", down, { passive: true });
    document.addEventListener("touchmove", drag, { passive: false });
    document.addEventListener("touchend", up);
    document.addEventListener("touchcancel", up);
    return () => {
      gone = true;
      rest();
      setPhase("idle");
      document.removeEventListener("touchstart", down);
      document.removeEventListener("touchmove", drag);
      document.removeEventListener("touchend", up);
      document.removeEventListener("touchcancel", up);
    };
  }, [enabled, path, qc]);

  return (
    <>
      <div className="pull-strip" data-phase={phase}>
        {phase === "note" ? <p className="pull-note">{note}</p> : phase !== "idle" && <Road />}
      </div>
      <p role="status" className="sr-only">{said}</p>
    </>
  );
}

/** A small hatchback, drawn in the logo's round strokes, on its way along the road. */
function Road() {
  return (
    <div aria-hidden className="pull-road">
      <svg viewBox="0 0 104 36" className="pull-car" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round">
        <path className="pull-beam" d="M71 18 102 11V32L71 22Z" fill="currentColor" stroke="none" />
        <g className="pull-body">
          <path d="M11 27H8Q4 27 4 23V17Q4 13 7 11L14 5Q16.500 3 20 3H36Q39.500 3 42 5.500L49 12.500 62 15Q68 16.500 68 22V24Q68 27 65 27H63" />
          <path d="M25 27H49" />
          <path d="M13 13H41M29 4V13" strokeWidth="2.500" />
        </g>
        {[18, 56].map((x) => (
          <g key={x} transform={`translate(${x} 27)`}>
            <g className="pull-wheel"><circle r="6" /><path d="M0-2.500V2.500M-2.500 0H2.500" strokeWidth="2" /></g>
          </g>
        ))}
      </svg>
      <div className="pull-line" />
    </div>
  );
}
