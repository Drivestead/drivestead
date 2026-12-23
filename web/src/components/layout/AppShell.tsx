import { Logo } from "@/components/layout/Logo";
import * as React from "react";
import { NavLink, Outlet, Link, useNavigate } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { Car, ChartSpline, FileChartColumn, Fuel, Gauge, LogOut, Moon, Settings, Shield, Sun, Wrench, Plus, Monitor, Search } from "lucide-react";
import { post } from "@/lib/api";
import { wipeOfflineDocs } from "@/lib/offlineDocs";
import { confirmPush } from "@/lib/push";
import { useOfflineDocsSync } from "@/features/documents/OfflineDocuments";
import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Loading } from "@/components/ui/misc";
import { useUser } from "@/features/auth/auth";
import { getTheme, setTheme, type Theme } from "./theme";

const nav = [
  { to: "/", label: "Home", icon: Gauge, end: true },
  { to: "/vehicles", label: "Vehicles", icon: Car },
  { to: "/service", label: "Service", icon: Wrench },
  { to: "/settings", label: "Settings", icon: Settings },
];

// Desktop also lists Insights and Reports; on phones they're icons in the
// header so the bottom bar keeps its five slots.
const desktopNav = [
  ...nav.slice(0, 3),
  { to: "/insights", label: "Insights", icon: ChartSpline, end: false },
  { to: "/reports", label: "Reports", icon: FileChartColumn, end: false },
  ...nav.slice(3),
];

// Six icons and the logo have to fit a 360px phone.
const PHONE_ICON = "max-sm:w-8";

function ThemeButton() {
  const [t, setT] = React.useState<Theme>(getTheme());
  const next: Record<Theme, Theme> = { system: "light", light: "dark", dark: "system" };
  const Icon = t === "dark" ? Moon : t === "light" ? Sun : Monitor;
  return (
    <Button variant="ghost" size="icon" className={PHONE_ICON} aria-label={`Theme: ${t}`} title={`Theme: ${t}`}
      onClick={() => { const n = next[t]; setTheme(n); setT(n); }}>
      <Icon />
    </Button>
  );
}

// Below this width the header only has room for the navigation icons.
const NAV_LABEL = "hidden min-[1152px]:inline";

export function AppShell() {
  const user = useUser();
  const qc = useQueryClient();
  const navigate = useNavigate();
  useOfflineDocsSync(user.id);
  // Keeps this browser's notifications tied to the current session.
  React.useEffect(() => { void confirmPush().catch(() => { /* retried next load */ }); }, [user.id]);
  const logout = async () => {
    // Wipe offline documents first, so they go even if the request fails.
    try { await wipeOfflineDocs(); await post("api/auth/logout"); } finally {
      qc.clear();
      navigate("/login", { replace: true });
    }
  };
  return (
    <div className="min-h-dvh">
      <header className="sticky top-0 z-20 border-b bg-background/90 backdrop-blur">
        <div className="mx-auto flex h-14 max-w-6xl items-center gap-2 px-4">
          <Link to="/" className="flex shrink-0 items-center">
            <Logo className="h-5 sm:h-6" />
          </Link>
          <nav className="ml-6 hidden gap-1 md:flex" aria-label="Main">
            {desktopNav.map((n) => (
              <NavLink key={n.to} to={n.to} end={n.end} aria-label={n.label} title={n.label}
                className={({ isActive }) => cn("flex items-center gap-2 rounded-md px-3 py-2 text-sm font-medium",
                  isActive ? "bg-accent text-accent-foreground" : "text-muted-foreground hover:text-foreground")}>
                <n.icon className="size-4" /> <span className={NAV_LABEL}>{n.label}</span>
              </NavLink>
            ))}
            {user.role === "admin" && (
              <NavLink to="/admin" aria-label="Admin" title="Admin" className={({ isActive }) => cn("flex items-center gap-2 rounded-md px-3 py-2 text-sm font-medium",
                isActive ? "bg-accent text-accent-foreground" : "text-muted-foreground hover:text-foreground")}>
                <Shield className="size-4" /> <span className={NAV_LABEL}>Admin</span>
              </NavLink>
            )}
          </nav>
          <div className="ml-auto flex items-center sm:gap-1">
            <Button asChild className="hidden md:inline-flex"><Link to="/fuel/new"><Fuel /> Add fill-up</Link></Button>
            <Button variant="ghost" size="icon" asChild className={PHONE_ICON} aria-label="Search" title="Search"><Link to="/search"><Search /></Link></Button>
            <Button variant="ghost" size="icon" asChild className={cn(PHONE_ICON, "md:hidden")} aria-label="Insights"><Link to="/insights"><ChartSpline /></Link></Button>
            <Button variant="ghost" size="icon" asChild className={cn(PHONE_ICON, "md:hidden")} aria-label="Reports"><Link to="/reports"><FileChartColumn /></Link></Button>
            {user.role === "admin" && (
              <Button variant="ghost" size="icon" asChild className={cn(PHONE_ICON, "md:hidden")} aria-label="Admin"><Link to="/admin"><Shield /></Link></Button>
            )}
            <ThemeButton />
            <Button variant="ghost" size="icon" className={PHONE_ICON} onClick={logout} aria-label="Sign out" title={`Sign out ${user.username}`}><LogOut /></Button>
          </div>
        </div>
      </header>

      <main className="mx-auto max-w-6xl px-4 pb-28 pt-4 md:pb-10">
        <React.Suspense fallback={<Loading />}><Outlet /></React.Suspense>
      </main>

      {/* Mobile bottom nav with a one-tap "Add fill-up" button. */}
      <nav aria-label="Main" className="pb-safe fixed inset-x-0 bottom-0 z-20 border-t bg-background/95 backdrop-blur md:hidden">
        <div className="mx-auto grid max-w-md grid-cols-5 items-end">
          {nav.slice(0, 2).map((n) => <BottomLink key={n.to} {...n} />)}
          <Link to="/fuel/new" aria-label="Add fill-up"
            className="-mt-6 flex flex-col items-center gap-1 text-xs font-medium text-primary">
            <span className="flex size-14 items-center justify-center rounded-full bg-primary text-primary-foreground shadow-lg ring-4 ring-background">
              <Plus className="size-7" />
            </span>
            Fill-up
          </Link>
          {nav.slice(2).map((n) => <BottomLink key={n.to} {...n} />)}
        </div>
      </nav>
    </div>
  );
}

function BottomLink({ to, label, icon: Icon, end }: (typeof nav)[number]) {
  return (
    <NavLink to={to} end={end}
      className={({ isActive }) => cn("flex flex-col items-center gap-1 py-2 text-xs font-medium",
        isActive ? "text-primary" : "text-muted-foreground")}>
      <Icon className="size-6" /> {label}
    </NavLink>
  );
}
