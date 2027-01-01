import { FormActions } from "@/components/ui/form-actions";
import * as React from "react";
import { useForm } from "react-hook-form";
import { useQueryClient } from "@tanstack/react-query";
import { Camera, FileText, ImagePlus, Trash2, X } from "lucide-react";
import { ApiError, applyFieldErrors, apiUrl, del, post, put, upload } from "@/lib/api";
import { parseNumber, UNREADABLE_WHOLE } from "@/lib/numbers";
import type { DocumentFile, DocumentType, VehicleDocument } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Input, Select, Textarea } from "@/components/ui/input";
import { SubmitErrors } from "@/components/ui/submit-errors";
import { ErrorBox, Field, Spinner } from "@/components/ui/misc";
import { DOC_TYPES } from "./shared";

type Values = {
  doc_type: DocumentType; label: string; number: string; issuer: string;
  issued_on: string; expires_on: string; remind_days: string; notes: string;
};
const opt = (s: string) => (s.trim() === "" ? null : s.trim());
const MAX_FILES = 4;
const tooMany = `A document holds up to ${MAX_FILES} files, so the rest were left out.`;

/** A chosen file that could not be uploaded, kept so it can be retried. */
export type FailedUpload = { file: File; reason: string };

/** Upload files one at a time. One failure doesn't stop the others. */
async function uploadFiles(docId: number, files: File[]) {
  const added: DocumentFile[] = [];
  const failed: FailedUpload[] = [];
  for (const file of files) {
    const fd = new FormData();
    fd.append("file", file);
    try {
      added.push(await upload<DocumentFile>(`api/documents/${docId}/files`, fd));
    } catch (e) {
      failed.push({ file, reason: e instanceof ApiError ? (e.fields.file ?? e.message) : "The connection failed." });
    }
  }
  return { added, failed };
}

function FilePickers({ disabled, onPick }: { disabled: boolean; onPick: (files: File[]) => void }) {
  const fileRef = React.useRef<HTMLInputElement>(null);
  const camRef = React.useRef<HTMLInputElement>(null);
  const pick = (e: React.ChangeEvent<HTMLInputElement>) => {
    // Copy before resetting: clearing the value empties the FileList.
    const files = Array.from(e.target.files ?? []);
    e.target.value = "";
    if (files.length) onPick(files);
  };
  return (
    <>
      <input ref={camRef} type="file" accept="image/*" capture="environment" hidden onChange={pick} />
      <input ref={fileRef} type="file" accept="image/jpeg,image/png,image/webp,image/heic,image/heif,application/pdf" multiple hidden onChange={pick} />
      <Button type="button" variant="outline" size="sm" onClick={() => camRef.current?.click()} disabled={disabled}><Camera /> Take photo</Button>
      <Button type="button" variant="outline" size="sm" onClick={() => fileRef.current?.click()} disabled={disabled}><ImagePlus /> Upload file</Button>
    </>
  );
}

/** Preview of a file that hasn't been uploaded yet. */
function ChosenFile({ file, disabled, onRemove }: { file: File; disabled: boolean; onRemove: () => void }) {
  const img = React.useRef<HTMLImageElement>(null);
  // Some formats (HEIC outside Safari) can't be drawn; show the name instead.
  const [broken, setBroken] = React.useState(false);
  const isImage = file.type.startsWith("image/") && !broken;
  React.useEffect(() => {
    if (!isImage || !img.current) return;
    const url = URL.createObjectURL(file);
    img.current.src = url;
    return () => URL.revokeObjectURL(url);
  }, [file, isImage]);
  return (
    <div className="relative overflow-hidden rounded-md border bg-muted">
      <div className="aspect-square">
        {isImage ? (
          <img ref={img} alt={file.name} onError={(e) => { if (e.currentTarget.getAttribute("src")) setBroken(true); }} className="size-full object-cover" />
        ) : (
          <div className="flex size-full flex-col items-center justify-center gap-1 p-1 text-center text-[10px] text-muted-foreground">
            <FileText className="size-6" /><span className="line-clamp-2 break-all">{file.name}</span>
          </div>
        )}
      </div>
      <button type="button" onClick={onRemove} disabled={disabled} className="absolute right-1 top-1 rounded bg-black/60 p-1.5 text-white" aria-label={`Remove ${file.name}`}>
        <X className="size-4" />
      </button>
    </div>
  );
}

/**
 * Create or edit a document's details. A new document can take files too:
 * they upload after it is saved, and onSaved receives any that failed.
 */
