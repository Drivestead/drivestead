import { APP_NAME } from "@/lib/brand";
import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import { CloudOff, FileText, Pencil, Plus, Trash2 } from "lucide-react";
import { apiUrl, del } from "@/lib/api";
import { useVehicleDocuments } from "@/lib/queries";
import { offlineSupported, removeDoc, saveDoc } from "@/lib/offlineDocs";
import type { DocumentFile, Vehicle, VehicleDocument } from "@/lib/types";
import { useUser } from "@/features/auth/auth";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Dialog } from "@/components/ui/dialog";
import { Checkbox } from "@/components/ui/input";
import { EmptyState, ErrorBox, Loading, Notice } from "@/components/ui/misc";
import { DocFacts, DocIcon, ExpiryBadge, FileView, docTitle } from "./shared";
import { DocumentFiles, DocumentForm, type FailedUpload } from "./DocumentForm";
import { useSavedIds } from "./useSavedDocs";

export function DocumentsTab({ v }: { v: Vehicle }) {
  const list = useVehicleDocuments(v.id);
  const saved = useSavedIds();
  // The open add/edit dialog; doc is null while adding.
  const [editing, setEditing] = React.useState<{ doc: VehicleDocument | null; failed?: FailedUpload[] } | null>(null);
  const [viewing, setViewing] = React.useState<{ doc: VehicleDocument; file: DocumentFile } | null>(null);

  if (list.isLoading) return <Loading />;
  if (list.error) return <ErrorBox error={list.error} />;
  const docs = list.data ?? [];
  // People the vehicle is shared with can view and save; only the owner edits.
  const isOwner = v.access === "owner";
  // Keep the dialog's copy fresh after uploads.
  const current = editing?.doc ? docs.find((d) => d.id === editing.doc?.id) ?? editing.doc : null;
  const created = (d: VehicleDocument, failed: FailedUpload[]) => {
    // Close on success. If a file failed, show the saved document so it can
    // be retried, even when the dialog was closed during the upload. Leave
    // a dialog opened since then alone.
    setEditing((now) => {
      if (now !== editing && now !== null) return now;
      return failed.length ? { doc: d, failed } : null;
    });
  };

  return (
    <div className="grid grid-cols-1 gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-sm text-muted-foreground">Registration, insurance card, inspection and other papers, with expiry reminders.</p>
        {isOwner && <Button onClick={() => setEditing({ doc: null })}><Plus /> Add document</Button>}
      </div>
      {!offlineSupported() && (
        <Notice>Saving documents for offline use needs HTTPS. Open {APP_NAME} through your HTTPS address to turn it on.</Notice>
      )}
      {docs.length === 0 ? (
        <EmptyState icon={<FileText className="size-8" />} title="No documents yet">
          {isOwner ? "Add your registration or insurance card to get a reminder before it expires." : "The owner hasn't added any documents to this vehicle."}
        </EmptyState>
      ) : (
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          {docs.map((d) => (
            <DocCard key={d.id} d={d} saved={saved.has(d.id)} onEdit={() => setEditing({ doc: d })}
              onView={(file) => setViewing({ doc: d, file })} />
          ))}
        </div>
      )}

      <Dialog open={editing !== null} onClose={() => setEditing(null)} title={current ? "Edit document" : "Add document"}>
        {current ? (
          <div className="grid gap-6">
            <section className="grid gap-2">
              <h3 className="text-sm font-semibold">Files</h3>
              <DocumentFiles key={current.id} doc={current} initialFailed={editing?.failed}
                onChange={(d) => setEditing((now) => (now?.doc?.id === d.id ? { ...now, doc: d } : now))} />
            </section>
            <section className="grid gap-2 border-t pt-4">
              <h3 className="text-sm font-semibold">Details</h3>
              <DocumentForm key={current.id} vehicleId={v.id} doc={current} onSaved={() => setEditing(null)} />
            </section>
          </div>
        ) : editing ? (
          <DocumentForm vehicleId={v.id} onSaved={created} />
        ) : null}
      </Dialog>

      <Dialog open={viewing !== null} onClose={() => setViewing(null)} title={viewing ? docTitle(viewing.doc) : ""} wide>
        {viewing && <FileView src={apiUrl(`api/document-files/${viewing.file.id}/file`)} mime={viewing.file.mime_type} name={viewing.file.original_name} />}
      </Dialog>
    </div>
  );
}

