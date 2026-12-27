import * as React from "react";

const KEY = "drivestead-reloaded";

/**
 * A page whose code loads on first use. After an update the server no longer has
 * the files an open tab asks for, so a failed load gets the new version by
 * reloading, but not twice in a row: a second failure has another cause.
 */
export function lazyPage(load: () => Promise<React.ComponentType>) {
  return React.lazy(async () => {
    try {
      return { default: await load() };
    } catch (e) {
      if (!navigator.onLine || Date.now() - Number(sessionStorage.getItem(KEY)) < 30_000) throw e;
      sessionStorage.setItem(KEY, String(Date.now()));
      window.location.reload();
      return new Promise<never>(() => { /* the page is on its way out */ });
    }
  });
}
