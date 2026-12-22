import { Logo } from "@/components/layout/Logo";
import * as React from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, CloudOff, RefreshCw } from "lucide-react";
import { get } from "@/lib/api";
import { listSaved, offlineSupported, savedFile, savedIds, syncSaved, type SavedDoc } from "@/lib/offlineDocs";
import type { DocumentFile, VehicleDocument } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { EmptyState, Loading } from "@/components/ui/misc";
import { DocFacts, DocIcon, ExpiryBadge, FileView, docTitle, localExpiry } from "./shared";

/** Does this device hold any documents saved for offline use? */
export function useHasSavedDocs(enabled: boolean) {
  const [has, setHas] = React.useState<boolean | null>(null);
  React.useEffect(() => {
    if (!enabled) return;
    if (!offlineSupported()) { setHas(false); return; }
    listSaved().then((l) => setHas(l.length > 0));
  }, [enabled]);
  return has;
}

/**
 * Read-only screen for documents saved on this device, shown when the app
 * can't reach the server. Works signed out by design: see offlineDocs.ts.
 */
export function OfflineDocuments({ onRetry }: { onRetry: () => void }) {
  const [docs, setDocs] = React.useState<SavedDoc[] | null>(null);
  const [open, setOpen] = React.useState<VehicleDocument | null>(null);
  React.useEffect(() => { listSaved().then(setDocs); }, []);

  if (docs === null) return <Loading />;
  return (
    <div className="mx-auto min-h-dvh max-w-2xl px-4 pb-10 pt-4">
      <header className="mb-4 flex items-center gap-2">
        <Logo className="h-6" />
        <span className="ml-auto flex items-center gap-1.5 rounded-full bg-muted px-2.5 py-1 text-xs font-medium text-muted-foreground">
          <CloudOff className="size-3.5" /> Offline
        </span>
      </header>
      {open ? (
        <OfflineDoc d={open} onBack={() => setOpen(null)} />
      ) : (
        <>
          <h1 className="text-2xl font-bold tracking-tight">Saved documents</h1>
          <p className="mb-4 text-sm text-muted-foreground">You're offline. These documents are saved on this device. Everything else needs a connection.</p>
          {docs.length === 0 ? (
            <EmptyState icon={<CloudOff className="size-8" />} title="Nothing saved on this device">
              When you're online, open a vehicle's Documents tab and turn on "Save on this device".
            </EmptyState>
          ) : (
            <div className="grid grid-cols-1 gap-2">
              {docs.map(({ doc }) => {
                const ex = localExpiry(doc);
                return (
                  <button key={doc.id} type="button" onClick={() => setOpen(doc)}
                    className="flex items-center gap-3 rounded-lg border bg-card p-3 text-left hover:bg-accent">
                    <DocIcon type={doc.doc_type} className="size-6 shrink-0 text-primary" />
                    <span className="min-w-0 flex-1">
                      <span className="block break-words font-medium">{docTitle(doc)}</span>
                      <span className="block truncate text-xs text-muted-foreground">{doc.vehicle_name}</span>
                    </span>
                    <span className="shrink-0"><ExpiryBadge status={ex.status} days={ex.days} expires={doc.expires_on} /></span>
                  </button>
                );
              })}
            </div>
          )}
          <Button variant="outline" className="mt-6 w-full" onClick={onRetry}><RefreshCw /> Try to reconnect</Button>
        </>
      )}
    </div>
  );
}

function OfflineDoc({ d, onBack }: { d: VehicleDocument; onBack: () => void }) {
  const ex = localExpiry(d);
  return (
    <div className="grid grid-cols-1 gap-4">
      <Button variant="ghost" className="justify-self-start" onClick={onBack}><ArrowLeft /> All saved documents</Button>
      <Card>
        <CardContent className="grid grid-cols-1 gap-3 pt-4">
          <div className="flex items-center gap-2">
            <DocIcon type={d.doc_type} className="size-5 text-primary" />
            <h1 className="text-lg font-semibold">{docTitle(d)}</h1>
          </div>
          <p className="text-sm text-muted-foreground">{d.vehicle_name}</p>
          <div><ExpiryBadge status={ex.status} days={ex.days} expires={d.expires_on} /></div>
          <DocFacts d={d} />
        </CardContent>
      </Card>
      {d.files.map((f) => <SavedFile key={f.id} f={f} />)}
    </div>
  );
}

function SavedFile({ f }: { f: DocumentFile }) {
  const [url, setUrl] = React.useState<string | null>(null);
  const [missing, setMissing] = React.useState(false);
  React.useEffect(() => {
    let u: string | null = null;
    savedFile(f.id).then((b) => {
      if (!b) { setMissing(true); return; }
      u = URL.createObjectURL(b);
      setUrl(u);
    });
    return () => { if (u) URL.revokeObjectURL(u); };
  }, [f.id]);
  if (missing) return <p className="text-sm text-muted-foreground">A file of this document isn't saved on this device.</p>;
  if (!url) return <Loading />;
  return <FileView src={url} mime={f.mime_type} name={f.original_name} />;
}

/**
 * While signed in and online: keep saved copies current (renewed documents,
 * new files) and drop deleted or no-longer-shared ones. Only runs when this
 * device has saved documents.
 */
export function useOfflineDocsSync(userId: number) {
  const [hasSaved, setHasSaved] = React.useState(false);
  React.useEffect(() => {
    if (!offlineSupported()) return;
    savedIds().then((s) => setHasSaved(s.size > 0));
  }, []);
  const all = useQuery({
    queryKey: ["documents", "all"],
    queryFn: () => get<VehicleDocument[]>("api/documents"),
    enabled: hasSaved,
  });
  React.useEffect(() => {
    if (all.data) void syncSaved(all.data, userId);
  }, [all.data, userId]);
}
