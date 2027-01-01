import { APP_NAME } from "@/lib/brand";
import { AdminNeeds2FA } from "@/features/admin/AdminNeeds2FA";
import { createBrowserRouter, Navigate, Outlet, RouterProvider } from "react-router";
import { connectPath, pendingConnect } from "@/lib/connect";
import { Loading, ErrorBox } from "@/components/ui/misc";
import { Button } from "@/components/ui/button";
import { ApiError } from "@/lib/api";
import { lazyPage } from "@/lib/lazyPage";
import { OfflineDocuments, useHasSavedDocs } from "@/features/documents/OfflineDocuments";
import { AppShell } from "@/components/layout/AppShell";
import { useAccent, useMe, useUnauthorizedListener } from "@/features/auth/auth";
import { SignInAgain } from "@/features/auth/SignInAgain";
import { LoginPage } from "@/features/auth/LoginPage";
import { SetupPage } from "@/features/auth/SetupPage";
import { VehiclesPage } from "@/features/vehicles/VehiclesPage";
import { VehicleDetailPage } from "@/features/vehicles/VehicleDetailPage";
import { FillUpPage } from "@/features/fuel/FillUpPage";
import { ServicePage } from "@/features/reminders/ServicePage";

// Heavier screens (charts, settings, admin) load on demand.
const DashboardPage = lazyPage(() => import("@/features/dashboard/DashboardPage").then((m) => m.DashboardPage));
const SettingsPage = lazyPage(() => import("@/features/settings/SettingsPage").then((m) => m.SettingsPage));
const ReportsPage = lazyPage(() => import("@/features/reports/ReportsPage").then((m) => m.ReportsPage));
const ReportEditorPage = lazyPage(() => import("@/features/reports/ReportEditorPage").then((m) => m.ReportEditorPage));
const InsightsPage = lazyPage(() => import("@/features/insights/InsightsPage").then((m) => m.InsightsPage));
const TimelinePage = lazyPage(() => import("@/features/timeline/Timeline").then((m) => m.TimelinePage));
const SearchPage = lazyPage(() => import("@/features/search/SearchPage").then((m) => m.SearchPage));
const ConnectPage = lazyPage(() => import("@/features/connect/ConnectPage").then((m) => m.ConnectPage));
const AdminPage = lazyPage(() => import("@/features/admin/AdminPage").then((m) => m.AdminPage));

function RequireAuth() {
  const me = useMe();
  const session = useUnauthorizedListener();
  useAccent();
  // No response at all (offline, server unreachable), as opposed to an
  // error answer from the server. Only before anything has loaded: a check
  // that fails later must not take away a page someone is typing on.
  const unreachable = !!me.error && !me.data && !(me.error instanceof ApiError);
  const hasSaved = useHasSavedDocs(unreachable);
  if (me.isLoading) return <Loading />;
  if (unreachable && hasSaved === null) return <Loading />;
  if (unreachable && hasSaved) return <OfflineDocuments onRetry={() => void me.refetch()} />;
  if (me.error && !me.data) {
    return (
      <div className="grid gap-3 p-6">
        <ErrorBox error={unreachable ? new Error(`Can't reach ${APP_NAME}. Check your connection.`) : me.error} />
        <Button variant="outline" className="justify-self-start" onClick={() => void me.refetch()}>Try again</Button>
      </div>
    );
  }
  if (!me.data) return <Navigate to="/login" replace />;
  // An app was asking to connect before this sign-in: back to its question.
  const asking = pendingConnect();
  if (asking) return <Navigate to={connectPath(asking)} replace />;
  return (
    <>
      {session.expired && <SignInAgain user={me.data.user} onDone={session.restore} />}
      <Outlet />
    </>
  );
}

function RequireAdmin() {
  const me = useMe();
  if (me.data?.user.role !== "admin") return <Navigate to="/" replace />;
  if (me.data.admin_needs_2fa) return <AdminNeeds2FA />;
  return <Outlet />;
}

/** Shown instead of the page when it can't be drawn. */
function PageError() {
  return (
    <div className="grid gap-3 p-6">
      <ErrorBox error={new Error("This page couldn't be loaded. Check your connection, then reload.")} />
      <Button variant="outline" className="justify-self-start" onClick={() => window.location.reload()}>Reload</Button>
    </div>
  );
}

// The router basename comes from the <base href> the server injects.
const basename = new URL(document.baseURI).pathname.replace(/\/$/, "") || "/";

const router = createBrowserRouter(
  [
    { path: "/login", element: <LoginPage /> },
    { path: "/setup", element: <SetupPage /> },
    { path: "/connect", element: <ConnectPage />, errorElement: <PageError /> },
    {
      element: <RequireAuth />,
      errorElement: <PageError />,
      children: [
        {
          element: <AppShell />,
          children: [{ errorElement: <PageError />, children: [
            { index: true, element: <DashboardPage /> },
            { path: "vehicles", element: <VehiclesPage /> },
            { path: "vehicles/:id", element: <VehicleDetailPage /> },
            { path: "fuel/new", element: <FillUpPage /> },
            { path: "service", element: <ServicePage /> },
            { path: "reports", element: <ReportsPage /> },
            { path: "reports/:id", element: <ReportEditorPage /> },
            { path: "search", element: <SearchPage /> },
            { path: "insights", element: <InsightsPage /> },
            { path: "timeline", element: <TimelinePage /> },
            { path: "settings", element: <SettingsPage /> },
            { element: <RequireAdmin />, children: [{ path: "admin", element: <AdminPage /> }] },
            { path: "*", element: <Navigate to="/" replace /> },
          ] }],
        },
      ],
    },
  ],
  { basename },
);

export default function App() {
  return <RouterProvider router={router} />;
}
