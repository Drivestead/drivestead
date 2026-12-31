import { describe, expect, it } from "vitest";
import { sentence } from "./messages";

describe("sentence", () => {
  it("says what to do", () => {
    expect(sentence("required")).toBe("Fill this in");
    expect(sentence("must be between 1 and 12")).toBe("This must be between 1 and 12");
    expect(sentence("is in the future")).toBe("This is in the future");
    expect(sentence("choose a category")).toBe("Choose a category");
    expect(sentence("at most 17 characters")).toBe("Use at most 17 characters");
    expect(sentence("the server is busy; try again shortly")).toBe("The server is busy; try again shortly");
  });
  it("leaves the rest alone", () => {
    for (const s of ["", "3-64 characters: letters, digits, . _ @ -", "Passwords don't match", "gal_us isn't a unit", "DRIVESTEAD_X is not set", "smtp.example.com refused"]) expect(sentence(s)).toBe(s);
  });
});
