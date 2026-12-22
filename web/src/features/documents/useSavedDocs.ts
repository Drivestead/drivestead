import * as React from "react";
import { offlineSupported, onSavedChange, savedIds } from "@/lib/offlineDocs";

/** IDs of documents saved on this device; updates when the set changes. */
export function useSavedIds(): Set<number> {
  const [ids, setIds] = React.useState<Set<number>>(new Set());
  React.useEffect(() => {
    if (!offlineSupported()) return;
    let live = true;
    const load = () => { savedIds().then((s) => { if (live) setIds(s); }); };
    load();
    const off = onSavedChange(load);
    return () => { live = false; off(); };
  }, []);
  return ids;
}
