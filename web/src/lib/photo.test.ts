import { describe, expect, it } from "vitest";
import { fitWithin, MAX_EDGE, shrinkPhoto } from "./photo";

describe("fitWithin", () => {
  it("leaves small images alone", () => {
    expect(fitWithin(1200, 900)).toEqual({ width: 1200, height: 900 });
    expect(fitWithin(MAX_EDGE, 100)).toEqual({ width: MAX_EDGE, height: 100 });
  });
  it("scales the long edge down to the limit, keeping the aspect ratio", () => {
    expect(fitWithin(4032, 3024)).toEqual({ width: 2560, height: 1920 });
    expect(fitWithin(3024, 4032)).toEqual({ width: 1920, height: 2560 });
  });
  it("never returns a zero dimension", () => {
    expect(fitWithin(100_000, 10).height).toBe(1);
  });
});

describe("shrinkPhoto", () => {
  it("passes small files, PDFs and PNGs through untouched", async () => {
    const small = new File([new Uint8Array(10)], "a.jpg", { type: "image/jpeg" });
    const pdf = new File([new Uint8Array(2_000_000)], "r.pdf", { type: "application/pdf" });
    const png = new File([new Uint8Array(2_000_000)], "s.png", { type: "image/png" });
    for (const f of [small, pdf, png]) expect(await shrinkPhoto(f)).toBe(f);
  });
  it("falls back to the original when decoding fails", async () => {
    const junk = new File([new Uint8Array(2_000_000)], "junk.jpg", { type: "image/jpeg" });
    expect(await shrinkPhoto(junk)).toBe(junk);
  });
});
