import * as React from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { Loader2 } from "lucide-react";
import { cn } from "@/lib/utils";
import { Label } from "./input";

const badgeVariants = cva("inline-flex items-center rounded-full px-2.5 py-0.5 text-xs font-semibold", {
  variants: {
    variant: {
      default: "bg-primary/15 text-primary",
      secondary: "bg-secondary text-secondary-foreground",
      success: "bg-success/15 text-success",
      warning: "bg-warning/20 text-foreground",
      destructive: "bg-destructive/15 text-destructive",
      outline: "border text-foreground",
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
  return (
    // grid-cols-1 (minmax(0, 1fr)) lets controls with a wide intrinsic size,
    // like date inputs on phones, shrink to the column instead of overflowing.
    // content-start: in a row of fields where only one has a hint or error,
    // the grid stretches every field to the same height. Without it the
    // extra height is spread between label and input, so the inputs of the
    // shorter fields sit lower than their neighbours.
    <div className={cn("grid grid-cols-1 content-start gap-1.5", className)}>
      <Label htmlFor={htmlFor}>{label}</Label>
      {/* Mark the control itself so it gets the red border and is announced as invalid. */}
      {error
        ? React.Children.map(children, (c) => (React.isValidElement<{ id?: string }>(c) && c.props.id === htmlFor
          ? React.cloneElement(c, { "aria-invalid": true } as object) : c))
        : children}
      {hint && !error && <p className="text-xs text-muted-foreground">{hint}</p>}
      {error && <p className="text-xs font-medium text-destructive" role="alert">{error}</p>}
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
  const msg = error instanceof Error ? error.message : String(error);
  return <div role="alert" className="rounded-md border border-destructive/40 bg-destructive/10 p-3 text-sm text-destructive">{msg}</div>;
}

export function Notice({ children, className }: { children: React.ReactNode; className?: string }) {
  return <div className={cn("rounded-md border bg-muted p-3 text-sm", className)}>{children}</div>;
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

export function PageHeader({ title, description, actions }: { title: React.ReactNode; description?: React.ReactNode; actions?: React.ReactNode }) {
  return (
    <div className="mb-4 flex flex-wrap items-end justify-between gap-3">
      <div>
        <h1 className="text-2xl font-bold tracking-tight">{title}</h1>
        {description && <p className="text-sm text-muted-foreground">{description}</p>}
      </div>
      {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
    </div>
  );
}

/** Simple accessible tabs (no portal / injected styles). */
export function Tabs<T extends string>({
  tabs, value, onChange,
}: { tabs: { value: T; label: React.ReactNode }[]; value: T; onChange: (v: T) => void }) {
  return (
    <div role="tablist" className="no-scrollbar -mx-1 mb-4 flex gap-1 overflow-x-auto border-b px-1">
      {tabs.map((t) => (
        <button
          key={t.value}
          role="tab"
          type="button"
          aria-selected={value === t.value}
          onClick={() => onChange(t.value)}
          className={cn(
            "whitespace-nowrap border-b-2 px-3 py-2 text-sm font-medium transition-colors",
            value === t.value ? "border-primary text-primary" : "border-transparent text-muted-foreground hover:text-foreground",
          )}
        >
          {t.label}
        </button>
      ))}
    </div>
  );
}
