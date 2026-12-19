import { useQueryClient } from "@tanstack/react-query";
import { createRootRoute, createRoute, createRouter, Outlet, redirect, useRouterState } from "@tanstack/react-router";
import { clsx } from "clsx";
import { useEffect } from "react";
import { AddServerProvider } from "./components/AddServer";
import { useMe, useSetupStatus } from "./components/auth";
import { CommandPaletteProvider } from "./components/CommandPalette";
import { LogoMark } from "./components/Logo";
import { MobileBar, Sidebar } from "./components/Sidebar";
import { ErrorBox } from "./components/ui";
import { live } from "./lib/live";
import { ChangePasswordPage, LoginPage, SetupPage } from "./pages/Auth";
import { ContainersPage } from "./pages/Containers";
import { IncidentDetailPage } from "./pages/IncidentDetail";
import { IncidentsPage } from "./pages/Incidents";
import { LogsPage } from "./pages/Logs";
import { MonitorDetailPage } from "./pages/MonitorDetail";
import { MonitorsPage } from "./pages/Monitors";
import { OverviewPage } from "./pages/Overview";
import { ServerDetailPage } from "./pages/ServerDetail";
import { ServersPage } from "./pages/Servers";
import { SettingsPage, settingsTabs, type SettingsTab } from "./pages/Settings";
import { PublicStartPage, isStartDomain } from "./pages/PublicStart";
import { PublicStatusPage, customDomainSlug } from "./pages/PublicStatus";
import { UpdatesPage } from "./pages/Updates";
import { StatusPageEditor, StatusPagesPage } from "./pages/StatusPages";

function Splash() {
  return (
    <div className="flex h-full items-center justify-center" aria-busy="true">
      <LogoMark size={48} className="opacity-60" />
    </div>
  );
}

function Shell() {
  const qc = useQueryClient();
  const path = useRouterState({ select: (s) => s.location.pathname });
  // The log viewer uses the whole window, like a terminal.
  const fullBleed = path === "/logs";
  useEffect(() => {
    live.start(qc);
    return () => live.stop();
  }, [qc]);
  return (
    <CommandPaletteProvider>
      <AddServerProvider>
        <MobileBar />
        <div className="flex min-h-full">
          <Sidebar compact={fullBleed} />
          <main className={clsx("min-w-0 flex-1", !fullBleed && "px-4 py-6 sm:px-6 sm:py-8 lg:px-12 lg:py-10")}>
            {fullBleed ? (
              <Outlet />
            ) : (
              <div className="mx-auto max-w-[1640px]">
                <Outlet />
              </div>
            )}
          </main>
        </div>
      </AddServerProvider>
    </CommandPaletteProvider>
  );
}

// A custom domain pointed at the hub serves its status page on every path.
const domainSlug = customDomainSlug();
// Likewise for the start page's own host name.
const startDomain = isStartDomain();

/** Public status pages skip sign-in; everything else goes through the app. */
function Root() {
  const path = useRouterState({ select: (s) => s.location.pathname });
  if (domainSlug) return <PublicStatusPage slug={null} />;
  if (startDomain) return <PublicStartPage />;
  if (path.startsWith("/status/") || path === "/home") return <Outlet />;
  return <AppRoot />;
}

/** Decides between first-run setup, sign-in and the app. */
function AppRoot() {
  const setup = useSetupStatus();
  const me = useMe();
  if (setup.error || me.error) {
    return (
      <div className="mx-auto mt-24 max-w-md">
        <ErrorBox error={setup.error ?? me.error} />
      </div>
    );
  }
  if (!setup.data || me.isLoading) return <Splash />;
  if (setup.data.needsSetup) return <SetupPage codeRequired={!!setup.data.setupCodeRequired} />;
  if (!me.data) return <LoginPage status={setup.data} />;
  if (me.data.user.mustChangePassword) return <ChangePasswordPage />;
  return <Shell />;
}

const rootRoute = createRootRoute({ component: Root });

const overviewRoute = createRoute({ getParentRoute: () => rootRoute, path: "/", component: OverviewPage });
const serversRoute = createRoute({ getParentRoute: () => rootRoute, path: "/servers", component: ServersPage });
const serverRoute = createRoute({ getParentRoute: () => rootRoute, path: "/servers/$id", component: ServerDetailPage });
const containersRoute = createRoute({ getParentRoute: () => rootRoute, path: "/containers", component: ContainersPage });
const settingsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/settings",
  validateSearch: (s: Record<string, unknown>): { tab?: SettingsTab } => (settingsTabs.includes(s.tab as SettingsTab) ? { tab: s.tab as SettingsTab } : {}),
  component: SettingsRouteView,
});

function SettingsRouteView() {
  const { tab } = settingsRoute.useSearch();
  return <SettingsPage tab={tab ?? "account"} />;
}
const logsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/logs",
  validateSearch: (s: Record<string, unknown>): { c?: string; h?: string } => ({
    ...(typeof s.c === "string" || typeof s.c === "number" ? { c: String(s.c) } : {}),
    ...(typeof s.h === "string" && s.h ? { h: s.h } : {}),
  }),
  component: LogsPage,
});
const monitorsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/monitors",
  validateSearch: (s: Record<string, unknown>): { new?: boolean } => (s.new === true || s.new === "1" || s.new === 1 ? { new: true } : {}),
  component: MonitorsPage,
});
const monitorRoute = createRoute({ getParentRoute: () => rootRoute, path: "/monitors/$id", component: MonitorDetailPage });
const incidentsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/incidents",
  validateSearch: (s: Record<string, unknown>): { tab?: "rules" | "silences" } => (s.tab === "rules" || s.tab === "silences" ? { tab: s.tab } : {}),
  component: IncidentsRouteView,
});
const incidentRoute = createRoute({ getParentRoute: () => rootRoute, path: "/incidents/$id", component: IncidentDetailPage });

function IncidentsRouteView() {
  const { tab } = incidentsRoute.useSearch();
  return <IncidentsPage tab={tab ?? "incidents"} />;
}
const statusRoute = createRoute({ getParentRoute: () => rootRoute, path: "/status-pages", component: StatusPagesPage });
const statusEditRoute = createRoute({ getParentRoute: () => rootRoute, path: "/status-pages/$id", component: StatusPageEditor });
// Public: rendered by Root without sign-in or app chrome.
const publicStatusRoute = createRoute({ getParentRoute: () => rootRoute, path: "/status/$slug", component: PublicBySlug });

function PublicBySlug() {
  const { slug } = publicStatusRoute.useParams();
  return <PublicStatusPage slug={slug} />;
}

// The start page lives on the dashboard now; old links and bookmarks land there.
const startRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/start",
  beforeLoad: () => {
    throw redirect({ to: "/", replace: true });
  },
});
const updatesRoute = createRoute({ getParentRoute: () => rootRoute, path: "/updates", component: UpdatesPage });
// Public, like status pages: the start page when an admin made it public.
const publicStartRoute = createRoute({ getParentRoute: () => rootRoute, path: "/home", component: PublicStartPage });

const routeTree = rootRoute.addChildren([
  overviewRoute,
  serversRoute,
  serverRoute,
  containersRoute,
  logsRoute,
  monitorsRoute,
  monitorRoute,
  incidentsRoute,
  incidentRoute,
  statusRoute,
  statusEditRoute,
  publicStatusRoute,
  startRoute,
  updatesRoute,
  publicStartRoute,
  settingsRoute,
]);

export const router = createRouter({
  routeTree,
  defaultNotFoundComponent: () => <p className="text-muted">Page not found.</p>,
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
