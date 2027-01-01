import { describe, expect, it } from "vitest";
import { auditWords } from "./auditWords";

describe("auditWords", () => {
  it("says codes in words", () => {
    expect(auditWords("login_ok")).toBe("Signed in");
    expect(auditWords("fuel_log.delete")).toBe("Fuel log deleted");
    expect(auditWords("something_new")).toBe("Something new");
  });
});
