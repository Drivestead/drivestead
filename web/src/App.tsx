import { APP_NAME } from "@/lib/brand";
import * as React from "react";
import { AdminNeeds2FA } from "@/features/admin/AdminNeeds2FA";
import { createBrowserRouter, Navigate, Outlet, RouterProvider } from "react-router";
import { Loading, ErrorBox } from "@/components/ui/misc";
import { Button } from "@/components/ui/button";
import { ApiError } from "@/lib/api";
import { OfflineDocuments, useHasSavedDocs } from "@/features/documents/OfflineDocuments";
import { AppShell } from "@/components/layout/AppShell";
import { useMe, useUnauthorizedListener } from "@/features/auth/auth";
import { LoginPage } from "@/features/auth/LoginPage";
import { SetupPage } from "@/features/auth/SetupPage";
import { VehiclesPage } from "@/features/vehicles/VehiclesPage";
import { VehicleDetailPage } from "@/features/vehicles/VehicleDetailPage";
import { FillUpPage } from "@/features/fuel/FillUpPage";
import { ServicePage } from "@/features/reminders/ServicePage";

// Heavier screens (charts, settings, admin) load on demand.
const DashboardPage = React.lazy(() => import("@/features/dashboard/DashboardPage").then((m) => ({ default: m.DashboardPage })));
const SettingsPage = React.lazy(() => import("@/features/settings/SettingsPage").then((m) => ({ default: m.SettingsPage })));
const ReportsPage = React.lazy(() => import("@/features/reports/ReportsPage").then((m) => ({ default: m.ReportsPage })));
const ReportEditorPage = React.lazy(() => import("@/features/reports/ReportEditorPage").then((m) => ({ default: m.ReportEditorPage })));
const InsightsPage = React.lazy(() => import("@/features/insights/InsightsPage").then((m) => ({ default: m.InsightsPage })));
const SearchPage = React.lazy(() => import("@/features/search/SearchPage").then((m) => ({ default: m.SearchPage })));
const AdminPage = React.lazy(() => import("@/features/admin/AdminPage").then((m) => ({ default: m.AdminPage })));

function RequireAuth() {
  const me = useMe();
  useUnauthorizedListener();
  // No response at all (offline, server unreachable), as opposed to an
  // error answer from the server.
  const unreachable = !!me.error && !(me.error instanceof ApiError);
  const hasSaved = useHasSavedDocs(unreachable);
  if (me.isLoading) return <Loading />;
  if (unreachable && hasSaved === null) return <Loading />;
  if (unreachable && hasSaved) return <OfflineDocuments onRetry={() => void me.refetch()} />;
  if (me.error) {
    return (
      <div className="grid gap-3 p-6">
        <ErrorBox error={unreachable ? new Error(`Can't reach ${APP_NAME}. Check your connection.`) : me.error} />
        <Button variant="outline" className="justify-self-start" onClick={() => void me.refetch()}>Try again</Button>
      </div>
    );
  }
  if (!me.data) return <Navigate to="/login" replace />;
  return <Outlet />;
}

function RequireAdmin() {
  const me = useMe();
  if (me.data?.user.role !== "admin") return <Navigate to="/" replace />;
  if (me.data.admin_needs_2fa) return <AdminNeeds2FA />;
  return <Outlet />;
}

// The router basename comes from the <base href> the server injects.
const basename = new URL(document.baseURI).pathname.replace(/\/$/, "") || "/";

const router = createBrowserRouter(
  [
    { path: "/login", element: <LoginPage /> },
    { path: "/setup", element: <SetupPage /> },
    {
      element: <RequireAuth />,
      children: [
        {
          element: <AppShell />,
          children: [
            { index: true, element: <DashboardPage /> },
            { path: "vehicles", element: <VehiclesPage /> },
            { path: "vehicles/:id", element: <VehicleDetailPage /> },
            { path: "fuel/new", element: <FillUpPage /> },
            { path: "service", element: <ServicePage /> },
            { path: "reports", element: <ReportsPage /> },
            { path: "reports/:id", element: <ReportEditorPage /> },
            { path: "search", element: <SearchPage /> },
            { path: "insights", element: <InsightsPage /> },
            { path: "settings", element: <SettingsPage /> },
            { element: <RequireAdmin />, children: [{ path: "admin", element: <AdminPage /> }] },
            { path: "*", element: <Navigate to="/" replace /> },
          ],
        },
      ],
    },
  ],
  { basename },
);

export default function App() {
  return <RouterProvider router={router} />;
}
