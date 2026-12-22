// Documents saved for offline use (opt-in, per document, per device).
//
// Security model: saved files sit in this browser's Cache Storage so they can
// be shown with no signal (e.g. an insurance card at a traffic stop), without
// signing in. Anyone holding the unlocked device can see them; the device
// lock is the protection. To keep that exposure small, the cache is:
//   - opt-in per document, off by default;
//   - tagged with the user it belongs to, and wiped when another user signs in;
//   - wiped on sign-out (the server also sends Clear-Site-Data), when the
//     server reports the session invalid (401), and when a saved document is
//     deleted or no longer accessible.
// Files are served with Cache-Control: no-store, so the normal HTTP cache
// never holds them; this cache is the only copy.

import { apiUrl, fetchFile } from "./api";
import type { VehicleDocument } from "./types";

const CACHE = "vet-docs-v1";
const INDEX_PATH = "__offline-docs/index.json";
const CHANGED = "vet:offline-docs-changed";

export interface SavedDoc {
  doc: VehicleDocument;
  savedAt: number;
}

interface Index {
  owner: number;
  docs: Record<string, SavedDoc>;
}

/** Cache Storage exists only in secure contexts (HTTPS or localhost). */
export function offlineSupported(): boolean {
  return typeof window !== "undefined" && "caches" in window && window.isSecureContext;
}

const indexUrl = () => apiUrl(INDEX_PATH);
export const fileUrl = (fileId: number) => apiUrl(`api/document-files/${fileId}/file`);

async function readIndex(): Promise<Index | null> {
  if (!offlineSupported()) return null;
  try {
    const c = await caches.open(CACHE);
    const res = await c.match(indexUrl());
    if (!res) return null;
    const idx = (await res.json()) as Index;
    return typeof idx?.owner === "number" && idx.docs ? idx : null;
  } catch {
    return null;
  }
}

async function writeIndex(c: Cache, idx: Index) {
  await c.put(indexUrl(), new Response(JSON.stringify(idx), { headers: { "Content-Type": "application/json" } }));
}

function changed() {
  window.dispatchEvent(new CustomEvent(CHANGED));
}

/** Delete every saved document from this device. */
export async function wipeOfflineDocs(): Promise<void> {
  if (!offlineSupported()) return;
  try {
    await caches.delete(CACHE);
  } catch {
    // Never let a storage error block sign-out; Clear-Site-Data on the
    // logout response is the second line.
  } finally {
    changed();
  }
}

/** Wipe the cache if it belongs to a different user than the one signed in. */
export async function ensureOwner(userId: number): Promise<void> {
  const idx = await readIndex();
  if (idx && idx.owner !== userId) await wipeOfflineDocs();
}

/** All documents saved on this device, for the signed-out offline screen. */
export async function listSaved(): Promise<SavedDoc[]> {
  const idx = await readIndex();
  if (!idx) return [];
  return Object.values(idx.docs).sort((a, b) =>
    a.doc.vehicle_name.localeCompare(b.doc.vehicle_name) || a.doc.doc_type.localeCompare(b.doc.doc_type));
}

/** IDs of documents saved on this device. */
export async function savedIds(): Promise<Set<number>> {
  const idx = await readIndex();
  return new Set(idx ? Object.keys(idx.docs).map(Number) : []);
}

/** A saved file's bytes, or null if it isn't on this device. */
export async function savedFile(fileId: number): Promise<Blob | null> {
  if (!offlineSupported()) return null;
  const c = await caches.open(CACHE);
  const res = await c.match(fileUrl(fileId));
  return res ? res.blob() : null;
}

/** Download a document's files and save them, with its details, on this device. */
export async function saveDoc(doc: VehicleDocument, userId: number): Promise<void> {
  if (!offlineSupported()) throw new Error("Saving for offline use needs HTTPS.");
  await ensureOwner(userId);
  const c = await caches.open(CACHE);
  const idx: Index = (await readIndex()) ?? { owner: userId, docs: {} };
  for (const f of doc.files) {
    const res = await fetchFile(`api/document-files/${f.id}/file`);
    if (!res.ok) {
      throw new Error(`Couldn't download ${f.original_name ?? "a file"} (${res.status}).`);
    }
    const blob = await res.blob();
    await c.put(fileUrl(f.id), new Response(blob, { headers: { "Content-Type": f.mime_type } }));
  }
  // Drop files that the previous saved copy had but this one doesn't.
  const prev = idx.docs[String(doc.id)];
  if (prev) {
    const keep = new Set(doc.files.map((f) => f.id));
    for (const f of prev.doc.files) if (!keep.has(f.id)) await c.delete(fileUrl(f.id));
  }
  idx.docs[String(doc.id)] = { doc, savedAt: Date.now() };
  await writeIndex(c, idx);
  changed();
}

/** Remove one document (and its files) from this device. */
export async function removeDoc(id: number): Promise<void> {
  const idx = await readIndex();
  const entry = idx?.docs[String(id)];
  if (!idx || !entry) return;
  const c = await caches.open(CACHE);
  for (const f of entry.doc.files) await c.delete(fileUrl(f.id));
  delete idx.docs[String(id)];
  if (Object.keys(idx.docs).length === 0) await caches.delete(CACHE);
  else await writeIndex(c, idx);
  changed();
}

/**
 * Bring saved copies in line with the server's current list (all documents
 * the user can see): re-download changed ones, drop deleted or revoked ones.
 */
export async function syncSaved(current: VehicleDocument[], userId: number): Promise<void> {
  await ensureOwner(userId);
  const idx = await readIndex();
  if (!idx) return;
  const byId = new Map(current.map((d) => [d.id, d]));
  for (const [id, entry] of Object.entries(idx.docs)) {
    const now = byId.get(Number(id));
    if (!now) {
      await removeDoc(Number(id));
      continue;
    }
    const filesChanged = now.files.map((f) => f.sha256).join() !== entry.doc.files.map((f) => f.sha256).join();
    if (now.updated_at !== entry.doc.updated_at || filesChanged || now.status !== entry.doc.status) {
      try {
        await saveDoc(now, userId);
      } catch {
        /* keep the old copy; try again next time */
      }
    }
  }
}

/** Subscribe to changes of the saved set (any tab of this page). */
export function onSavedChange(fn: () => void): () => void {
  window.addEventListener(CHANGED, fn);
  return () => window.removeEventListener(CHANGED, fn);
}
