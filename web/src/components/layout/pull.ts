/** How far the page has to come down for letting go to refresh, and where it waits meanwhile. */
export const THRESHOLD = 84;
const LIMIT = 190;

/** How far the page moves for a finger that moved this far: less and less, like the system's own bounce. In whole pixels, which leave no seams. */
export function pullDistance(dy: number): number {
  return dy <= 0 ? 0 : Math.round(LIMIT * (1 - 1 / ((dy * 0.7) / LIMIT + 1)));
}

/** Down, and clearly not sideways: tables, tabs and charts keep their own gestures. */
export function isPull(dx: number, dy: number): boolean {
  return dy > 0 && dy > Math.abs(dx) * 1.5;
}

/** Pages that only show data. The others hold forms, where a refresh could replace what was typed. */
export function canRefresh(pathname: string): boolean {
  return /^\/(vehicles(\/\d+)?|service|insights|reports)?\/?$/.test(pathname);
}
