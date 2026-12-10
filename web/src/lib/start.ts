// Start page helpers: what a tile shows, derived from data the app already has.
import type { ContainerRow, ImageUpdate, IncidentRow, Monitor, StartGroup, StartTile } from "./types";
import { effectiveStatus } from "./updates";

export type TileLevel = "ok" | "warn" | "bad" | "idle";

export interface TileLive {
  level: TileLevel;
  monitor?: Monitor;
  container?: ContainerRow;
  incident?: IncidentRow;
  update?: ImageUpdate;
}

export interface TileSources {
  containers?: ContainerRow[];
  monitors?: Monitor[];
  incidents?: IncidentRow[];
  updates?: ImageUpdate[];
}

/** Indexes the sources once per render; returns a lookup per tile. */
export function tileLookup(src: TileSources): (tile: StartTile) => TileLive {
  const containers = new Map((src.containers ?? []).map((c) => [`${c.systemId}/${c.name}`, c]));
  const monitors = new Map((src.monitors ?? []).map((m) => [m.id, m]));
  const updates = new Map((src.updates ?? []).map((u) => [u.containerId, u]));
  const incidents = (src.incidents ?? []).filter((i) => i.status !== "resolved");
  return (tile) => {
    const container = tile.containerName ? containers.get(`${tile.systemId}/${tile.containerName}`) : undefined;
    const monitor = tile.monitorId ? monitors.get(tile.monitorId) : undefined;
    const update = container ? effectiveStatus(updates.get(container.id), container) : undefined;
    const incident = incidents.find(
      (i) => (tile.monitorId > 0 && i.rootMonitorId === tile.monitorId) || (!!tile.containerName && i.systemId === tile.systemId && i.containerName === tile.containerName),
    );
    return { level: tileLevel(monitor, container, incident), monitor, container, incident, update: update?.status === "update" ? update : undefined };
  };
}

/** Red during an incident or when down; amber when degraded; else monitor then container. */
export function tileLevel(monitor?: Monitor, container?: ContainerRow, incident?: IncidentRow): TileLevel {
  if (incident) return "bad";
  if (monitor) {
    if (monitor.status === "down") return "bad";
    if (monitor.status === "up") return container && containerLevel(container) === "bad" ? "bad" : "ok";
    if (monitor.status === "pending") return "warn";
  }
  return container ? containerLevel(container) : "idle";
}

function containerLevel(c: ContainerRow): TileLevel {
  if (c.state !== "running") return c.state === "restarting" || c.state === "paused" ? "warn" : "bad";
  if (c.health === "unhealthy") return "bad";
  if (c.health === "starting") return "warn";
  return "ok";
}

/** Groups in order, with ungrouped tiles first under a null group. */
export function layout<T extends { groupId: number; position: number; id?: number }>(groups: StartGroup[], tiles: T[]): { group: StartGroup | null; tiles: T[] }[] {
  const byPos = (a: { position: number; id?: number }, b: { position: number; id?: number }) => a.position - b.position || (a.id ?? 0) - (b.id ?? 0);
  const known = new Set(groups.map((g) => g.id));
  const out: { group: StartGroup | null; tiles: T[] }[] = [];
  const loose = tiles.filter((t) => !t.groupId || !known.has(t.groupId)).sort(byPos);
  if (loose.length) out.push({ group: null, tiles: loose });
  for (const g of [...groups].sort(byPos)) out.push({ group: g, tiles: tiles.filter((t) => t.groupId === g.id).sort(byPos) });
  return out;
}

/** Moves item at index i by delta within a list, returning a new list. */
export function move<T>(list: T[], i: number, delta: number): T[] {
  const j = i + delta;
  if (i < 0 || j < 0 || j >= list.length) return list;
  const out = [...list];
  [out[i], out[j]] = [out[j], out[i]];
  return out;
}

/** The host part of a URL for display. */
export function hostOf(url: string): string {
  try {
    const u = new URL(url);
    return u.host + (u.pathname !== "/" ? u.pathname : "");
  } catch {
    return url;
  }
}
