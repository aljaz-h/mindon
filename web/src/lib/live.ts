// One WebSocket per tab. Every live message patches the React Query cache,
// so screens update without refetching or reloading.
import type { QueryClient } from "@tanstack/react-query";
import { keys } from "./queries";
import type {
  ContainerCounts,
  Incident,
  IncidentRow,
  ContainerRow,
  HostMetrics,
  HostSeries,
  ImageUpdates,
  LiveContainer,
  MindonEvent,
  Monitor,
  MonitorDetail,
  Overview,
  System,
  SystemDetail,
  SystemView,
} from "./types";

type Listener = (msg: LiveMessage) => void;
export interface LiveMessage {
  type: string;
  topic?: string;
  payload: unknown;
}

type Status = "connecting" | "open" | "closed";

class LiveClient {
  private ws: WebSocket | null = null;
  private listeners = new Set<Listener>();
  private statusListeners = new Set<(s: Status) => void>();
  private retry = 0;
  private timer: ReturnType<typeof setTimeout> | null = null;
  private stopped = true;
  private qc: QueryClient | null = null;
  status: Status = "closed";
  lastMessageAt = 0;

  start(qc: QueryClient) {
    this.qc = qc;
    if (!this.stopped) return;
    this.stopped = false;
    this.connect();
  }

  stop() {
    this.stopped = true;
    if (this.timer) clearTimeout(this.timer);
    this.ws?.close();
    this.ws = null;
  }

  /** Sends a message if the socket is open; returns false otherwise. */
  send(msg: unknown): boolean {
    if (this.ws?.readyState !== WebSocket.OPEN) return false;
    this.ws.send(JSON.stringify(msg));
    return true;
  }

  subscribe(fn: Listener) {
    this.listeners.add(fn);
    return () => {
      this.listeners.delete(fn);
    };
  }

  onStatus(fn: (s: Status) => void) {
    this.statusListeners.add(fn);
    return () => {
      this.statusListeners.delete(fn);
    };
  }

  private setStatus(s: Status) {
    this.status = s;
    this.statusListeners.forEach((fn) => fn(s));
  }

  private connect() {
    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    const ws = new WebSocket(`${proto}//${location.host}/api/ws`);
    this.ws = ws;
    this.setStatus("connecting");
    ws.onopen = () => {
      const reconnect = this.retry > 0;
      this.retry = 0;
      this.setStatus("open");
      // We may have missed updates while disconnected.
      if (reconnect) this.qc?.invalidateQueries();
    };
    ws.onmessage = (ev) => {
      this.lastMessageAt = Date.now();
      let msg: LiveMessage;
      try {
        msg = JSON.parse(ev.data as string);
      } catch {
        return;
      }
      if (this.qc) applyToCache(this.qc, msg);
      this.listeners.forEach((fn) => fn(msg));
    };
    ws.onclose = () => {
      this.ws = null;
      this.setStatus("closed");
      if (this.stopped) return;
      const delay = Math.min(30_000, 1000 * 2 ** this.retry) * (0.5 + Math.random() / 2);
      this.retry++;
      this.timer = setTimeout(() => this.connect(), delay);
    };
  }
}

export const live = new LiveClient();

function countsOf(list: LiveContainer[]): ContainerCounts {
  const c: ContainerCounts = { total: 0, running: 0, stopped: 0, restarting: 0, unhealthy: 0 };
  for (const ct of list) {
    c.total++;
    if (isCrashLooping(ct)) c.restarting++;
    else if (ct.state === "running") c.running++;
    else c.stopped++;
    if (ct.health === "unhealthy") c.unhealthy++;
  }
  return c;
}

/** Mirrors the hub: a running container that restarted in the last 15 min. */
export function isCrashLooping(c: Pick<LiveContainer, "state" | "restartCount" | "startedAt">, now = Date.now()): boolean {
  if (c.state === "restarting") return true;
  return c.state === "running" && c.restartCount > 0 && c.startedAt > 0 && now - c.startedAt * 1000 < 15 * 60_000;
}

function recomputeTotals(o: Overview): Overview["totals"] {
  const t: Overview["totals"] = {
    servers: 0,
    online: 0,
    pending: 0,
    containers: { total: 0, running: 0, stopped: 0, restarting: 0, unhealthy: 0 },
  };
  for (const s of o.systems) {
    if (s.status === "pending") {
      t.pending++;
      continue;
    }
    t.servers++;
    if (s.status === "online") t.online++;
    for (const k of Object.keys(t.containers) as (keyof ContainerCounts)[]) t.containers[k] += s.containers[k];
  }
  return t;
}

