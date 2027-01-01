import { Logo } from "@/components/layout/Logo";
import * as React from "react";
import { NavLink, Outlet, Link, useLocation, useNavigate } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { Car, Fuel, Gauge, LogOut, Menu, Monitor, Moon, Search, Settings, Sun, Wrench } from "lucide-react";
import { post } from "@/lib/api";
import { wipeOfflineDocs } from "@/lib/offlineDocs";
import { confirmPush } from "@/lib/push";
import { useOfflineDocsSync } from "@/features/documents/OfflineDocuments";
import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Loading } from "@/components/ui/misc";
import { useShown } from "@/lib/features";
import { useMe, useUser } from "@/features/auth/auth";
import { PullToRefresh } from "./PullToRefresh";
import { UpdateBanner } from "./UpdateBanner";
import { applyAccent, getTheme, setTheme, type Theme } from "./theme";

const nav = [
  { to: "/", label: "Home", icon: Gauge, end: true },
  { to: "/vehicles", label: "Vehicles", icon: Car },
  { to: "/service", label: "Service", icon: Wrench },
  { to: "/settings", label: "Settings", icon: Settings },
];

// The header lists every page once there is room for the names. Below that,
// the ones missing from the bottom bar are in the menu. The timeline is a tab
// on Insights, and only listed while that page is hidden.
const headerNav = [
  ...nav.slice(0, 3),
  { to: "/insights", label: "Insights", end: false },
  { to: "/timeline", label: "Timeline", end: false },
  { to: "/reports", label: "Reports", end: false },
  ...nav.slice(3),
];

const NEXT_THEME: Record<Theme, Theme> = { system: "light", light: "dark", dark: "system" };
const THEME_NAME: Record<Theme, string> = { system: "Automatic", light: "Light", dark: "Dark" };

function useThemeSwitch() {
  const [theme, set] = React.useState<Theme>(getTheme());
  const next = () => { setTheme(NEXT_THEME[theme]); set(NEXT_THEME[theme]); };
  return [theme, next] as const;
}

function ThemeButton() {
  const [t, next] = useThemeSwitch();
  const Icon = t === "dark" ? Moon : t === "light" ? Sun : Monitor;
  return (
    <Button variant="ghost" size="icon" aria-label={`Theme: ${t}`} title={`Theme: ${t}`} onClick={next}>
      <Icon />
    </Button>
  );
}

const MENU_ITEM = "flex h-12 w-full items-center px-4 text-left hover:bg-accent focus-visible:bg-accent focus-visible:outline-none";

/** Everything the bottom bar has no room for. Sign out is set apart, so it isn't hit by mistake. */
function PhoneMenu({ admin, onSignOut }: { admin: boolean; onSignOut: () => void }) {
  const ref = React.useRef<HTMLDetailsElement>(null);
  const [theme, nextTheme] = useThemeSwitch();
  const shown = useShown();
  const close = () => ref.current?.removeAttribute("open");
  React.useEffect(() => {
    const outside = (e: PointerEvent) => { if (!ref.current?.contains(e.target as Node)) close(); };
    const escape = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || !ref.current?.open) return;
      close();
      ref.current.querySelector("summary")?.focus();
    };
    document.addEventListener("pointerdown", outside);
    document.addEventListener("keydown", escape);
    return () => {
      document.removeEventListener("pointerdown", outside);
      document.removeEventListener("keydown", escape);
    };
  }, []);
  return (
    <details ref={ref} className="relative lg:hidden">
      <summary aria-label="Menu" className="grid size-[min(2.75rem,14vw)] list-none place-items-center rounded-md hover:bg-accent focus-visible:outline-2 focus-visible:outline-ring [&::-webkit-details-marker]:hidden">
        <Menu className="size-5" aria-hidden />
      </summary>
      <div className="absolute right-0 top-12 w-60 max-w-[calc(100vw-2rem)] overflow-hidden rounded-lg border bg-card shadow-xl">
        <div className="py-1.5">
          {shown("insights") && <Link className={MENU_ITEM} to="/insights" onClick={close}>Insights</Link>}
          {shown("timeline") && !shown("insights") && <Link className={MENU_ITEM} to="/timeline" onClick={close}>Timeline</Link>}
          {shown("reports") && <Link className={MENU_ITEM} to="/reports" onClick={close}>Reports</Link>}
          {admin && <Link className={MENU_ITEM} to="/admin" onClick={close}>Admin</Link>}
          {/* Stays open: a tap goes to the next of the three. */}
          <button type="button" className={cn(MENU_ITEM, "justify-between gap-3")} onClick={nextTheme}>
            Light or dark <span className="text-sm text-muted-foreground">{THEME_NAME[theme]}</span>
          </button>
        </div>
        <div className="border-t py-1.5">
          <button type="button" className={MENU_ITEM} onClick={onSignOut}>Sign out</button>
        </div>
      </div>
    </details>
  );
}

