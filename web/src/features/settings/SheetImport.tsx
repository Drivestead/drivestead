import { APP_NAME } from "@/lib/brand";
import { useQuery } from "@tanstack/react-query";
import { get } from "@/lib/api";
import { Select } from "@/components/ui/input";
import { Badge, Field, Notice } from "@/components/ui/misc";

// The parts of the import screen for Drivestead's template, its exports and
// any other CSV. The column definitions come from the server, which reads
// files with the same ones.

export interface SheetColumn { name: string; label: string; required: boolean; help: string; example: string }
export interface Sheet { kind: string; file: string; title: string; about: string; fields: SheetColumn[] }
export interface SheetFile {
  name: string;
  kind: string;
  rows: number;
  headers: string[];
  columns: Record<string, string>;
  missing: string[];
}

export function useSheets() {
  return useQuery({ queryKey: ["import-schema"], queryFn: () => get<{ sheets: Sheet[] }>("api/import/schema"), staleTime: Infinity });
}

export function ColumnGuide({ sheets }: { sheets: Sheet[] }) {
  return (
    <details className="rounded-md border p-3">
      <summary className="cursor-pointer font-medium">Column guide</summary>
      <p className="mt-2 text-muted-foreground">
        One file per kind of record. Keep the header row, and use only the files you need. Rows starting with EXAMPLE are ignored.
      </p>
      <div className="mt-2 grid gap-2">
        {sheets.map((s) => (
          <details key={s.kind} className="rounded-md border p-2">
            <summary className="cursor-pointer font-medium">{s.title} <span className="font-normal text-muted-foreground">({s.file})</span></summary>
            <p className="mt-2 text-muted-foreground">{s.about}</p>
            <dl className="mt-2 grid gap-2 text-xs">
              {s.fields.map((f) => (
                <div key={f.name}>
                  <dt className="font-medium">
                    <code>{f.name}</code>{f.required && <span className="text-destructive"> required</span>}
                  </dt>
                  <dd className="text-muted-foreground">
                    {f.help}{f.example && !f.example.startsWith("EXAMPLE") && <> Example: <code>{f.example}</code></>}
                  </dd>
                </div>
              ))}
            </dl>
          </details>
        ))}
      </div>
    </details>
  );
}

// SheetFiles shows how each file was understood and lets the user say what it
// holds and, for other CSVs, which column is which.
export function SheetFiles({ files, sheets, matchColumns, disabled, onKind, onColumn }: {
  files: SheetFile[];
  sheets: Sheet[];
  matchColumns: boolean;
  disabled: boolean;
  onKind: (file: string, kind: string) => void;
  onColumn: (file: SheetFile, field: string, header: string) => void;
}) {
  return (
    <ul className="grid gap-2">
      {files.map((f) => {
        const sheet = sheets.find((s) => s.kind === f.kind);
        const used = new Set(Object.values(f.columns));
        const ignored = f.headers.filter((h) => !used.has(h));
        const open = matchColumns || f.missing.length > 0;
        return (
          <li key={f.name} className="grid gap-2 rounded-md border p-3">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium break-all">{f.name}</span>
              <span className="text-muted-foreground">{f.rows} {f.rows === 1 ? "row" : "rows"}</span>
            </div>
            <label className="flex flex-wrap items-center gap-2">
              <span className="font-medium">What is in this file?</span>
              <Select className="w-auto" aria-label={`What is in ${f.name}`} disabled={disabled}
                value={f.kind === "unknown" ? "" : f.kind} onChange={(e) => onKind(f.name, e.target.value)}>
                <option value="" disabled>Choose…</option>
                {sheets.map((s) => <option key={s.kind} value={s.kind}>{s.title}</option>)}
                <option value="skip">Don't import</option>
              </Select>
            </label>
            {sheet && f.missing.length > 0 && (
              <Notice className="border-warning/50 bg-warning/10">
                Choose a column for {f.missing.map((m) => sheet.fields.find((c) => c.name === m)?.label ?? m).join(", ")}.
              </Notice>
            )}
            {sheet && open && (
              <details open={f.missing.length > 0 || undefined}>
                <summary className="cursor-pointer font-medium">Columns ({Object.keys(f.columns).length} matched)</summary>
                <div className="mt-2 grid gap-2 sm:grid-cols-3">
                  {sheet.fields.map((c) => (
                    <Field key={c.name} label={c.required ? `${c.label} (required)` : c.label} htmlFor={`col-${f.name}-${c.name}`}>
                      <Select id={`col-${f.name}-${c.name}`} disabled={disabled} value={f.columns[c.name] ?? ""}
                        onChange={(e) => onColumn(f, c.name, e.target.value)}>
                        <option value="">Not in this file</option>
                        {f.headers.filter(Boolean).map((h, i) => <option key={i} value={h}>{h}</option>)}
                      </Select>
                    </Field>
                  ))}
                </div>
              </details>
            )}
            {sheet && ignored.length > 0 && <p className="text-xs text-muted-foreground">Not imported by {APP_NAME}: {ignored.join(", ")}</p>}
          </li>
        );
      })}
    </ul>
  );
}

export function SheetBadges({ counts }: { counts: Record<string, number> }) {
  const labels: [string, string, string][] = [["vehicles", "vehicle", "vehicles"], ["fuel", "fill-up", "fill-ups"],
    ["service", "service record", "service records"], ["upgrades", "upgrade", "upgrades"], ["expenses", "expense", "expenses"],
    ["reminders", "scheduled service", "scheduled services"], ["warranties", "warranty", "warranties"]];
  return (
    <div className="flex flex-wrap gap-2">
      {labels.filter(([k]) => counts[k] > 0).map(([k, one, many]) =>
        <Badge key={k} variant="success">{counts[k]} new {counts[k] === 1 ? one : many}</Badge>)}
      <Badge variant="secondary">{counts.duplicates} already in {APP_NAME}</Badge>
      {counts.skipped > 0 && <Badge variant="outline">{counts.skipped} skipped</Badge>}
      {counts.errors > 0 && <Badge variant="destructive">{counts.errors} can't be imported</Badge>}
    </div>
  );
}
