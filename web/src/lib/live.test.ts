import { QueryClient } from "@tanstack/react-query";
import { describe, expect, it } from "vitest";
import { applyToCache, isCrashLooping } from "./live";
import { keys } from "./queries";
import type { Overview, SystemView } from "./types";

const sys = (id: string): SystemView =>
  ({ id, name: id, status: "online", hostTs: 0, host: null, containers: { total: 0, running: 0, stopped: 0, restarting: 0, unhealthy: 0 } }) as unknown as SystemView;

describe("live cache updates", () => {
  it("patches metrics and recomputes container totals", () => {
    const qc = new QueryClient();
    const overview: Overview = { systems: [sys("a"), sys("b")], events: [], incidents: [], totals: { servers: 2, online: 2, pending: 0, containers: { total: 0, running: 0, stopped: 0, restarting: 0, unhealthy: 0 } } };
    qc.setQueryData(keys.overview, overview);
    applyToCache(qc, { type: "system.metrics", payload: { systemId: "a", ts: 5, host: { cpu: 42 } } });
    applyToCache(qc, {
      type: "system.containers",
      payload: {
        systemId: "b",
        containers: [
          { name: "x", state: "running", restartCount: 0, startedAt: 0 },
          { name: "y", state: "exited", restartCount: 0, startedAt: 0 },
        ],
      },
    });
    const o = qc.getQueryData<Overview>(keys.overview)!;
    expect(o.systems[0].host?.cpu).toBe(42);
    expect(o.systems[0].hostTs).toBe(5);
    expect(o.totals.containers).toMatchObject({ total: 2, running: 1, stopped: 1 });
  });

  it("prepends events", () => {
    const qc = new QueryClient();
    qc.setQueryData(keys.overview, { systems: [], events: [], totals: {} });
    applyToCache(qc, { type: "event", payload: { id: 1, ts: 1, text: "hi", severity: "info", source: "x", kind: "x" } });
    expect(qc.getQueryData<Overview>(keys.overview)!.events).toHaveLength(1);
  });

  it("detects crash loops", () => {
    const now = Date.now();
    expect(isCrashLooping({ state: "running", restartCount: 3, startedAt: now / 1000 - 30 }, now)).toBe(true);
    expect(isCrashLooping({ state: "running", restartCount: 3, startedAt: now / 1000 - 3600 }, now)).toBe(false);
    expect(isCrashLooping({ state: "restarting", restartCount: 0, startedAt: 0 }, now)).toBe(true);
  });

  it("keeps the incident banner in step", () => {
    const qc = new QueryClient();
    qc.setQueryData(keys.overview, { systems: [], events: [], incidents: [], totals: { servers: 0, online: 0, pending: 0, containers: { total: 0, running: 0, stopped: 0, restarting: 0, unhealthy: 0 } } });
    const inc = { id: 7, title: "api is down", status: "open", severity: "bad" };
    applyToCache(qc, { type: "incident.update", payload: inc });
    expect(qc.getQueryData<Overview>(keys.overview)?.incidents.map((i) => i.id)).toEqual([7]);
    applyToCache(qc, { type: "incident.update", payload: { ...inc, status: "acknowledged" } });
    expect(qc.getQueryData<Overview>(keys.overview)?.incidents[0].status).toBe("acknowledged");
    applyToCache(qc, { type: "incident.update", payload: { ...inc, status: "resolved" } });
    expect(qc.getQueryData<Overview>(keys.overview)?.incidents).toEqual([]);
  });
});