function patchSystem<T extends SystemView>(s: T, id: string, patch: Partial<SystemView>): T {
  return s.id === id ? { ...s, ...patch } : s;
}

export function applyToCache(qc: QueryClient, msg: LiveMessage) {
  switch (msg.type) {
    case "system.metrics": {
      const { systemId, ts, host } = msg.payload as { systemId: string; ts: number; host: HostMetrics };
      const patch = { host, hostTs: ts };
      qc.setQueryData<Overview>(keys.overview, (o) => o && { ...o, systems: o.systems.map((s) => patchSystem(s, systemId, patch)) });
      qc.setQueryData<SystemView[]>(keys.systems, (l) => l?.map((s) => patchSystem(s, systemId, patch)));
      qc.setQueryData<SystemDetail>(keys.system(systemId), (d) => d && { ...d, ...patch, disks: host.disks ?? d.disks });
      qc.setQueryData<HostSeries>(keys.metrics(systemId, "1h"), (series) => series && appendPoint(series, ts, host));
      break;
    }
    case "system.containers": {
      const { systemId, containers: raw, ts } = msg.payload as { systemId: string; containers: LiveContainer[] | null; ts?: number };
      const containers = raw ?? [];
      const counts = countsOf(containers);
      qc.setQueryData<Overview>(keys.overview, (o) => {
        if (!o) return o;
        const next = { ...o, systems: o.systems.map((s) => patchSystem(s, systemId, { containers: counts })) };
        return { ...next, totals: recomputeTotals(next) };
      });
      qc.setQueryData<SystemView[]>(keys.systems, (l) => l?.map((s) => patchSystem(s, systemId, { containers: counts })));
      qc.setQueryData<SystemDetail>(keys.system(systemId), (d) => d && { ...d, containerList: containers, containers: counts });
      qc.setQueryData<ContainerRow[]>(keys.containers, (rows) => {
        if (!rows) return rows;
        const name = rows.find((r) => r.systemId === systemId)?.systemName ?? "";
        return [...rows.filter((r) => r.systemId !== systemId), ...containers.map((c) => ({ ...c, systemId, systemName: name, updatedAt: ts ?? Date.now() }))];
      });
      break;
    }
    case "system.update": {
      const sys = msg.payload as System;
      const known = qc.getQueryData<Overview>(keys.overview)?.systems.some((s) => s.id === sys.id);
      if (!known) {
        qc.invalidateQueries({ queryKey: keys.overview });
        qc.invalidateQueries({ queryKey: keys.systems });
      }
      qc.setQueryData<Overview>(keys.overview, (o) => {
        if (!o) return o;
        const next = { ...o, systems: o.systems.map((s) => patchSystem(s, sys.id, sys)) };
        return { ...next, totals: recomputeTotals(next) };
      });
      qc.setQueryData<SystemView[]>(keys.systems, (l) => l?.map((s) => patchSystem(s, sys.id, sys)));
      qc.setQueryData<SystemDetail>(keys.system(sys.id), (d) => d && { ...d, ...sys });
      qc.invalidateQueries({ queryKey: ["container"] });
      break;
    }
    case "system.delete": {
      qc.invalidateQueries({ queryKey: keys.overview });
      qc.invalidateQueries({ queryKey: keys.systems });
      qc.invalidateQueries({ queryKey: keys.containers });
      break;
    }
    case "event": {
      const ev = msg.payload as MindonEvent;
      qc.setQueryData<Overview>(keys.overview, (o) => o && { ...o, events: [ev, ...o.events.filter((e) => e.id !== ev.id)].slice(0, 8) });
      if (ev.systemId) {
        qc.setQueryData<SystemDetail>(keys.system(ev.systemId), (d) => d && { ...d, events: [ev, ...d.events].slice(0, 20) });
      }
      if (ev.containerId && ev.kind === "logs.alert") qc.invalidateQueries({ queryKey: keys.container(ev.containerId) });
      if (ev.source === "monitor") qc.invalidateQueries({ queryKey: keys.notifications });
      if (ev.kind === "container.image_updated") qc.invalidateQueries({ queryKey: keys.imageUpdates });
      break;
    }
    case "updates.changed": {
      qc.setQueryData<ImageUpdates>(keys.imageUpdates, (u) => u && { ...u, ...(msg.payload as { running: boolean; lastRun: number }) });
      if (!(msg.payload as { running: boolean }).running) qc.invalidateQueries({ queryKey: keys.imageUpdates });
      break;
    }
    case "start.changed": {
      qc.invalidateQueries({ queryKey: keys.start });
      qc.invalidateQueries({ queryKey: keys.startSuggestions });
      break;
    }
    case "incident.update": {
      const inc = msg.payload as Incident;
      qc.setQueryData<Overview>(keys.overview, (o) => o && { ...o, incidents: patchIncidents(o.incidents ?? [], inc, true) });
      for (const status of ["", "open", "resolved"]) {
        qc.setQueryData<IncidentRow[]>(keys.incidents(status), (l) => l && patchIncidents(l, inc, status === "open", status === "resolved"));
      }
      // Counts and timelines come from the server.
      qc.invalidateQueries({ queryKey: keys.incident(inc.id) });
      qc.invalidateQueries({ queryKey: ["incidents"] });
      qc.invalidateQueries({ queryKey: keys.rules });
      qc.invalidateQueries({ queryKey: keys.notifications });
      break;
    }
    case "monitor.update": {
      const { id, monitor } = msg.payload as { id: number; monitor: Monitor | null };
      if (!monitor) {
        qc.setQueryData<Monitor[]>(keys.monitors, (l) => l?.filter((m) => m.id !== id));
        qc.removeQueries({ queryKey: keys.monitor(id) });
        break;
      }
      const known = qc.getQueryData<Monitor[]>(keys.monitors)?.some((m) => m.id === id);
      if (!known) qc.invalidateQueries({ queryKey: keys.monitors });
      qc.setQueryData<Monitor[]>(keys.monitors, (l) => l?.map((m) => (m.id === id ? mergeMonitor(m, monitor) : m)));
      qc.setQueryData<MonitorDetail>(keys.monitor(id), (d) => d && { ...d, monitor: mergeMonitor(d.monitor, monitor) });
      break;
    }
  }
}