export function AppShell() {
  const user = useUser();
  const me = useMe().data;
  const shown = useShown();
  const qc = useQueryClient();
  const navigate = useNavigate();
  // The fill-up form pins its own Save button where the bottom bar would be.
  const filling = useLocation().pathname === "/fuel/new";
  useOfflineDocsSync(user.id);
  // Keeps this browser's notifications tied to the current session.
  React.useEffect(() => { void confirmPush().catch(() => { /* retried next load */ }); }, [user.id]);
  const content = React.useRef<HTMLElement>(null);
  const logout = async () => {
    // Wipe offline documents first, so they go even if the request fails.
    try { await wipeOfflineDocs(); await post("api/auth/logout"); } finally {
      qc.clear();
      applyAccent(null);
      navigate("/login", { replace: true });
    }
  };
  return (
    <div className="min-h-dvh">
      {/* Shown when it has the focus: the first stop for Tab on every page. */}
      <a href="#content" className="sr-only focus:not-sr-only focus:fixed focus:left-2 focus:top-2 focus:z-50 focus:rounded-md focus:bg-primary focus:px-4 focus:py-3 focus:font-medium focus:text-primary-foreground"
        onClick={(e) => { e.preventDefault(); content.current?.focus(); }}>Skip to content</a>
      <header className="dark band pull-along sticky top-0 z-20">
        <PullToRefresh />
        <div className="mx-auto flex h-14 max-w-6xl items-center gap-2 px-4">
          <Link to="/" className="flex shrink-0 items-center rounded-sm focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ring">
            <Logo className="h-[min(1.25rem,7vw)] sm:h-6" />
          </Link>
          <nav className="ml-6 hidden gap-1 lg:flex" aria-label="Main">
            {[...headerNav.filter((n) => shown(n.to.slice(1)) && (n.to !== "/timeline" || !shown("insights"))), ...(user.role === "admin" ? [{ to: "/admin", label: "Admin", end: false }] : [])].map((n) => (
              <NavLink key={n.to} to={n.to} end={n.end}
                className={({ isActive }) => cn("rounded-md px-3 py-2 text-sm font-medium focus-visible:outline-2 focus-visible:outline-ring",
                  isActive ? "bg-accent text-accent-foreground" : "text-muted-foreground hover:text-foreground")}>
                {n.label}
              </NavLink>
            ))}
          </nav>
          <div className="ml-auto flex items-center gap-1">
            <Button asChild className="max-lg:hidden"><Link to="/fuel/new"><Fuel /> Add fill-up</Link></Button>
            <Button variant="ghost" size="icon" asChild className="max-lg:size-[min(2.75rem,14vw)]" aria-label="Search" title="Search"><Link to="/search"><Search /></Link></Button>
            <PhoneMenu admin={user.role === "admin"} onSignOut={logout} />
            <div className="hidden items-center lg:flex">
              <ThemeButton />
              <span aria-hidden className="mx-2 h-6 w-px bg-border" />
              <Button variant="ghost" size="icon" onClick={logout} aria-label="Sign out" title={`Sign out ${user.username}`}><LogOut /></Button>
            </div>
          </div>
        </div>
      </header>

      {/* Only for an admin the server will answer: not on a password-only session. */}
      {user.role === "admin" && !me?.admin_needs_2fa && <UpdateBanner />}

      <main ref={content} id="content" tabIndex={-1} className="pull-along outline-none mx-auto max-w-6xl px-4 pb-28 pt-4 lg:pb-10">
        <React.Suspense fallback={<Loading />}><Outlet /></React.Suspense>
      </main>

      {/* Bottom bar for phones and small tablets, with "Add fill-up" in the middle. */}
      {!filling && (
        <nav aria-label="Main" className="pb-safe fixed inset-x-0 bottom-0 z-20 border-t bg-background lg:hidden">
          <div className="mx-auto grid max-w-md grid-cols-5 items-end">
            {nav.slice(0, 2).map((n) => <BottomLink key={n.to} {...n} />)}
            <Link to="/fuel/new" aria-label="Add fill-up"
              className="m-1 flex flex-col items-center gap-0.5 rounded-lg bg-primary py-1.5 text-[min(0.875rem,4.4vw)] font-semibold text-primary-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring">
              <Fuel className="size-6" aria-hidden />
              Fill-up
            </Link>
            {nav.slice(2).map((n) => <BottomLink key={n.to} {...n} />)}
          </div>
        </nav>
      )}
    </div>
  );
}

function BottomLink({ to, label, icon: Icon, end }: (typeof nav)[number]) {
  return (
    <NavLink to={to} end={end}
      className={({ isActive }) => cn("flex flex-col items-center gap-1 py-2 text-[min(0.875rem,4.4vw)] font-medium",
        isActive ? "text-primary" : "text-muted-foreground")}>
      <Icon className="size-6" /> {label}
    </NavLink>
  );
}
