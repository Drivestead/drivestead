import { APP_NAME } from "@/lib/brand";
import * as React from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { FileUp, FolderOpen, Undo2 } from "lucide-react";
import { del, get, upload } from "@/lib/api";
import { dataKeys, useVehicles } from "@/lib/queries";
import { civilDate, dateTime, moneyAmount, num, vehicleTitle } from "@/lib/format";
import { useUser } from "@/features/auth/auth";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { useConfirm } from "@/components/ui/dialog";
import { Checkbox, Select } from "@/components/ui/input";
import { Badge, ErrorBox, Field, Notice, Spinner } from "@/components/ui/misc";

// Import from Fuelly or LubeLogger: choose a file, preview (nothing is
// saved), adjust formats if needed, then import. Each import can be undone.

type Source = "fuelly" | "lubelogger";

interface Options {
  date_order: "auto" | "mdy" | "dmy";
  decimal: "auto" | "dot" | "comma";
  volume_unit: "auto" | "gal_us" | "gal_uk" | "l";
  distance_unit: "auto" | "mi" | "km";
  mark_gap: boolean;
  performed_by: "shop" | "diy";
}

const defaultOptions: Options = {
  date_order: "auto", decimal: "auto", volume_unit: "auto", distance_unit: "auto", mark_gap: true, performed_by: "shop",
};

interface PreviewRow {
  file: string;
  line: number;
  kind: string;
  vehicle_id: number;
  date: string;
  odometer: number | null;
  summary: string;
  amount: number;
  status: "new" | "duplicate" | "error" | "skipped";
  message?: string;
}

interface Preview {
  detected: { source: Source; date_order: string; date_ambiguous: boolean; decimal: string; volume_unit: string; distance_unit: string };
  files: { name: string; kind: string; rows: number; columns: { header: string; field: string }[]; unmapped: string[] | null; note?: string; choosable: boolean }[];
  vehicles: string[] | null;
  warnings: string[] | null;
  counts: { fuel: number; service: number; upgrades: number; duplicates: number; skipped: number; errors: number };
  rows: PreviewRow[];
  rows_truncated: boolean;
}

interface ImportBatch {
  id: number;
  source: string;
  file_name: string;
  fuel: number;
  service: number;
  upgrades: number;
  skipped: number;
  errors: number;
  remaining: number;
  created_at: number;
  undone_at: number | null;
}

const sourceLabel: Record<string, string> = { fuelly: "Fuelly", lubelogger: "LubeLogger" };
const kindLabel: Record<string, string> = {
  fuel: "Fill-ups", service: "Service records", repair: "Repairs (as service records)", upgrade: "Upgrades", unsupported: "Not imported",
  unknown: "Choose a record type", skip: "Not imported",
};
const kindChoices = [
  ["service", "Service records"], ["repair", "Repairs"], ["upgrade", "Upgrades"], ["skip", "Don't import"],
] as const;
const statusVariant = { new: "success", duplicate: "secondary", error: "destructive", skipped: "outline" } as const;

