import * as React from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { Loader2 } from "lucide-react";
import { cn } from "@/lib/utils";
import { sentence } from "@/lib/messages";
import { Label } from "./input";
import { PageTitle } from "./page-title";

// A status is colored text. Only a plain tag has a background.
const badgeVariants = cva("inline-flex items-center text-sm font-semibold", {
  variants: {
    variant: {
      default: "text-foreground",
      secondary: "rounded-sm bg-secondary px-1.5 text-xs font-medium text-secondary-foreground",
      success: "text-success",
      warning: "text-warning",
      destructive: "text-destructive",
      outline: "rounded-sm border border-input px-1.5 text-xs font-medium text-foreground",
    },
  },
  defaultVariants: { variant: "default" },
});

export function Badge({ className, variant, ...props }: React.HTMLAttributes<HTMLSpanElement> & VariantProps<typeof badgeVariants>) {
  return <span className={cn(badgeVariants({ variant }), className)} {...props} />;
}

/**
 * For fields side by side in one row: they share the row's label, control and
 * message lines, so a wrapped label or an error under one field doesn't move
 * the others out of line. Give anything else in the row (a button) row-start-2.
 */
export const ALIGNED_FIELD = "row-span-3 grid-rows-subgrid [&>label]:self-end";
/** The same, for rows that only sit side by side from the sm breakpoint up. */
export const ALIGNED_FIELD_SM = "sm:row-span-3 sm:grid-rows-subgrid sm:[&>label]:self-end";

/** Form field: label, control, hint and error message, wired for a11y. */
export function Field({
  label, htmlFor, error, hint, children, className,
}: { label: React.ReactNode; htmlFor: string; error?: string; hint?: React.ReactNode; children: React.ReactNode; className?: string }) {
  const about = `${htmlFor}-about`;
  return (
    // grid-cols-1 (minmax(0, 1fr)) lets controls with a wide intrinsic size,
    // like date inputs on phones, shrink to the column instead of overflowing.
    // content-start: in a row of fields where only one has a hint or error,
    // the grid stretches every field to the same height. Without it the
    // extra height is spread between label and input, so the inputs of the
    // shorter fields sit lower than their neighbours.
    <div className={cn("grid grid-cols-1 content-start gap-1.5", className)}>
      <Label htmlFor={htmlFor}>{label}</Label>
      {/* The control itself gets the red border, and a screen reader reads its hint or error with it. */}
      {error || hint
        ? React.Children.map(children, (c) => (React.isValidElement<{ id?: string; "aria-describedby"?: string }>(c) && c.props.id === htmlFor
          ? React.cloneElement(c, { ...(error && { "aria-invalid": true }), "aria-describedby": [c.props["aria-describedby"], about].filter(Boolean).join(" ") } as object) : c))
        : children}
      {hint && !error && <p id={about} className="text-xs text-muted-foreground">{hint}</p>}
      {error && <p id={about} className="text-xs font-medium text-destructive" role="alert">{sentence(error)}</p>}
    </div>
  );
}

export function Spinner({ className }: { className?: string }) {
  return <Loader2 className={cn("size-5 animate-spin text-muted-foreground", className)} aria-label="Loading" />;
}

export function Loading() {
  return (
    <div className="flex justify-center p-10">
      <Spinner className="size-7" />
    </div>
  );
}

export function ErrorBox({ error }: { error: unknown }) {
  if (!error) return null;
  const msg = sentence(error instanceof Error ? error.message : String(error));
  return <div role="alert" className="rounded-md border border-destructive/40 bg-destructive/10 p-3 text-sm text-destructive">{msg}</div>;
}

export function Notice({ children, className }: { children: React.ReactNode; className?: string }) {
  return <div className={cn("rounded-md border bg-muted p-3 text-sm wrap-anywhere", className)}>{children}</div>;
}

export function EmptyState({ icon, title, children }: { icon?: React.ReactNode; title: string; children?: React.ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-2 rounded-lg border border-dashed p-8 text-center">
      {icon && <div className="text-muted-foreground">{icon}</div>}
      <p className="font-medium">{title}</p>
      {children && <div className="text-sm text-muted-foreground">{children}</div>}
    </div>
  );
}

/** Full-width ink panel that continues the header. Uses the dark theme's colors in both themes. */
export function Band({ children, className }: { children: React.ReactNode; className?: string }) {
  return <section className={cn("dark band band-bleed -mt-4 mb-4 md:mb-6", className)}>{children}</section>;
}

/** The top of a page: title and buttons, with optional tabs along the bottom edge. */
export function PageHeader({ title, description, actions, back, tabs }: {
  title: React.ReactNode; description?: React.ReactNode; actions?: React.ReactNode; back?: React.ReactNode; tabs?: React.ReactNode;
}) {
  return (
    <Band>
      {back && <div className="max-md:-mb-2">{back}</div>}
      <div className={cn("flex flex-wrap items-center justify-between gap-x-4 gap-y-2 pt-1 md:pt-3", tabs ? "pb-1 md:pb-3" : "pb-4 md:pb-6")}>
        <div className="min-w-0">
          <PageTitle className="text-2xl font-semibold leading-tight wrap-anywhere md:text-4xl">{title}</PageTitle>
          {description && <p className="mt-1 text-sm text-muted-foreground">{description}</p>}
        </div>
        {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
      </div>
      {tabs}
    </Band>
  );
}

/** Simple accessible tabs (no portal / injected styles). */
export function Tabs<T extends string>({
  tabs, value, onChange,
}: { tabs: { value: T; label: React.ReactNode }[]; value: T; onChange: (v: T) => void }) {
  const list = React.useRef<HTMLDivElement>(null);
  // On a phone the tabs scroll sideways: keep the open one in view.
  React.useEffect(() => {
    const el = list.current;
    const open = el?.querySelector<HTMLElement>('[aria-selected="true"]');
    if (el && open) el.scrollLeft = open.offsetLeft - (el.clientWidth - open.clientWidth) / 2;
  }, [value]);
  const onKey = (e: React.KeyboardEvent<HTMLButtonElement>) => {
    const all = [...(list.current?.querySelectorAll<HTMLElement>('[role="tab"]') ?? [])], i = all.indexOf(e.currentTarget);
    const to = { ArrowRight: (i + 1) % all.length, ArrowLeft: (i - 1 + all.length) % all.length, Home: 0, End: all.length - 1 }[e.key];
    if (to === undefined) return;
    e.preventDefault();
    all[to].focus();
  };
  return (
    <div ref={list} role="tablist" className="no-scrollbar relative -mx-4 flex gap-1 overflow-x-auto px-1 md:-mx-3 md:px-0">
      {tabs.map((t) => (
        <button
          key={t.value}
          role="tab"
          type="button"
          aria-selected={value === t.value}
          // One stop for Tab; the arrow keys go along the row.
          tabIndex={value === t.value ? 0 : -1}
          onKeyDown={onKey}
          onClick={() => onChange(t.value)}
          className={cn(
            "min-h-11 whitespace-nowrap border-b-2 px-3 py-2 text-sm font-medium transition-colors focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring",
            value === t.value ? "border-primary text-primary" : "border-transparent text-muted-foreground hover:text-foreground",
          )}
        >
          {t.label}
        </button>
      ))}
    </div>
  );
}
