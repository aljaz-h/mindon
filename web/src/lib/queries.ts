import { useQuery } from "@tanstack/react-query";
import { api } from "./api";
import type {
  ApiKey,
  BackupRun,
  ImageUpdates,
  ImageUpdateSettings,
  Registry,
  StartPage,
  TileSuggestion,
  BackupSettings,
  UpdateInfo,
  User,
  Alert,
  AlertRule,
  AuditEntry,
  IncidentDetail,
  IncidentRow,
  QuietHours,
  RuleMetric,
  Silence,
  Channel,
  ContainerDetail,
  ContainerRow,
  HostSeries,
  SystemContainerSeries,
  ContainerSeries,
  DetailGroup,
  DetailSeries,
  LatencyPoint,
  LogAlert,
  LogSettings,
  MaintenanceWindow,
  Monitor,
  MonitorDetail,
  Overview,
  PushStatus,
  RangeName,
  SentNotification,
  StatusIncident,
  StatusPage,
  Suggestion,
  SystemDetail,
  SystemView,
} from "./types";

export const keys = {
  users: ["users"] as const,
  apiKeys: (all: boolean) => ["api-keys", all] as const,
  twoFactor: ["2fa"] as const,
  backups: ["backups"] as const,
  updates: ["updates"] as const,
  me: ["me"] as const,
  setup: ["setup"] as const,
  overview: ["overview"] as const,
  systems: ["systems"] as const,
  system: (id: string) => ["system", id] as const,
  metrics: (id: string, range: RangeName) => ["metrics", id, range] as const,
  containerMetrics: (id: string, range: RangeName) => ["container-metrics", id, range] as const,
  detail: (id: string, group: DetailGroup, range: RangeName) => ["detail", id, group, range] as const,
  containers: ["containers"] as const,
  container: (id: number) => ["container", id] as const,
  logSettings: ["logSettings"] as const,
  logAlerts: ["logAlerts"] as const,
  audit: ["audit"] as const,
  monitors: ["monitors"] as const,
  monitor: (id: number) => ["monitor", id] as const,
  monitorSeries: (id: number, range: string) => ["monitorSeries", id, range] as const,
  suggestions: ["suggestions"] as const,
  channels: ["channels"] as const,
  push: ["push"] as const,
  notifications: ["notifications"] as const,
  maintenance: ["maintenance"] as const,
  statusPages: ["statusPages"] as const,
  statusPage: (id: number) => ["statusPage", id] as const,
  incidents: (status: string) => ["incidents", status] as const,
  incident: (id: number) => ["incident", id] as const,
  rules: ["rules"] as const,
  imageUpdates: ["imageUpdates"] as const,
  imageUpdateSettings: ["imageUpdateSettings"] as const,
  registries: ["registries"] as const,
  start: ["start"] as const,
  startSuggestions: ["startSuggestions"] as const,
  silences: ["silences"] as const,
};

export const useIncidents = (status: "" | "open" | "resolved") =>
  useQuery({ queryKey: keys.incidents(status), queryFn: () => api<IncidentRow[]>(`/api/incidents${status ? `?status=${status}` : ""}`), refetchInterval: 60_000 });
export const useIncident = (id: number) => useQuery({ queryKey: keys.incident(id), queryFn: () => api<IncidentDetail>(`/api/incidents/${id}`), refetchInterval: 30_000 });
export const useRules = () =>
  useQuery({ queryKey: keys.rules, queryFn: () => api<{ rules: AlertRule[]; metrics: RuleMetric[]; firing: Alert[] }>("/api/alert-rules"), refetchInterval: 30_000 });
export const useSilences = () => useQuery({ queryKey: keys.silences, queryFn: () => api<{ silences: Silence[]; quietHours: QuietHours }>("/api/silences") });

export const useMonitors = () => useQuery({ queryKey: keys.monitors, queryFn: () => api<Monitor[]>("/api/monitors"), refetchInterval: 60_000 });
export const useMonitor = (id: number) => useQuery({ queryKey: keys.monitor(id), queryFn: () => api<MonitorDetail>(`/api/monitors/${id}`) });
export const useMonitorSeries = (id: number, range: string) =>
  useQuery({ queryKey: keys.monitorSeries(id, range), queryFn: () => api<LatencyPoint[]>(`/api/monitors/${id}/series?range=${range}`), refetchInterval: 60_000 });
export const useSuggestions = (enabled: boolean) => useQuery({ queryKey: keys.suggestions, queryFn: () => api<Suggestion[]>("/api/monitors/suggestions"), enabled });
export const useChannels = () => useQuery({ queryKey: keys.channels, queryFn: () => api<Channel[]>("/api/channels") });
export const usePush = () => useQuery({ queryKey: keys.push, queryFn: () => api<PushStatus>("/api/push") });
export const useNotifications = () => useQuery({ queryKey: keys.notifications, queryFn: () => api<SentNotification[]>("/api/notifications") });
export const useMaintenance = () => useQuery({ queryKey: keys.maintenance, queryFn: () => api<MaintenanceWindow[]>("/api/maintenance") });
export const useStatusPages = () => useQuery({ queryKey: keys.statusPages, queryFn: () => api<StatusPage[]>("/api/status-pages") });
export const useStatusPage = (id: number) =>
  useQuery({ queryKey: keys.statusPage(id), queryFn: () => api<{ page: StatusPage; incidents: StatusIncident[] }>(`/api/status-pages/${id}`), enabled: id > 0 });

