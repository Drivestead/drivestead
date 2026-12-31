import * as React from "react";
import { useLocation } from "react-router";
import { APP_NAME } from "@/lib/brand";

/** The page a title was last shown for; null until the first one. */
let last: string | null = null;

/**
 * The h1 of a page. It names the browser tab, and takes the focus when
 * someone moves to another page, so that a screen reader says where they are
 * and Tab goes on from the top.
 */
export function PageTitle({ children, detail, className }: { children: React.ReactNode; /** For the browser tab only, such as the open tab of a page. */ detail?: string; className?: string }) {
  const ref = React.useRef<HTMLHeadingElement>(null);
  const { pathname } = useLocation();
  React.useEffect(() => {
    const text = ref.current?.textContent?.trim();
    document.title = [text, detail].filter(Boolean).join(", ") + (text ? ` - ${APP_NAME}` : APP_NAME);
  });
  React.useEffect(() => {
    const moved = last !== null && last !== pathname;
    last = pathname;
    const at = document.activeElement;
    // A page may have put the cursor in a field, or opened a dialog.
    if (moved && !at?.closest("input, select, textarea, dialog")) ref.current?.focus({ preventScroll: true });
  }, [pathname]);
  return <h1 ref={ref} tabIndex={-1} className={`outline-none ${className ?? ""}`}>{children}</h1>;
}
