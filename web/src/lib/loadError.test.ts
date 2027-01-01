import { describe, expect, it } from "vitest";
import { ApiError } from "./api";
import { loadError } from "./loadError";

describe("loadError", () => {
  const offline = new TypeError("Failed to fetch");
  it("shows the error when nothing has loaded", () => expect(loadError({ error: offline })).toBe(offline));
  it("keeps what is on screen when a reload gets no answer", () => {
    expect(loadError({ error: offline, data: [] })).toBeNull();
    expect(loadError({ error: new ApiError(500, "x"), data: [] })).toBeNull();
  });
  it("takes it away when the server says no", () => {
    for (const s of [403, 404]) expect(loadError({ error: new ApiError(s, "x"), data: [] })).not.toBeNull();
  });
  it("is quiet without an error", () => expect(loadError({ error: null })).toBeNull());
});
