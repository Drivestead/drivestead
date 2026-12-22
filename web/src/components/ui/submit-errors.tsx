import * as React from "react";
import type { FieldErrors, FieldValues } from "react-hook-form";

const humanize = (name: string) => name.replace(/[._]/g, " ").replace(/^./, (c) => c.toUpperCase());

/**
 * Summary beside the submit button of why a form wasn't saved. Field messages
 * alone are easy to miss when the field is scrolled out of view. Names come
 * from each control's <label>, so forms don't keep a second list of them.
 */
export function SubmitErrors<T extends FieldValues>({ errors }: { errors: FieldErrors<T> }) {
  const ref = React.useRef<HTMLDivElement>(null);
  const [lines, setLines] = React.useState<string[]>([]);
  // react-hook-form mutates the errors object in place, so depend on its content.
  const key = JSON.stringify(Object.entries(errors).map(([name, error]) =>
    [name, typeof error?.message === "string" ? error.message : ""]));
  React.useEffect(() => {
    const form = ref.current?.closest("form");
    setLines((JSON.parse(key) as [string, string][]).map(([name, message]) => {
      const found = form?.elements.namedItem(name);
      const control = (found instanceof RadioNodeList ? found[0] : found) as HTMLInputElement | null | undefined;
      const label = control?.labels?.[0]?.textContent ?? control?.getAttribute("aria-label") ?? humanize(name);
      return message ? `${label}: ${message}` : label;
    }));
  }, [key]);
  return (
    <div ref={ref} role="alert" className={lines.length ? "rounded-md border border-destructive/40 bg-destructive/10 p-3 text-sm text-destructive" : "sr-only"}>
      {lines.length > 0 && (
        <>
          <p className="font-medium">Not saved yet. Check:</p>
          <ul className="list-disc pl-5">{lines.map((l) => <li key={l}>{l}</li>)}</ul>
        </>
      )}
    </div>
  );
}
