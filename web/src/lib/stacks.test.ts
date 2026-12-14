import { describe, expect, it } from "vitest";
import { groupStacks, stackLabel } from "./stacks";

type C = { name: string; labels?: Record<string, string> };
const group = (cs: C[]) =>
  groupStacks(
    cs,
    (c) => c.name,
    (c) => c.labels,
  ).map((s) => [s.key, s.guessed, s.items.map((c) => c.name)]);

describe("stacks", () => {
  it("prefers mindon.group over the compose project", () => {
    expect(stackLabel({ "com.docker.compose.project": "media", "mindon.group": "Movies" })).toBe("Movies");
    expect(stackLabel({ "com.docker.stack.namespace": "swarm" })).toBe("swarm");
    expect(stackLabel(null)).toBe("");
  });

  it("groups by label, then by shared name prefix, rest standalone last", () => {
    expect(
      group([
        { name: "web", labels: { "com.docker.compose.project": "blog" } },
        { name: "db", labels: { "com.docker.compose.project": "blog" } },
        { name: "immich_server" },
        { name: "immich_redis" },
        { name: "portainer" },
        { name: "ab-1" },
        { name: "ab-2" },
      ]),
    ).toEqual([
      ["blog", false, ["db", "web"]],
      ["immich", true, ["immich_redis", "immich_server"]],
      ["", false, ["ab-1", "ab-2", "portainer"]],
    ]);
  });

  it("folds one-container compose projects into the rest, but keeps a chosen group", () => {
    expect(
      group([
        { name: "caddy", labels: { "com.docker.compose.project": "caddy" } },
        { name: "wiki", labels: { "mindon.group": "Docs" } },
        { name: "pihole" },
      ]),
    ).toEqual([
      ["docs", false, ["wiki"]],
      ["", false, ["caddy", "pihole"]],
    ]);
  });

  it("titles generated compose projects with Coolify's resource name", () => {
    const l = { "com.docker.compose.project": "inqgvbnhfwktl84", "coolify.resourceName": "spool" };
    const st = groupStacks([{ name: "web-inqgvbnhfwktl84", labels: l }, { name: "redis-inqgvbnhfwktl84", labels: l }], (c) => c.name, (c) => c.labels);
    expect(st.map((s) => [s.key, s.name])).toEqual([["inqgvbnhfwktl84", "spool"]]);
  });

  it("adds name-matched loose containers to a labelled stack of that name", () => {
    expect(group([{ name: "app", labels: { "com.docker.compose.project": "nextcloud" } }, { name: "nextcloud-cron" }, { name: "nextcloud-redis" }])).toEqual([
      ["nextcloud", false, ["app", "nextcloud-cron", "nextcloud-redis"]],
    ]);
  });
});
