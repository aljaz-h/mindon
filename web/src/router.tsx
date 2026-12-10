import { useQueryClient } from "@tanstack/react-query";
import { createRootRoute, createRoute, createRouter, Outlet, useRouterState } from "@tanstack/react-router";
import { clsx } from "clsx";
import { Activity, Globe, TriangleAlert } from "lucide-react";
import { useEffect } from "react";
import { AddServerProvider } from "./components/AddServer";
import { useMe, useSetupStatus } from "./components/auth";
import { CommandPaletteProvider } from "./components/CommandPalette";
import { LogoMark } from "./components/Logo";
import { Sidebar } from "./components/Sidebar";
import { ErrorBox } from "./components/ui";
import { live } from "./lib/live";
import { LoginPage, SetupPage } from "./pages/Auth";
import { ContainersPage } from "./pages/Containers";
import { LogsPage } from "./pages/Logs";
import { OverviewPage } from "./pages/Overview";
import { ServerDetailPage } from "./pages/ServerDetail";
import { ServersPage } from "./pages/Servers";
import { SettingsPage } from "./pages/Settings";
import { SoonPage } from "./pages/Soon";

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
        <div className="flex min-h-full">
          <Sidebar compact={fullBleed} />
          <main className={clsx("min-w-0 flex-1", !fullBleed && "px-6 py-8 lg:px-12 lg:py-10")}>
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

/** Decides between first-run setup, sign-in and the app. */
function Root() {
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
  if (setup.data.needsSetup) return <SetupPage />;
  if (!me.data) return <LoginPage demo={setup.data.demo} />;
  return <Shell />;
}

const rootRoute = createRootRoute({ component: Root });

const overviewRoute = createRoute({ getParentRoute: () => rootRoute, path: "/", component: OverviewPage });
const serversRoute = createRoute({ getParentRoute: () => rootRoute, path: "/servers", component: ServersPage });
const serverRoute = createRoute({ getParentRoute: () => rootRoute, path: "/servers/$id", component: ServerDetailPage });
const containersRoute = createRoute({ getParentRoute: () => rootRoute, path: "/containers", component: ContainersPage });
const settingsRoute = createRoute({ getParentRoute: () => rootRoute, path: "/settings", component: SettingsPage });
const logsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/logs",
  validateSearch: (s: Record<string, unknown>): { c?: string } => (typeof s.c === "string" || typeof s.c === "number" ? { c: String(s.c) } : {}),
  component: LogsPage,
});
const monitorsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/monitors",
  component: () => (
    <SoonPage title="Monitors" icon={<Activity size={28} />}>
      HTTP, TCP, ping, DNS, SSL and heartbeat checks with notifications.
    </SoonPage>
  ),
});
const incidentsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/incidents",
  component: () => (
    <SoonPage title="Incidents" icon={<TriangleAlert size={28} />}>
      One timeline per incident that links metrics, container events, logs and checks.
    </SoonPage>
  ),
});
const statusRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/status-pages",
  component: () => (
    <SoonPage title="Status pages" icon={<Globe size={28} />}>
      Public pages with uptime bars and incident posts.
    </SoonPage>
  ),
});

const routeTree = rootRoute.addChildren([
  overviewRoute,
  serversRoute,
  serverRoute,
  containersRoute,
  logsRoute,
  monitorsRoute,
  incidentsRoute,
  statusRoute,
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