export function DocumentForm({ vehicleId, doc, onSaved }: {
  vehicleId: number; doc?: VehicleDocument; onSaved: (d: VehicleDocument, failed: FailedUpload[]) => void;
}) {
  const qc = useQueryClient();
  const [err, setErr] = React.useState<string | null>(null);
  const [chosen, setChosen] = React.useState<File[]>([]);
  const [leftOut, setLeftOut] = React.useState(false);
  const choose = (files: File[]) => {
    setLeftOut(chosen.length + files.length > MAX_FILES);
    setChosen([...chosen, ...files].slice(0, MAX_FILES));
  };
  const { register, handleSubmit, setError, watch, formState } = useForm<Values>({
    defaultValues: {
      doc_type: doc?.doc_type ?? "registration", label: doc?.label ?? "", number: doc?.number ?? "",
      issuer: doc?.issuer ?? "", issued_on: doc?.issued_on ?? "", expires_on: doc?.expires_on ?? "",
      remind_days: doc?.remind_days?.toString() ?? "", notes: doc?.notes ?? "",
    },
  });
  const type = watch("doc_type");
  const submit = handleSubmit(async (v) => {
    setErr(null);
    const remindDays = parseNumber(v.remind_days, "whole");
    if (remindDays === undefined) {
      setError("remind_days", { message: UNREADABLE_WHOLE });
      return;
    }
    const body = {
      doc_type: v.doc_type, label: opt(v.label), number: opt(v.number), issuer: opt(v.issuer),
      issued_on: opt(v.issued_on), expires_on: opt(v.expires_on),
      remind_days: remindDays, notes: opt(v.notes),
    };
    try {
      const saved = doc
        ? await put<VehicleDocument>(`api/documents/${doc.id}`, body)
        : await post<VehicleDocument>(`api/vehicles/${vehicleId}/documents`, body);
      // The document exists from here on. Upload errors are handed to the
      // caller, never thrown, so this form can't be submitted a second time.
      const { added, failed } = doc ? { added: [], failed: [] } : await uploadFiles(saved.id, chosen);
      qc.invalidateQueries({ queryKey: ["documents"] });
      onSaved(added.length ? { ...saved, files: [...saved.files, ...added] } : saved, failed);
    } catch (e) {
      const m = applyFieldErrors(e, setError);
      if (m) setErr(m);
    }
  });
  const e = formState.errors;
  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      {err && <ErrorBox error={new Error(err)} />}
      {!doc && (
        <div className="grid gap-2">
          <h3 className="text-sm font-semibold">Photo or PDF (optional)</h3>
          <div className="flex flex-wrap items-center gap-2">
            <FilePickers disabled={formState.isSubmitting || chosen.length >= MAX_FILES} onPick={choose} />
            <span className="text-xs text-muted-foreground">{chosen.length}/{MAX_FILES} files</span>
          </div>
          {leftOut && <p className="text-xs text-muted-foreground" role="status">{tooMany}</p>}
          {chosen.length > 0 && (
            <div className="grid grid-cols-4 gap-2">
              {chosen.map((f, i) => (
                <ChosenFile key={`${i}-${f.name}-${f.size}-${f.lastModified}`} file={f} disabled={formState.isSubmitting}
                  onRemove={() => { setLeftOut(false); setChosen(chosen.filter((x) => x !== f)); }} />
              ))}
            </div>
          )}
        </div>
      )}
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="Type" htmlFor="doc_type" error={e.doc_type?.message}>
          <Select id="doc_type" {...register("doc_type")}>
            {DOC_TYPES.map((t) => <option key={t.value} value={t.value}>{t.label}</option>)}
          </Select>
        </Field>
        <Field label={type === "other" ? "Name" : "Label (optional)"} htmlFor="label" error={e.label?.message}
          hint={type === "other" ? undefined : "e.g. State Farm, 2027 renewal"}>
          <Input id="label" maxLength={120} {...register("label")} />
        </Field>
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="Number" htmlFor="number" error={e.number?.message} hint="Policy, registration or certificate number">
          <Input id="number" maxLength={80} autoComplete="off" {...register("number")} />
        </Field>
        <Field label="Issued by" htmlFor="issuer" error={e.issuer?.message} hint="Insurer, state or station">
          <Input id="issuer" maxLength={120} {...register("issuer")} />
        </Field>
      </div>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Issued" htmlFor="issued_on" error={e.issued_on?.message}><Input id="issued_on" type="date" {...register("issued_on")} /></Field>
        <Field label="Expires" htmlFor="expires_on" error={e.expires_on?.message}><Input id="expires_on" type="date" {...register("expires_on")} /></Field>
      </div>
      <Field label="Remind me (days before expiry)" htmlFor="remind_days" error={e.remind_days?.message}
        hint="Leave empty to use your reminder lead time from Settings.">
        <Input id="remind_days" inputMode="numeric" placeholder="e.g. 30" {...register("remind_days")} />
      </Field>
      <Field label="Notes" htmlFor="notes" error={e.notes?.message}><Textarea id="notes" {...register("notes")} /></Field>
      <FormActions>
        <SubmitErrors errors={e} />
        <Button type="submit" disabled={formState.isSubmitting}>
          {formState.isSubmitting && <Spinner />}
          {doc ? "Save document" : formState.isSubmitting && chosen.length ? "Adding and uploading…" : "Add document"}
        </Button>
      </FormActions>
    </form>
  );
}

