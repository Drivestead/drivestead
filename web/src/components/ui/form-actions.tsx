import type * as React from "react";

/**
 * The end of a long form in a dialog: its Save button, and what went wrong,
 * stay at the bottom of the screen while the fields scroll. The dialog leaves
 * room under a focused field so this never covers it.
 */
export function FormActions({ children }: { children: React.ReactNode }) {
  return <div data-form-actions className="sticky -bottom-4 z-10 -mx-4 grid gap-2 border-t bg-card px-4 py-3 [form:last-child>&]:-mb-4">{children}</div>;
}
