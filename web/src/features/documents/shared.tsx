import * as React from "react";
import { AlertTriangle, BadgeCheck, ClipboardCheck, FileText, Leaf, ScrollText, ShieldCheck, Wrench } from "lucide-react";
import { civilDate } from "@/lib/format";
import type { DocumentType, ReminderStatus, VehicleDocument } from "@/lib/types";
import { Badge } from "@/components/ui/misc";

export const DOC_TYPES: { value: DocumentType; label: string }[] = [
  { value: "registration", label: "Registration" },
  { value: "insurance", label: "Insurance card" },
  { value: "inspection", label: "Inspection" },
  { value: "emissions", label: "Emissions test" },
  { value: "title", label: "Title" },
  { value: "warranty", label: "Warranty" },
  { value: "other", label: "Other" },
];

const typeLabel = Object.fromEntries(DOC_TYPES.map((t) => [t.value, t.label])) as Record<DocumentType, string>;

const icons: Record<DocumentType, React.ComponentType<{ className?: string }>> = {
  registration: BadgeCheck,
  insurance: ShieldCheck,
  inspection: ClipboardCheck,
  emissions: Leaf,
  title: ScrollText,
  warranty: Wrench,
  other: FileText,
};

export function DocIcon({ type, className }: { type: DocumentType; className?: string }) {
  const I = icons[type] ?? FileText;
  return <I className={className} />;
}

/** "Insurance card" or "Other: Lease agreement" style title. */
export function docTitle(d: Pick<VehicleDocument, "doc_type" | "label">): string {
  if (d.doc_type === "other" && d.label) return d.label;
  return d.label ? `${typeLabel[d.doc_type]} · ${d.label}` : typeLabel[d.doc_type];
}

/**
 * Expiry status computed on this device from the date alone, so a copy
 * saved days ago still shows the right state offline. Mirrors the server:
 * valid through the expiry date, "due" on it, expired the day after.
 */
export function localExpiry(d: Pick<VehicleDocument, "expires_on" | "remind_days">, leadDays = 14): { status: ReminderStatus; days: number | null } {
  if (!d.expires_on) return { status: "ok", days: null };
  const [y, m, day] = d.expires_on.split("-").map(Number);
  const now = new Date();
  const today = Date.UTC(now.getFullYear(), now.getMonth(), now.getDate());
  const days = Math.round((Date.UTC(y, m - 1, day) - today) / 86_400_000);
  const lead = d.remind_days ?? leadDays;
  const status: ReminderStatus = days < 0 ? "overdue" : days === 0 ? "due" : days <= lead ? "upcoming" : "ok";
  return { status, days };
}

export function ExpiryBadge({ status, days, expires }: { status: ReminderStatus; days: number | null; expires: string | null }) {
  if (!expires) return <Badge variant="secondary">No expiry</Badge>;
  const map = {
    ok: { v: "success", t: `Valid to ${civilDate(expires)}` },
    upcoming: { v: "warning", t: `Expires in ${days} day${days === 1 ? "" : "s"}` },
    due: { v: "destructive", t: "Expires today" },
    overdue: { v: "destructive", t: `Expired ${civilDate(expires)}` },
  } as const;
  const m = map[status];
  return <Badge variant={m.v}>{status !== "ok" && <AlertTriangle className="mr-1 size-3" />}{m.t}</Badge>;
}

/** Label/value pairs shown on a document card and in the offline viewer. */
export function DocFacts({ d }: { d: VehicleDocument }) {
  const rows: [string, React.ReactNode][] = [];
  if (d.number) rows.push(["Number", <span className="font-mono break-all">{d.number}</span>]);
  if (d.issuer) rows.push(["Issued by", d.issuer]);
  if (d.issued_on) rows.push(["Issued", civilDate(d.issued_on)]);
  if (d.expires_on) rows.push(["Expires", civilDate(d.expires_on)]);
  if (rows.length === 0 && !d.notes) return null;
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-sm">
      {rows.map(([k, v]) => (
        <React.Fragment key={k}>
          <dt className="text-muted-foreground">{k}</dt>
          <dd className="min-w-0">{v}</dd>
        </React.Fragment>
      ))}
      {d.notes && (
        <>
          <dt className="text-muted-foreground">Notes</dt>
          <dd className="min-w-0 whitespace-pre-wrap">{d.notes}</dd>
        </>
      )}
    </dl>
  );
}

/** Shows one file: an image inline, a PDF as an open/download link. */
export function FileView({ src, mime, name }: { src: string; mime: string; name: string | null }) {
  if (mime === "application/pdf") {
    return (
      <a href={src} target="_blank" rel="noopener noreferrer" download={name ?? "document.pdf"}
        className="flex items-center gap-3 rounded-md border p-4 text-sm font-medium hover:bg-accent">
        <FileText className="size-8 shrink-0 text-muted-foreground" />
        <span className="min-w-0 break-all">{name ?? "PDF document"}<span className="block text-xs font-normal text-muted-foreground">Open PDF</span></span>
      </a>
    );
  }
  return <img src={src} alt={name ?? "Document image"} className="mx-auto max-h-[70dvh] w-auto rounded-md border bg-muted object-contain" />;
}