/** Updates an incident in a list. openOnly lists drop resolved incidents;
 * resolvedOnly lists drop unresolved ones. Unknown incidents are added. */
export function patchIncidents(list: IncidentRow[], inc: Incident, openOnly = false, resolvedOnly = false): IncidentRow[] {
  const resolved = inc.status === "resolved";
  if ((openOnly && resolved) || (resolvedOnly && !resolved)) return list.filter((r) => r.id !== inc.id);
  const old = list.find((r) => r.id === inc.id);
  if (!old) return [{ ...inc, alerts: 0, firing: 0, linked: "" }, ...list];
  return list.map((r) => (r.id === inc.id ? { ...r, ...inc } : r));
}

/** Applies a live state update, keeping view-only fields and appending the
 * new check to the recent strip. */
export function mergeMonitor(old: Monitor, next: Monitor): Monitor {
  const merged: Monitor = { ...old, ...next, config: old.config, target: old.target, pushUrl: old.pushUrl, channels: next.channels ?? old.channels };
  if (next.lastCheckAt > old.lastCheckAt && old.recent) {
    const check = { ts: next.lastCheckAt, ok: next.status === "up" || (next.status === "maintenance" && next.failCount === 0), latencyMs: next.lastLatencyMs, msg: next.lastMsg };
    merged.recent = [...old.recent, check].slice(-Math.max(40, old.recent.length));
  }
  if (next.enabled !== old.enabled || next.lastCheckAt === 0) merged.recent = old.recent;
  return merged;
}

const HOUR = 3_600_000;

function appendPoint(s: HostSeries, ts: number, h: HostMetrics): HostSeries {
  if (s.ts.length && ts <= s.ts[s.ts.length - 1]) return s;
  let used = 0;
  let total = 0;
  for (const d of h.disks ?? []) {
    used += d.used;
    total += d.total;
  }
  const cut = ts - HOUR;
  let start = 0;
  while (start < s.ts.length && s.ts[start] < cut) start++;
  const push = <T>(arr: T[], v: T) => [...arr.slice(start), v];
  return {
    ts: push(s.ts, ts),
    cpu: push(s.cpu, h.cpu),
    memUsed: push(s.memUsed, h.memUsed),
    memTotal: push(s.memTotal, h.memTotal),
    diskRead: push(s.diskRead, h.diskRead),
    diskWrite: push(s.diskWrite, h.diskWrite),
    netRx: push(s.netRx, h.netRx),
    netTx: push(s.netTx, h.netTx),
    temp: push(s.temp, h.tempMax ?? null),
    diskUsed: push(s.diskUsed, used),
    diskTotal: push(s.diskTotal, total),
    memCache: push(s.memCache ?? s.ts.map(() => 0), h.memCache ?? 0),
  };
}
