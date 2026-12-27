import * as React from "react";
import { FileDown } from "lucide-react";
import { fetchFile } from "@/lib/api";
import type { Vehicle } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/dialog";
import { Checkbox } from "@/components/ui/input";
import { ErrorBox, Spinner } from "@/components/ui/misc";

/** "Maintenance history" PDF for a buyer: choose what goes in, then share or save it. */
export function HistoryButton({ v }: { v: Vehicle }) {
  const [open, setOpen] = React.useState(false);
  const [opts, setOpts] = React.useState({ costs: false, vin: false, notes: false });
  const [busy, setBusy] = React.useState(false);
  const [err, setErr] = React.useState<unknown>(null);
  const set = (k: keyof typeof opts) => (e: React.ChangeEvent<HTMLInputElement>) => setOpts({ ...opts, [k]: e.target.checked });

  const make = async () => {
    setBusy(true); setErr(null);
    try {
      const p = new URLSearchParams();
      for (const [k, on] of Object.entries(opts)) if (on) p.set(k, "1");
      const res = await fetchFile(`api/vehicles/${v.id}/history.pdf?${p}`);
      if (!res.ok) throw new Error(`Couldn't make the PDF (${res.status}).`);
      const name = /filename="([^"]+)"/.exec(res.headers.get("Content-Disposition") ?? "")?.[1] ?? "maintenance-history.pdf";
      await shareOrSave(new File([await res.blob()], name, { type: "application/pdf" }));
      setOpen(false);
    } catch (e) {
      setErr(e);
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <Button variant="outline" aria-label="History PDF" className="max-sm:px-3" onClick={() => { setErr(null); setOpen(true); }}><FileDown /> <span><span className="max-sm:hidden">History </span>PDF</span></Button>
      <Dialog open={open} onClose={() => setOpen(false)} title="Maintenance history PDF">
        <div className="grid gap-3">
          <p className="text-sm text-muted-foreground">
            Services and upgrades, ready to hand to a buyer. Names, email, plate, purchase details, receipts and documents are never included.
          </p>
          <Checkbox label="Include costs" checked={opts.costs} onChange={set("costs")} />
          <Checkbox label="Include the VIN" checked={opts.vin} onChange={set("vin")} />
          <Checkbox label="Include notes on each entry (check them for personal details first)" checked={opts.notes} onChange={set("notes")} />
          {err != null && <ErrorBox error={err} />}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setOpen(false)}>Cancel</Button>
            <Button onClick={make} disabled={busy}>{busy ? <Spinner /> : <FileDown />} Create PDF</Button>
          </div>
        </div>
      </Dialog>
    </>
  );
}

// Phones get the share sheet, which works from a Home Screen app where a
// plain download does not. Everything else saves the file.
async function shareOrSave(file: File) {
  if (window.matchMedia("(pointer: coarse)").matches && navigator.canShare?.({ files: [file] })) {
    try {
      await navigator.share({ files: [file], title: file.name });
      return;
    } catch (e) {
      if (e instanceof DOMException && e.name === "AbortError") return; // closed by the user
    }
  }
  const url = URL.createObjectURL(file);
  const a = document.createElement("a");
  a.href = url;
  a.download = file.name;
  document.body.append(a);
  a.click();
  a.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 60_000);
}
