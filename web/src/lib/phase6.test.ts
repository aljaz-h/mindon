import { describe, expect, it } from "vitest";
import { brandIcons } from "./brandIcons";
import { letterColor, matchIcon } from "./icons";
import { layout, move, tileLookup } from "./start";
import type { ContainerRow, ImageUpdate, IncidentRow, Monitor, StartTile } from "./types";
import { effectiveStatus, versionChange } from "./updates";

const has = (s: string) => s in brandIcons;

describe("matchIcon", () => {
  it.each([
    ["lscr.io/linuxserver/jellyfin:latest", "jellyfin"],
    ["ghcr.io/immich-app/immich-server:v1.120.0", "immich"],
    ["home-assistant.png", "homeassistant"],
    ["ghcr.io/home-assistant/home-assistant:stable", "homeassistant"],
    ["postgres:16", "postgresql"],
    ["traefik:v3.1", "traefikproxy"],
    ["portainer/portainer-ce", "portainer"],
    ["jc21/nginx-proxy-manager:latest", "nginxproxymanager"],
    ["pihole/pihole@sha256:abc", "pihole"],
    ["vaultwarden/server", "vaultwarden"],
    ["registry.lan:5000/team/myapp:1.0", ""],
    ["", ""],
  ])("%s → %s", (hint, want) => {
    expect(matchIcon(hint, has)).toBe(want);
  });
  it("picks a stable letter color", () => {
    expect(letterColor("Plex")).toBe(letterColor("Plex"));
  });
});

describe("image updates", () => {
  const u: ImageUpdate = { containerId: 1, systemId: "s", name: "web", state: "running", image: "nginx:1.27", status: "update",
    localDigest: "sha256:aaaaaaaaaaaaaaaa", remoteDigest: "sha256:bbbbbbbbbbbbbbbb" };
  it("clears once the agent reports the new digest", () => {
    expect(effectiveStatus(u, { repoDigests: ["nginx@sha256:aaaaaaaaaaaaaaaa"] })?.status).toBe("update");
    expect(effectiveStatus(u, { repoDigests: ["nginx@sha256:bbbbbbbbbbbbbbbb"] })?.status).toBe("current");
    expect(effectiveStatus(u, null)?.status).toBe("update");
  });
  it("describes the change", () => {
    expect(versionChange({ ...u, localVersion: "1.27.3", remoteVersion: "1.27.4" })).toBe("1.27.3 → 1.27.4");
    expect(versionChange(u)).toBe("aaaaaaaaaaaa → bbbbbbbbbbbb");
    expect(versionChange({ ...u, remoteVersion: "1.27.4" })).toBe("aaaaaaaaaaaa → 1.27.4");
  });
});

describe("start tiles", () => {
  const tile = (p: Partial<StartTile>): StartTile => ({
    id: 1, groupId: 0, name: "Blog", url: "https://blog.example.com", description: "", icon: "", position: 0,
    systemId: "s1", containerName: "blog", monitorId: 0, public: true, createdAt: 0, ...p,
  });
  const container = (p: Partial<ContainerRow>) => ({ id: 7, systemId: "s1", systemName: "box", name: "blog", state: "running", ...p }) as ContainerRow;

  it("is green when the container runs, red when it stopped", () => {
    expect(tileLookup({ containers: [container({})] })(tile({})).level).toBe("ok");
    expect(tileLookup({ containers: [container({ state: "exited" })] })(tile({})).level).toBe("bad");
    expect(tileLookup({})(tile({})).level).toBe("idle");
  });

  it("follows the monitor first and turns red during an incident", () => {
    const monitors = [{ id: 3, status: "down" } as Monitor];
    expect(tileLookup({ containers: [container({})], monitors })(tile({ monitorId: 3 })).level).toBe("bad");
    const incidents = [{ id: 9, status: "open", rootMonitorId: 0, systemId: "s1", containerName: "blog" } as IncidentRow];
    const live = tileLookup({ containers: [container({})], incidents })(tile({}));
    expect(live.level).toBe("bad");
    expect(live.incident?.id).toBe(9);
    expect(tileLookup({ containers: [container({})], incidents: [{ ...incidents[0], status: "resolved" }] })(tile({})).level).toBe("ok");
  });

  it("shows an update only while the container runs the old digest", () => {
    const u = { containerId: 7, status: "update", remoteDigest: "sha256:new" } as ImageUpdate;
    expect(tileLookup({ containers: [container({ repoDigests: ["blog@sha256:old"] })], updates: [u] })(tile({})).update).toBeDefined();
    expect(tileLookup({ containers: [container({ repoDigests: ["blog@sha256:new"] })], updates: [u] })(tile({})).update).toBeUndefined();
  });

  it("lays out ungrouped tiles first, then groups by position", () => {
    const groups = [
      { id: 2, name: "B", position: 1 },
      { id: 1, name: "A", position: 0 },
    ];
    const out = layout(groups, [tile({ id: 1, groupId: 2 }), tile({ id: 2, groupId: 0 }), tile({ id: 3, groupId: 99 })]);
    expect(out.map((s) => s.group?.name ?? "-")).toEqual(["-", "A", "B"]);
    expect(out[0].tiles.map((x) => x.id)).toEqual([2, 3]);
    expect(move([1, 2, 3], 0, -1)).toEqual([1, 2, 3]);
    expect(move([1, 2, 3], 0, 1)).toEqual([2, 1, 3]);
  });
});
