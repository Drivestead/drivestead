import * as React from "react";

/** Whether a media query matches, kept up to date as the window changes. */
export function useMediaQuery(query: string): boolean {
  const subscribe = React.useCallback((changed: () => void) => {
    const m = window.matchMedia(query);
    m.addEventListener("change", changed);
    return () => m.removeEventListener("change", changed);
  }, [query]);
  return React.useSyncExternalStore(subscribe, () => window.matchMedia(query).matches);
}
