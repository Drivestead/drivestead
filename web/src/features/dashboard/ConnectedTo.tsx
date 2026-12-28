import * as React from "react";
import { get } from "@/lib/api";
import { onReachable, reachable, setReachable } from "@/lib/connection";
import { cn } from "@/lib/utils";

/** The address this app is open on. It only says connected while the server answers. */
export function ConnectedTo() {
  const up = React.useSyncExternalStore(onReachable, reachable);
  React.useEffect(() => {
    // Asking is what updates the answer; a failure is the news, not a problem.
    const ask = () => { if (!document.hidden) void get("api/auth/me").catch(() => {}); };
    const lost = () => setReachable(false);
    if (!navigator.onLine) lost();
    window.addEventListener("offline", lost);
    window.addEventListener("online", ask);
    document.addEventListener("visibilitychange", ask);
    return () => {
      window.removeEventListener("offline", lost);
      window.removeEventListener("online", ask);
      document.removeEventListener("visibilitychange", ask);
    };
  }, []);
  return (
    <p className="mt-10 text-center text-sm text-muted-foreground wrap-anywhere">
      <span className={cn("font-medium", up ? "text-success" : "text-destructive")}>{up ? "Connected to:" : "Not connected to:"}</span> {window.location.host}
    </p>
  );
}