function DocCard({ d, saved, onEdit, onView }: { d: VehicleDocument; saved: boolean; onEdit: () => void; onView: (f: DocumentFile) => void }) {
  const user = useUser();
  const qc = useQueryClient();
  // The requested state while a save/remove runs, so the box responds at once.
  const [want, setWant] = React.useState<boolean | null>(null);
  const busy = want !== null;
  const [err, setErr] = React.useState<unknown>(null);

  const toggleSaved = async (on: boolean) => {
    setWant(on);
    setErr(null);
    try {
      if (on) await saveDoc(d, user.id);
      else await removeDoc(d.id);
    } catch (e) {
      setErr(e);
    } finally {
      setWant(null);
    }
  };
  const remove = async () => {
    if (!window.confirm(`Delete ${docTitle(d)} and its files? This cannot be undone.`)) return;
    try {
      await removeDoc(d.id);
      await del(`api/documents/${d.id}`);
      qc.invalidateQueries({ queryKey: ["documents"] });
    } catch (e) {
      setErr(e);
    }
  };

  return (
    <Card className={d.status === "overdue" || d.status === "due" ? "border-destructive/50" : d.status === "upcoming" ? "border-warning/60" : undefined}>
      <CardContent className="grid grid-cols-1 gap-3 pt-4">
        <div className="flex items-start justify-between gap-2">
          <div className="flex min-w-0 items-start gap-2">
            <DocIcon type={d.doc_type} className="mt-0.5 size-5 shrink-0 text-primary" />
            <h3 className="min-w-0 break-words font-semibold">{docTitle(d)}</h3>
          </div>
          {d.can_edit && (
            <div className="-mr-2 -mt-1 flex shrink-0">
              <Button variant="ghost" size="icon" onClick={onEdit} aria-label={`Edit ${docTitle(d)}`}><Pencil /></Button>
              <Button variant="ghost" size="icon" onClick={remove} aria-label={`Delete ${docTitle(d)}`}><Trash2 /></Button>
            </div>
          )}
        </div>
        <div><ExpiryBadge status={d.status} days={d.days_remaining} expires={d.expires_on} /></div>
        <DocFacts d={d} />
        {d.files.length > 0 ? (
          <div className="flex flex-wrap gap-2">
            {d.files.map((f) => (
              <button key={f.id} type="button" onClick={() => onView(f)} aria-label={`View ${f.original_name ?? "file"}`}
                className="size-16 overflow-hidden rounded-md border bg-muted hover:ring-2 hover:ring-ring">
                {f.has_thumb
                  ? <img src={apiUrl(`api/document-files/${f.id}/thumb`)} alt="" className="size-full object-cover" />
                  : <span className="flex size-full items-center justify-center"><FileText className="size-6 text-muted-foreground" /></span>}
              </button>
            ))}
          </div>
        ) : d.can_edit ? (
          <button type="button" onClick={onEdit} className="text-left text-sm text-primary underline underline-offset-4">Add a photo or PDF</button>
        ) : null}
        {offlineSupported() && (
          <div className="border-t pt-3">
            <Checkbox
              label={<span className="flex items-center gap-1.5"><CloudOff className="size-4" /> Save on this device for offline use</span>}
              checked={want ?? saved} disabled={busy} onChange={(e) => toggleSaved(e.target.checked)} />
            {(want ?? saved) && <p className="mt-1 pl-8 text-xs text-muted-foreground">Viewable with no signal. Anyone with this unlocked device can see it. Removed when you sign out.</p>}
          </div>
        )}
        <ErrorBox error={err} />
      </CardContent>
    </Card>
  );
}