export function ImportCard() {
  const user = useUser();
  const vehicles = useVehicles();
  const qc = useQueryClient();
  const confirm = useConfirm();
  const history = useQuery({ queryKey: ["imports"], queryFn: () => get<{ imports: ImportBatch[] }>("api/imports") });

  const [source, setSource] = React.useState<Source>("fuelly");
  const [file, setFile] = React.useState<File | null>(null);
  const [vehicleId, setVehicleId] = React.useState<number>(0);
  const [opts, setOpts] = React.useState<Options>(defaultOptions);
  const [vehicleMap, setVehicleMap] = React.useState<Record<string, number>>({});
  const [fileKinds, setFileKinds] = React.useState<Record<string, string>>({});
  const [preview, setPreview] = React.useState<Preview | null>(null);
  const [busy, setBusy] = React.useState<"" | "preview" | "commit">("");
  const [err, setErr] = React.useState<unknown>(null);
  const [done, setDone] = React.useState<string>("");
  const fileInput = React.useRef<HTMLInputElement>(null);

  const active = React.useMemo(() => (vehicles.data ?? []).filter((v) => !v.archived), [vehicles.data]);
  React.useEffect(() => {
    if (!vehicleId && active.length > 0) setVehicleId(active[0].id);
  }, [active, vehicleId]);

  const set = <K extends keyof Options>(k: K, v: Options[K]) => { setOpts((o) => ({ ...o, [k]: v })); setPreview(null); };

  const form = (kinds = fileKinds) => {
    const fd = new FormData();
    const mapped = Object.keys(vehicleMap).length ? { vehicle_map: vehicleMap } : {};
    fd.append("options", JSON.stringify({ source, vehicle_id: vehicleId, ...opts, ...mapped, file_kinds: kinds }));
    fd.append("file", file as File);
    return fd;
  };

  const runPreview = async (kinds = fileKinds) => {
    if (!file) return;
    setErr(null); setDone(""); setBusy("preview");
    try {
      const p = await upload<Preview>("api/import/preview", form(kinds));
      setPreview(p);
    } catch (e) { setErr(e); setPreview(null); } finally { setBusy(""); }
  };

  const commit = async () => {
    setErr(null); setBusy("commit");
    try {
      const r = await upload<{ counts: Preview["counts"] }>("api/import/commit", form());
      const c = r.counts;
      setDone(`Imported ${c.fuel} fill-ups, ${c.service} service records and ${c.upgrades} upgrades.` +
        (c.duplicates ? ` Skipped ${c.duplicates} already in ${APP_NAME}.` : ""));
      setPreview(null); setFile(null); setVehicleMap({}); setFileKinds({});
      if (fileInput.current) fileInput.current.value = "";
      for (const k of [...dataKeys, "imports", "service-types"]) qc.invalidateQueries({ queryKey: [k] });
    } catch (e) { setErr(e); } finally { setBusy(""); }
  };

  const undo = async (b: ImportBatch) => {
    if (!confirm(`Undo the import of ${b.file_name}? This deletes the ${b.remaining} record(s) it added that still exist, including any edits made to them since and files attached to them. Service types left unused are removed too.`)) return;
    setErr(null);
    try {
      await del(`api/imports/${b.id}`);
      for (const k of [...dataKeys, "imports", "service-types"]) qc.invalidateQueries({ queryKey: [k] });
    } catch (e) { setErr(e); }
  };

  const total = preview ? preview.counts.fuel + preview.counts.service + preview.counts.upgrades : 0;
  const fileVehicles = preview?.vehicles ?? [];
  const needsKind = preview?.files.some((f) => f.kind === "unknown") ?? false;
  const hasService = preview?.files.some((f) => f.kind === "service" || f.kind === "repair");
  const chooseKind = (name: string, kind: string) => {
    const next = { ...fileKinds, [name]: kind };
    setFileKinds(next);
    runPreview(next);
  };

  return (
    <Card>
      <CardHeader><CardTitle>Import from another app</CardTitle></CardHeader>
      <CardContent className="grid gap-4 text-sm">
        <p className="text-muted-foreground">
          Bring in history from <strong>Fuelly</strong> (fuel-up CSV export) or <strong>LubeLogger</strong> (the CSV export of each tab:
          Fuel, Service, Repairs, Upgrades; several CSVs can go in one zip). You see a preview first, and nothing is saved until you
          confirm. Rows already in {APP_NAME} are skipped, so importing the same file twice is safe.
        </p>
        <ErrorBox error={err} />
        {done && <Notice className="border-success/40 bg-success/10" ><span role="status">{done}</span></Notice>}

        <div className="grid gap-3 sm:grid-cols-3">
          <Field label="From" htmlFor="imp-source">
            <Select id="imp-source" value={source} onChange={(e) => { setSource(e.target.value as Source); setPreview(null); }}>
              <option value="fuelly">Fuelly</option>
              <option value="lubelogger">LubeLogger</option>
            </Select>
          </Field>
          <Field label="Into vehicle" htmlFor="imp-vehicle">
            <Select id="imp-vehicle" value={vehicleId} onChange={(e) => { setVehicleId(Number(e.target.value)); setPreview(null); }}>
              {active.length === 0 && <option value={0}>Add a vehicle first</option>}
              {active.map((v) => <option key={v.id} value={v.id}>{vehicleTitle(v)}</option>)}
            </Select>
          </Field>
          <div className="min-w-0 [&_*]:min-w-0">
          <Field label="File" htmlFor="imp-file" hint="CSV or zip, up to 20 MB">
            <div className="flex items-center gap-2">
              <Button type="button" variant="outline" className="shrink-0" onClick={() => fileInput.current?.click()} aria-describedby="imp-file-name">
                <FolderOpen /> Browse
              </Button>
              <span id="imp-file-name" className="min-w-0 truncate text-muted-foreground">{file?.name ?? "No file chosen"}</span>
              <input id="imp-file" ref={fileInput} type="file" className="sr-only" tabIndex={-1}
                accept=".csv,.zip,text/csv,application/zip"
                onChange={(e) => { setFile(e.target.files?.[0] ?? null); setFileKinds({}); setPreview(null); setDone(""); }} />
            </div>
          </Field>
          </div>
        </div>

        <details className="rounded-md border p-3">
          <summary className="cursor-pointer font-medium">Formats and options</summary>
          <div className="mt-3 grid gap-3 sm:grid-cols-3">
            <Field label="Dates like 03/04/2024" htmlFor="imp-date">
              <Select id="imp-date" value={opts.date_order} onChange={(e) => set("date_order", e.target.value as Options["date_order"])}>
                <option value="auto">Detect</option>
                <option value="mdy">Month/day/year</option>
                <option value="dmy">Day/month/year</option>
              </Select>
            </Field>
            <Field label="Decimal separator" htmlFor="imp-dec">
              <Select id="imp-dec" value={opts.decimal} onChange={(e) => set("decimal", e.target.value as Options["decimal"])}>
                <option value="auto">Detect</option>
                <option value="dot">Dot (1,234.56)</option>
                <option value="comma">Comma (1.234,56)</option>
              </Select>
            </Field>
            <Field label="Fuel volume in the file" htmlFor="imp-vol">
              <Select id="imp-vol" value={opts.volume_unit} onChange={(e) => set("volume_unit", e.target.value as Options["volume_unit"])}>
                <option value="auto">Detect (else {user.volume_unit === "l" ? "liters" : "US gallons"})</option>
                <option value="gal_us">US gallons</option>
                <option value="gal_uk">UK (imperial) gallons</option>
                <option value="l">Liters</option>
              </Select>
            </Field>
            <Field label="Distances in the file" htmlFor="imp-dist">
              <Select id="imp-dist" value={opts.distance_unit} onChange={(e) => set("distance_unit", e.target.value as Options["distance_unit"])}>
                <option value="auto">Detect (else the vehicle's unit)</option>
                <option value="mi">Miles</option>
                <option value="km">Kilometers</option>
              </Select>
            </Field>
            {source === "lubelogger" && (
              <>
                <Field label="Service records were done by" htmlFor="imp-by">
                  <Select id="imp-by" value={opts.performed_by} onChange={(e) => set("performed_by", e.target.value as Options["performed_by"])}>
                    <option value="shop">A shop</option>
                    <option value="diy">Me (DIY)</option>
                  </Select>
                </Field>
              </>
            )}
          </div>
          <div className="mt-3">
            <Checkbox label={`Treat the join with fill-ups already in ${APP_NAME} as a gap (no MPG computed across it)`}
              checked={opts.mark_gap} onChange={(e) => set("mark_gap", e.target.checked)} />
          </div>
        </details>

        <div className="flex flex-wrap items-center gap-2">
          <Button variant={preview ? "outline" : "default"} onClick={() => runPreview()} disabled={!file || !vehicleId || busy !== ""}>
            {busy === "preview" ? <Spinner className="size-4" /> : <FileUp />} Preview
          </Button>
          {preview && !needsKind && (
            <Button variant="default" onClick={commit} disabled={total === 0 || busy !== ""}>
              {busy === "commit" && <Spinner className="size-4" />} Import {num(total)} record{total === 1 ? "" : "s"}
            </Button>
          )}
        </div>

        {preview && (
          <div className="grid gap-3" aria-live="polite">
            {needsKind && (
              <Notice className="border-warning/50 bg-warning/10">
                <strong>One more step:</strong> choose what each file holds below. LubeLogger's service, repair and upgrade
                exports look the same, so {APP_NAME} can't tell them apart.
              </Notice>
            )}
            {!needsKind && <div className="flex flex-wrap gap-2">
              {(preview.counts.fuel > 0 || total === 0) && <Badge variant="success">{preview.counts.fuel} new fill-ups</Badge>}
              {preview.counts.service > 0 && <Badge variant="success">{preview.counts.service} new service records</Badge>}
              {preview.counts.upgrades > 0 && <Badge variant="success">{preview.counts.upgrades} new upgrades</Badge>}
              <Badge variant="secondary">{preview.counts.duplicates} already in {APP_NAME}</Badge>
              {preview.counts.skipped > 0 && <Badge variant="outline">{preview.counts.skipped} skipped</Badge>}
              {preview.counts.errors > 0 && <Badge variant="destructive">{preview.counts.errors} can't be read</Badge>}
            </div>}
            {!needsKind && <p className="text-xs text-muted-foreground">
              Read as {sourceLabel[preview.detected.source]} · dates {preview.detected.date_order === "dmy" ? "day/month" : "month/day"}
              {" · "}decimal {preview.detected.decimal === "comma" ? "comma" : "dot"} · volume {
                ({ gal_us: "US gallons", gal_uk: "UK gallons", l: "liters" } as Record<string, string>)[preview.detected.volume_unit] ?? preview.detected.volume_unit
              } · distance {({ mi: "miles", km: "km" } as Record<string, string>)[preview.detected.distance_unit] ?? "the vehicle's unit"}. Change these under Formats and options.
            </p>}
            {(preview.warnings ?? []).map((w) => <Notice key={w} className="border-warning/50 bg-warning/10">{w}</Notice>)}

            <ul className="grid gap-1">
              {preview.files.map((f) => (
                <li key={f.name} className="rounded-md border p-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium break-all">{f.name}</span>
                    <Badge variant={f.kind === "unsupported" ? "outline" : "default"}>{kindLabel[f.kind] ?? f.kind}</Badge>
                    <span className="text-muted-foreground">{f.rows} rows</span>
                  </div>
                  {f.kind === "unknown" && (
                    <div role="group" aria-label={`Import ${f.name} as`} className="mt-2 flex flex-wrap items-center gap-2">
                      <span className="font-medium">What is in this file?</span>
                      {kindChoices.map(([kind, label]) => (
                        <Button key={kind} type="button" size="sm" variant={kind === "skip" ? "outline" : "default"}
                          disabled={busy !== ""} onClick={() => chooseKind(f.name, kind)}>
                          {label}
                        </Button>
                      ))}
                    </div>
                  )}
                  {f.choosable && f.kind !== "unknown" && (
                    <label className="mt-2 flex flex-wrap items-center gap-2">
                      <span className="font-medium">Import as</span>
                      <Select className="w-auto" aria-label={`Import ${f.name} as`} disabled={busy !== ""}
                        value={f.kind} onChange={(e) => chooseKind(f.name, e.target.value)}>
                        {kindChoices.map(([kind, label]) => <option key={kind} value={kind}>{label}</option>)}
                      </Select>
                    </label>
                  )}
                  {f.note && f.kind !== "unknown" && <p className="mt-1 text-xs text-muted-foreground">{f.note}</p>}
                  {f.kind !== "unsupported" && f.kind !== "skip" && (
                    <p className="mt-1 text-xs text-muted-foreground">
                      Columns used: {f.columns.map((c) => `${c.header} → ${c.field.replace(/_/g, " ")}`).join(", ")}
                      {f.unmapped && f.unmapped.length > 0 && <> · ignored: {f.unmapped.join(", ")}</>}
                    </p>
                  )}
                </li>
              ))}
            </ul>

            {fileVehicles.length > 1 && (
              <div className="grid gap-2 rounded-md border p-3">
                <p className="font-medium">This file has more than one vehicle. Choose where each one goes.</p>
                {fileVehicles.map((name) => (
                  <Field key={name} label={name} htmlFor={`imp-map-${name}`}>
                    <Select id={`imp-map-${name}`} value={vehicleMap[name] ?? vehicleId}
                      onChange={(e) => { setVehicleMap((m) => ({ ...m, [name]: Number(e.target.value) })); setPreview(null); }}>
                      {active.map((v) => <option key={v.id} value={v.id}>{vehicleTitle(v)}</option>)}
                      <option value={0}>Don't import</option>
                    </Select>
                  </Field>
                ))}
                <p className="text-xs text-muted-foreground">Changing these clears the preview; preview again before importing.</p>
              </div>
            )}

            {hasService && <p className="text-xs text-muted-foreground">Service and repair descriptions become service types; long descriptions are shortened and kept in full in the notes.</p>}

            {preview.rows.length > 0 && <div className="max-h-96 overflow-auto rounded-md border">
              <table className="w-full text-left text-xs">
                <thead className="sticky top-0 bg-muted">
                  <tr>
                    <th className="p-2">Line</th><th className="p-2">Status</th><th className="p-2">Date</th>
                    <th className="p-2">Odometer</th><th className="p-2">What</th><th className="p-2 text-right">Cost</th>
                  </tr>
                </thead>
                <tbody>
                  {preview.rows.map((r) => (
                    <tr key={`${r.file}:${r.line}:${r.kind}`} className="border-t align-top">
                      <td className="p-2 text-muted-foreground" title={r.file}>{r.line}</td>
                      <td className="p-2"><Badge variant={statusVariant[r.status]}>{r.status}</Badge></td>
                      <td className="p-2 whitespace-nowrap">{r.date ? civilDate(r.date) : ""}</td>
                      <td className="p-2">{r.odometer != null ? num(r.odometer) : ""}</td>
                      <td className="p-2">
                        {r.summary}
                        {r.message && <div className={r.status === "error" ? "text-destructive" : "text-muted-foreground"}>{r.message}</div>}
                      </td>
                      <td className="p-2 text-right">{r.status === "error" ? "" : moneyAmount(r.amount, user.currency)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>}
            {preview.rows_truncated && <p className="text-xs text-muted-foreground">Showing the first rows only (problems first).</p>}
          </div>
        )}

        {(history.data?.imports.length ?? 0) > 0 && (
          <div className="grid gap-2">
            <h3 className="font-medium">Past imports</h3>
            <ul className="divide-y rounded-md border">
              {history.data!.imports.map((b) => (
                <li key={b.id} className="flex flex-wrap items-center justify-between gap-2 p-2">
                  <div>
                    <div className="font-medium break-all">{b.file_name} <span className="font-normal text-muted-foreground">from {sourceLabel[b.source] ?? b.source}</span></div>
                    <div className="text-xs text-muted-foreground">
                      {dateTime(b.created_at)} · {b.fuel} fill-ups, {b.service} service, {b.upgrades} upgrades
                      {b.skipped > 0 && `, ${b.skipped} skipped`}
                      {b.undone_at ? ` · undone ${dateTime(b.undone_at)}` : b.remaining < b.fuel + b.service + b.upgrades ? ` · ${b.remaining} still present` : ""}
                    </div>
                  </div>
                  {!b.undone_at && (
                    <Button variant="outline" size="sm" onClick={() => undo(b)} disabled={b.remaining === 0}><Undo2 /> Undo</Button>
                  )}
                </li>
              ))}
            </ul>
          </div>
        )}
      </CardContent>
    </Card>
  );
}