/** Photo/PDF files of one document: take a photo, upload, delete. */
export function DocumentFiles({ doc, onChange, initialFailed = [] }: {
  doc: VehicleDocument; onChange: (d: VehicleDocument) => void; initialFailed?: FailedUpload[];
}) {
  const qc = useQueryClient();
  const [busy, setBusy] = React.useState(false);
  const [err, setErr] = React.useState<unknown>(null);
  const [failed, setFailed] = React.useState<FailedUpload[]>(initialFailed);
  const [leftOut, setLeftOut] = React.useState(false);
  const room = MAX_FILES - doc.files.length;
  // The dialog may still be scrolled to where the Add button was.
  const reveal = React.useCallback((el: HTMLDivElement | null) => el?.scrollIntoView({ block: "nearest" }), []);

  const add = async (files: File[]) => {
    setBusy(true);
    setErr(null);
    setLeftOut(files.length > room);
    const result = await uploadFiles(doc.id, files.slice(0, room));
    setFailed(result.failed);
    setBusy(false);
    qc.invalidateQueries({ queryKey: ["documents"] });
    onChange({ ...doc, files: [...doc.files, ...result.added] });
  };
  const remove = async (id: number) => {
    if (!window.confirm("Delete this file?")) return;
    try {
      await del(`api/document-files/${id}`);
      qc.invalidateQueries({ queryKey: ["documents"] });
      onChange({ ...doc, files: doc.files.filter((f) => f.id !== id) });
    } catch (e) {
      setErr(e);
    }
  };

  return (
    <div className="grid gap-3">
      {failed.length > 0 && (
        <div ref={reveal} role="alert" className="grid gap-2 rounded-md border border-destructive/50 p-3 text-sm">
          <p className="font-medium">
            The document is saved, but {failed.length === 1 ? "a file didn't" : `${failed.length} files didn't`} upload.
          </p>
          <ul className="grid gap-1 text-muted-foreground">
            {failed.map((f, i) => <li key={i} className="break-words">{f.file.name}: {f.reason}</li>)}
          </ul>
          <div className="flex gap-2">
            <Button type="button" size="sm" onClick={() => add(failed.map((f) => f.file))} disabled={busy || room <= 0}>Try again</Button>
            <Button type="button" size="sm" variant="ghost" onClick={() => setFailed([])} disabled={busy}>Dismiss</Button>
          </div>
        </div>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <FilePickers disabled={busy || room <= 0} onPick={add} />
        {busy && <Spinner />}
        <span className="text-xs text-muted-foreground">{doc.files.length}/{MAX_FILES} files, photo or PDF</span>
      </div>
      {leftOut && <p className="text-xs text-muted-foreground" role="status">{tooMany}</p>}
      <ErrorBox error={err} />
      {doc.files.length > 0 && (
        <div className="grid grid-cols-4 gap-2">
          {doc.files.map((f) => (
            <div key={f.id} className="relative overflow-hidden rounded-md border bg-muted">
              <div className="aspect-square">
                {f.has_thumb ? (
                  <img src={apiUrl(`api/document-files/${f.id}/thumb`)} alt={f.original_name ?? "page"} className="size-full object-cover" />
                ) : (
                  <div className="flex size-full flex-col items-center justify-center gap-1 p-1 text-center text-[10px] text-muted-foreground">
                    <FileText className="size-6" /><span className="line-clamp-2 break-all">{f.original_name ?? "PDF"}</span>
                  </div>
                )}
              </div>
              <button type="button" onClick={() => remove(f.id)} className="absolute bottom-1 right-1 rounded bg-black/60 p-1.5 text-white" aria-label="Delete file">
                <Trash2 className="size-4" />
              </button>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
