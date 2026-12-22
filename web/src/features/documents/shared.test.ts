import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { docTitle, localExpiry } from "./shared";

describe("localExpiry", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date(2026, 11, 19, 15, 30)); // Dec 19, local time
  });
  afterEach(() => vi.useRealTimers());

  it("has no status without an expiry date", () => {
    expect(localExpiry({ expires_on: null, remind_days: null })).toEqual({ status: "ok", days: null });
  });
  it("is valid through the expiry date and expired the day after", () => {
    expect(localExpiry({ expires_on: "2026-12-19", remind_days: null })).toEqual({ status: "due", days: 0 });
    expect(localExpiry({ expires_on: "2026-12-18", remind_days: null })).toEqual({ status: "overdue", days: -1 });
  });
  it("uses the lead window, or the per-document override", () => {
    expect(localExpiry({ expires_on: "2027-01-02", remind_days: null }).status).toBe("upcoming"); // 14 days
    expect(localExpiry({ expires_on: "2027-01-03", remind_days: null }).status).toBe("ok"); // 15 days
    expect(localExpiry({ expires_on: "2027-01-18", remind_days: 30 }).status).toBe("upcoming");
  });
});

describe("docTitle", () => {
  it("names documents", () => {
    expect(docTitle({ doc_type: "insurance", label: null })).toBe("Insurance card");
    expect(docTitle({ doc_type: "insurance", label: "Geico" })).toBe("Insurance card · Geico");
    expect(docTitle({ doc_type: "other", label: "Lease" })).toBe("Lease");
  });
});
