import type { Accent } from "@/lib/types";

export type Theme = "light" | "dark" | "system";

export function getTheme(): Theme {
  return (localStorage.getItem("vet-theme") as Theme) || "system";
}

export function applyTheme(t: Theme = getTheme()) {
  const dark = t === "dark" || (t === "system" && window.matchMedia("(prefers-color-scheme: dark)").matches);
  document.documentElement.classList.toggle("dark", dark);
  document.querySelector('meta[name="theme-color"]')?.setAttribute("content", dark ? "#1b212a" : "#14181f");
}

export function setTheme(t: Theme) {
  localStorage.setItem("vet-theme", t);
  applyTheme(t);
}

/** Shows a highlight color. Keeps nothing: the choice is saved with the account. */
export function showAccent(a: Accent) {
  document.documentElement.dataset.accent = a;
}

/** The signed-in user's color, kept so the next page load opens with it. None while signed out. */
export function applyAccent(a: Accent | null) {
  if (a) localStorage.setItem("vet-accent", a); else localStorage.removeItem("vet-accent");
  showAccent(a ?? "ink");
}

export function applyStoredAccent() {
  showAccent((localStorage.getItem("vet-accent") as Accent) || "ink");
}
