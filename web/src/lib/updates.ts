// Image update helpers shared by the Updates page, container lists and the
// start page.
import type { ImageUpdate, LiveContainer } from "./types";

/**
 * A container's update status, corrected by its live sample: once the
 * agent reports the registry's digest (after an update), the container is
 * current even before the next check.
 */
export function effectiveStatus(u: ImageUpdate | undefined, live?: Pick<LiveContainer, "repoDigests"> | null): ImageUpdate | undefined {
  if (!u || u.status !== "update" || !u.remoteDigest || !live?.repoDigests) return u;
  return live.repoDigests.some((d) => d.endsWith("@" + u.remoteDigest)) ? { ...u, status: "current" } : u;
}

/** Maps container id to its update status. */
export function byContainer(items: ImageUpdate[] | undefined): Map<number, ImageUpdate> {
  return new Map((items ?? []).map((u) => [u.containerId, u]));
}

/** "1.27.3 → 1.27.4", or short digests when versions are unknown. */
export function versionChange(u: ImageUpdate): string {
  const from = u.localVersion || shortDigest(u.localDigest);
  const to = u.remoteVersion || shortDigest(u.remoteDigest);
  if (!from && !to) return "";
  if (from === to || !from) return to;
  return `${from} → ${to}`;
}

export function shortDigest(d?: string): string {
  if (!d) return "";
  return d.replace(/^sha256:/, "").slice(0, 12);
}

/** Why a container can't be checked, in words. */
export function notCheckableReason(u: ImageUpdate): string {
  switch (u.status) {
    case "local":
      return "Built locally, not pulled from a registry";
    case "pinned":
      return "Pinned to a digest";
    case "ignored":
      return "Skipped: label mindon.updates=false";
    case "unknown":
      return "The agent is too old to report image details: update it";
    case "unchecked":
      return "Not checked yet";
    case "error":
      return u.error || "The registry couldn't be reached";
  }
  return "";
}
