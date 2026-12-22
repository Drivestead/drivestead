// Client-side photo shrinking before upload.
//
// Phone cameras produce 3-8 MB JPEGs; the server keeps at most a 2560 px long
// edge anyway (internal/media StoreMaxDim), so sending the full image over a
// weak cellular connection at the pump only costs time. This is purely an
// optimisation: the server still sniffs, size-checks, decodes, re-encodes and
// strips metadata from whatever arrives, and any failure here falls back to
// uploading the original file.

/** Matches the server's stored long edge. */
export const MAX_EDGE = 2560;
/** Files at or below this size are sent as they are. */
export const SHRINK_ABOVE_BYTES = 1_500_000;

const SHRINKABLE = new Set(["image/jpeg", "image/webp"]);

/** Target size for an image of w×h so the long edge is at most max. */
export function fitWithin(w: number, h: number, max = MAX_EDGE): { width: number; height: number } {
  const long = Math.max(w, h);
  if (long <= max || long <= 0) return { width: w, height: h };
  const k = max / long;
  return { width: Math.max(1, Math.round(w * k)), height: Math.max(1, Math.round(h * k)) };
}

/** Returns a smaller JPEG for large camera photos, or the original file. */
export async function shrinkPhoto(file: File): Promise<File> {
  if (!SHRINKABLE.has(file.type) || file.size <= SHRINK_ABOVE_BYTES || typeof createImageBitmap !== "function") {
    return file;
  }
  try {
    const bmp = await createImageBitmap(file, { imageOrientation: "from-image" });
    const { width, height } = fitWithin(bmp.width, bmp.height);
    const canvas = document.createElement("canvas");
    canvas.width = width;
    canvas.height = height;
    const ctx = canvas.getContext("2d");
    if (!ctx) return file;
    ctx.drawImage(bmp, 0, 0, width, height);
    bmp.close();
    const blob = await new Promise<Blob | null>((res) => canvas.toBlob(res, "image/jpeg", 0.85));
    if (!blob || blob.size >= file.size) return file;
    const name = file.name.replace(/\.[^.]+$/, "") + ".jpg";
    return new File([blob], name, { type: "image/jpeg", lastModified: file.lastModified });
  } catch {
    return file;
  }
}