export const useContainer = (id: number | null) =>
  useQuery({
    queryKey: keys.container(id ?? 0),
    queryFn: () => api<ContainerDetail>(`/api/containers/${id}`),
    enabled: id !== null && id > 0,
    refetchInterval: 30_000,
  });

export const useLogSettings = () => useQuery({ queryKey: keys.logSettings, queryFn: () => api<LogSettings>("/api/logs/settings") });
export const useLogAlerts = () => useQuery({ queryKey: keys.logAlerts, queryFn: () => api<LogAlert[]>("/api/log-alerts") });
export const useAudit = (enabled: boolean) => useQuery({ queryKey: keys.audit, queryFn: () => api<AuditEntry[]>("/api/audit"), enabled });

export const useOverview = () => useQuery({ queryKey: keys.overview, queryFn: () => api<Overview>("/api/overview") });

export const useSystems = () => useQuery({ queryKey: keys.systems, queryFn: () => api<SystemView[]>("/api/systems") });

export const useSystem = (id: string) =>
  useQuery({
    queryKey: keys.system(id),
    queryFn: async () => {
      const d = await api<SystemDetail>(`/api/systems/${encodeURIComponent(id)}`);
      return { ...d, disks: d.disks ?? [], containerList: d.containerList ?? [], events: d.events ?? [], logOverrides: d.logOverrides ?? {} };
    },
  });

export const useContainers = () => useQuery({ queryKey: keys.containers, queryFn: () => api<ContainerRow[]>("/api/containers") });

// Charts: 1h is kept current by live updates; longer ranges refresh every minute.
export const useHostSeries = (id: string, range: RangeName) =>
  useQuery({
    queryKey: keys.metrics(id, range),
    queryFn: () => api<HostSeries>(`/api/systems/${encodeURIComponent(id)}/metrics?range=${range}`),
    refetchInterval: range === "1h" ? false : 60_000,
    placeholderData: (prev) => prev,
  });

// Every container's CPU and memory on a server: refreshed every 30 s (it is
// heavier than the host series, so not patched live).
export const useSystemContainerSeries = (id: string, range: RangeName, enabled = true) =>
  useQuery({
    queryKey: keys.containerMetrics(id, range),
    queryFn: () => api<SystemContainerSeries>(`/api/systems/${encodeURIComponent(id)}/container-metrics?range=${range}`),
    refetchInterval: range === "1h" ? 30_000 : 60_000,
    placeholderData: (prev) => prev,
    enabled,
  });

// One container's last hour, for hover cards and the log header: refreshed
// every 30 s while shown.
export const useContainerSeries = (id: number | null, enabled = true) =>
  useQuery({
    queryKey: ["container-series", id, "1h"] as const,
    queryFn: () => api<ContainerSeries>(`/api/containers/${id}/metrics?range=1h`),
    refetchInterval: 30_000,
    staleTime: 20_000,
    enabled: enabled && !!id,
  });

// Detail series (CPU states and cores, disks, filesystems, interfaces): one
// sample a minute, so refreshed every minute.
export const useSystemDetail = (id: string, group: DetailGroup, range: RangeName, enabled = true) =>
  useQuery({
    queryKey: keys.detail(id, group, range),
    queryFn: () => api<DetailSeries>(`/api/systems/${encodeURIComponent(id)}/detail?group=${group}&range=${range}`),
    refetchInterval: 60_000,
    placeholderData: (prev) => prev,
    enabled,
  });

export function useUsers(enabled = true) {
  return useQuery({ queryKey: keys.users, queryFn: () => api<User[]>("/api/users"), enabled });
}

export function useApiKeys(all = false) {
  return useQuery({ queryKey: keys.apiKeys(all), queryFn: () => api<ApiKey[]>(`/api/api-keys${all ? "?all=1" : ""}`) });
}

export function useTwoFactor() {
  return useQuery({ queryKey: keys.twoFactor, queryFn: () => api<{ enabled: boolean; recoveryLeft: number }>("/api/account/2fa") });
}

export function useBackups(enabled = true) {
  return useQuery({
    queryKey: keys.backups,
    queryFn: () => api<{ settings: BackupSettings; runs: BackupRun[]; restartAvailable: boolean }>("/api/backups"),
    enabled,
  });
}

/** Release check; refreshed hourly (the hub itself checks daily). */
export function useUpdates() {
  return useQuery({ queryKey: keys.updates, queryFn: () => api<UpdateInfo>("/api/updates"), staleTime: 60 * 60 * 1000, refetchInterval: 60 * 60 * 1000 });
}

/** Every container's image update status. Checks run on the hub every few
 * hours; live messages refresh this when a check ends. */
export const useImageUpdates = () =>
  useQuery({ queryKey: keys.imageUpdates, queryFn: () => api<ImageUpdates>("/api/image-updates"), refetchInterval: 5 * 60_000 });
export const useImageUpdateSettings = (enabled = true) =>
  useQuery({ queryKey: keys.imageUpdateSettings, queryFn: () => api<ImageUpdateSettings>("/api/image-updates/settings"), enabled });
export const useRegistries = (enabled = true) => useQuery({ queryKey: keys.registries, queryFn: () => api<Registry[]>("/api/registries"), enabled });

export const useStart = () => useQuery({ queryKey: keys.start, queryFn: () => api<StartPage>("/api/start") });
export const useStartSuggestions = (enabled: boolean) =>
  useQuery({ queryKey: keys.startSuggestions, queryFn: () => api<TileSuggestion[]>("/api/start/suggestions"), enabled });
