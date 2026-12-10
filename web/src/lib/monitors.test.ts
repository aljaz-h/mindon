import { describe, expect, it } from "vitest";
import { intervalText, uptimeText, uptimeTone } from "../components/monitors/bits";
import { mergeMonitor } from "./live";
import type { Monitor } from "./types";

const base: Monitor = {
  id: 1, name: "Site", type: "http", config: { url: "https://example.com" }, intervalSec: 60, retryIntervalSec: 20, retries: 3, timeoutSec: 10,
  enabled: true, group: "", tags: [], systemId: "", containerName: "", channels: [1], status: "up", failCount: 0, lastCheckAt: 1000,
  lastChangeAt: 0, lastLatencyMs: 12, lastMsg: "", certExpiresAt: 0, createdAt: 0, target: "https://example.com", uptime24h: 100,
  recent: [{ ts: 1000, ok: true, latencyMs: 12, msg: "" }],
};

describe("mergeMonitor", () => {
  it("appends the new check and keeps view-only fields", () => {
    const next = { ...base, config: null, target: undefined, uptime24h: undefined, recent: undefined, status: "pending" as const, failCount: 1, lastCheckAt: 2000, lastLatencyMs: null, lastMsg: "timed out" };
    const m = mergeMonitor(base, next);
    expect(m.target).toBe("https://example.com");
    expect(m.config).toEqual(base.config);
    expect(m.status).toBe("pending");
    expect(m.recent).toHaveLength(2);
    expect(m.recent![1]).toEqual({ ts: 2000, ok: false, latencyMs: null, msg: "timed out" });
  });
  it("does not append when no new check ran", () => {
    expect(mergeMonitor(base, { ...base, name: "Renamed" }).recent).toHaveLength(1);
  });
});

describe("formatting", () => {
  it("formats uptime", () => {
    expect(uptimeText(null)).toBe("—");
    expect(uptimeText(99.999)).toBe("100%");
    expect(uptimeText(99.42)).toBe("99.42%");
    expect(uptimeText(87.25)).toBe("87.3%");
    expect(uptimeTone(99.9)).toBe("text-ok");
    expect(uptimeTone(97)).toBe("text-warn");
    expect(uptimeTone(80)).toBe("text-bad");
  });
  it("formats intervals", () => {
    expect(intervalText(30)).toBe("30s");
    expect(intervalText(300)).toBe("5m");
    expect(intervalText(7200)).toBe("2h");
  });
});
