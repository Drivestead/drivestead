import { Link } from "react-router";
import { ChevronLeft } from "lucide-react";

/**
 * "‹ Vehicles"-style link back to a parent list. A real link (not history.back),
 * so it works when the page was opened directly or from a bookmark.
 */
export function BackLink({ to, children }: { to: string; children: React.ReactNode }) {
  return (
    <Link
      to={to}
      className="-ml-1.5 mb-2 inline-flex items-center gap-0.5 rounded-md py-1 pl-0.5 pr-2 text-sm font-medium text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11"
    >
      <ChevronLeft className="size-4" aria-hidden="true" />
      {children}
    </Link>
  );
}
