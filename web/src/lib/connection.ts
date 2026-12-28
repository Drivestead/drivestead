// Whether the server answered the last time the app asked it something.
let up = true;
const listeners = new Set<() => void>();

export const reachable = () => up;

export function setReachable(now: boolean) {
  if (up === now) return;
  up = now;
  listeners.forEach((changed) => changed());
}

export function onReachable(changed: () => void) {
  listeners.add(changed);
  return () => { listeners.delete(changed); };
}
