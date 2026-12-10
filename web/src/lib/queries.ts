import { useQuery } from "@tanstack/react-query";
import { api } from "./api";
import type { ContainerRow, HostSeries, Overview, RangeName, SystemDetail, SystemView } from "./types";

export const keys = {
  me: ["me"] as const,
  setup: ["setup"] as const,
  overview: ["overview"] as const,
  systems: ["systems"] as const,
  system: (id: string) => ["system", id] as const,
  metrics: (id: string, range: RangeName) => ["metrics", id, range] as const,
  containers: ["containers"] as const,
};

export const useOverview = () => useQuery({ queryKey: keys.overview, queryFn: () => api<Overview>("/api/overview") });

export const useSystems = () => useQuery({ queryKey: keys.systems, queryFn: () => api<SystemView[]>("/api/systems") });

export const useSystem = (id: string) =>
  useQuery({
    queryKey: keys.system(id),
    queryFn: async () => {
      const d = await api<SystemDetail>(`/api/systems/${encodeURIComponent(id)}`);
      return { ...d, disks: d.disks ?? [], containerList: d.containerList ?? [], events: d.events ?? [] };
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
