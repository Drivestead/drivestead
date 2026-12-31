import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Camera, FileText, ImagePlus, Star, Trash2 } from "lucide-react";
import { apiUrl, del, post, upload } from "@/lib/api";
import { shrinkPhoto } from "@/lib/photo";
import { useAttachments } from "@/lib/queries";
import type { Attachment } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { ErrorBox, Spinner } from "@/components/ui/misc";

/**
 * Photo/receipt gallery with upload from camera or gallery. canUpload is
 * false where the caller may only look (e.g. a vehicle shared view-only);
 * each file's own can_edit decides whether it can be deleted.
 */
export function Attachments({
  vehicleId, serviceRecordId, upgradeId, expenseId, fuelLogId, issueId, kind = "photo", allowCover, canUpload = true,
}: { vehicleId: number; serviceRecordId?: number; upgradeId?: number; expenseId?: number; fuelLogId?: number; issueId?: number; kind?: "photo" | "receipt"; allowCover?: boolean; canUpload?: boolean }) {
  const qc = useQueryClient();
  const list = useAttachments(vehicleId, { service_record_id: serviceRecordId, upgrade_id: upgradeId, expense_id: expenseId, fuel_log_id: fuelLogId, issue_id: issueId });
  const [busy, setBusy] = React.useState(false);
  const [err, setErr] = React.useState<unknown>(null);
  const fileRef = React.useRef<HTMLInputElement>(null);
  const camRef = React.useRef<HTMLInputElement>(null);

  const refresh = () => {
    qc.invalidateQueries({ queryKey: ["attachments", vehicleId] });
    qc.invalidateQueries({ queryKey: ["vehicles"] });
    if (issueId) qc.invalidateQueries({ queryKey: ["issues"] });
    if (fuelLogId) qc.invalidateQueries({ queryKey: ["fuel"] });
  };

  const onFiles = async (files: FileList | null) => {
    if (!files?.length) return;
    setBusy(true);
    setErr(null);
    try {
      for (const f of Array.from(files)) {
        const fd = new FormData();
        fd.append("kind", f.type === "application/pdf" ? "receipt" : kind);
        if (serviceRecordId) fd.append("service_record_id", String(serviceRecordId));
        if (upgradeId) fd.append("upgrade_id", String(upgradeId));
        if (fuelLogId) fd.append("fuel_log_id", String(fuelLogId));
        if (issueId) fd.append("issue_id", String(issueId));
        if (expenseId) fd.append("expense_id", String(expenseId));
        fd.append("file", await shrinkPhoto(f));
        await upload(`api/vehicles/${vehicleId}/attachments`, fd);
      }
      refresh();
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
      if (fileRef.current) fileRef.current.value = "";
      if (camRef.current) camRef.current.value = "";
    }
  };

  const items = (list.data ?? []).filter((a) => (serviceRecordId || upgradeId || expenseId || fuelLogId || issueId) ? true : !a.service_record_id && !a.upgrade_id && !a.expense_id && !a.fuel_log_id && !a.issue_id);

  return (
    <div className="grid gap-3">
      {canUpload && <div className="flex flex-wrap gap-2">
        <input ref={camRef} type="file" accept="image/*" capture="environment" hidden onChange={(e) => onFiles(e.target.files)} />
        <input ref={fileRef} type="file" accept="image/jpeg,image/png,image/webp,image/heic,image/heif,application/pdf" multiple hidden onChange={(e) => onFiles(e.target.files)} />
        <Button variant="outline" size="sm" onClick={() => camRef.current?.click()} disabled={busy}><Camera /> Take photo</Button>
        <Button variant="outline" size="sm" onClick={() => fileRef.current?.click()} disabled={busy}><ImagePlus /> Upload file</Button>
        {busy && <Spinner />}
      </div>}
      {!canUpload && items.length === 0 && !list.isLoading && <p className="text-sm text-muted-foreground">No files.</p>}
      <ErrorBox error={err} />
      {items.length > 0 && (
        <div className="grid grid-cols-3 gap-2 sm:grid-cols-4 lg:grid-cols-6">
          {items.map((a) => <Tile key={a.id} a={a} allowCover={allowCover} onChange={refresh} />)}
        </div>
      )}
    </div>
  );
}

function Tile({ a, allowCover, onChange }: { a: Attachment; allowCover?: boolean; onChange: () => void }) {
  const remove = async () => {
    if (!window.confirm("Delete this file?")) return;
    await del(`api/attachments/${a.id}`);
    onChange();
  };
  const cover = async () => {
    await post(`api/attachments/${a.id}/cover`);
    onChange();
  };
  return (
    <div className="group relative overflow-hidden rounded-md border bg-muted">
      <a href={apiUrl(`api/attachments/${a.id}/file`)} target="_blank" rel="noopener noreferrer" className="block aspect-square">
        {a.has_thumb ? (
          <img src={apiUrl(`api/attachments/${a.id}/thumb`)} alt={a.original_name ?? "photo"} loading="lazy" className="size-full object-cover" />
        ) : (
          <div className="flex size-full flex-col items-center justify-center gap-1 p-2 text-center text-xs text-muted-foreground">
            <FileText className="size-8" />
            <span className="line-clamp-2 break-all">{a.original_name ?? "PDF"}</span>
          </div>
        )}
      </a>
      {a.is_cover && <span className="absolute left-1 top-1 rounded bg-primary px-1.5 py-0.5 text-[10px] font-semibold text-primary-foreground">Cover photo</span>}
      <div className="absolute inset-x-0 bottom-0 flex justify-end gap-1 bg-gradient-to-t from-black/60 p-1">
        {allowCover && a.kind === "photo" && !a.is_cover && (
          <button type="button" onClick={cover} className="rounded bg-black/50 p-1.5 text-white" aria-label="Set as cover"><Star className="size-4" /></button>
        )}
        {a.can_edit && <button type="button" onClick={remove} className="rounded bg-black/50 p-1.5 text-white" aria-label="Delete"><Trash2 className="size-4" /></button>}
      </div>
    </div>
  );
}
