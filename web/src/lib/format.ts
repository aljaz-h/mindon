// Formatting helpers shared by every screen.

const units = ["B", "KB", "MB", "GB", "TB", "PB"];

/** Decimal-free for big values, one decimal for small ones: 1.9 GB, 640 MB. */
export function bytes(n: number | null | undefined, opts: { binary?: boolean } = {}): string {
  if (n == null || !isFinite(n)) return "—";
  const base = opts.binary === false ? 1000 : 1024;
  let i = 0;
  let v = Math.abs(n);
  while (v >= base && i < units.length - 1) {
    v /= base;
    i++;
  }
  const digits = v >= 100 || i === 0 ? 0 : 1;
  return `${n < 0 ? "-" : ""}${v.toFixed(digits)} ${units[i]}`;
}

/** Network and disk rates use decimal megabytes, like most tools do. */
export function rate(n: number | null | undefined): string {
  if (n == null || !isFinite(n)) return "—";
  const mbps = n / 1e6;
  if (mbps >= 100) return `${mbps.toFixed(0)} MB/s`;
  if (mbps >= 0.05) return `${mbps.toFixed(1)} MB/s`;
  const kb = n / 1e3;
  if (kb >= 1) return `${kb.toFixed(0)} KB/s`;
  return `${n.toFixed(0)} B/s`;
}

/** Just the number part of rate() in MB/s, for compact table cells. */
export function mbps(n: number | null | undefined): string {
  if (n == null || !isFinite(n)) return "—";
  const v = n / 1e6;
  if (v >= 100) return v.toFixed(0);
  if (v >= 0.05) return v.toFixed(1);
  return v > 0 ? "<0.1" : "0";
}

export function pct(n: number | null | undefined, digits = 0): string {
  if (n == null || !isFinite(n)) return "—";
  return `${n.toFixed(digits)}%`;
}

/** A container's share of its server's CPU: one decimal while it's small. */
export function cpuPct(n: number): string {
  return pct(n, n > 0 && n < 10 ? 1 : 0);
}

/** A version as shown: always one leading "v". */
export function version(v: string): string {
  return `v${v.replace(/^v/i, "")}`;
}

export function percentOf(used: number, total: number): number {
  return total > 0 ? (used / total) * 100 : 0;
}

/** Compact duration: 45s, 12m, 5h, 31d. */
export function shortDuration(seconds: number): string {
  if (!isFinite(seconds) || seconds < 0) return "—";
  if (seconds < 60) return `${Math.floor(seconds)}s`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m`;
  if (seconds < 86400 * 2) return `${Math.floor(seconds / 3600)}h`;
  return `${Math.floor(seconds / 86400)}d`;
}

export function longDuration(seconds: number): string {
  const d = Math.floor(seconds / 86400);
  if (d >= 2) return `${d} days`;
  const h = Math.floor(seconds / 3600);
  if (h >= 2) return `${h} hours`;
  const m = Math.floor(seconds / 60);
  return m >= 2 ? `${m} minutes` : `${Math.max(0, Math.floor(seconds))} seconds`;
}

export function timeAgo(ms: number, now = Date.now()): string {
  const s = Math.max(0, (now - ms) / 1000);
  if (s < 5) return "just now";
  if (s < 60) return `${Math.floor(s)}s ago`;
  return `${shortDuration(s)} ago`;
}

/** Local wall-clock time, 24h: 14:32. */
export function clock(ms: number): string {
  return new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });
}

export function dateTime(ms: number): string {
  return new Date(ms).toLocaleString([], { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false });
}

export type Level = "ok" | "warn" | "bad";

/** Meter thresholds from the spec: green < 65%, amber 65–85%, red > 85%. */
export const thresholds = { warn: 65, bad: 85 };

export function level(p: number): Level {
  if (p > thresholds.bad) return "bad";
  if (p >= thresholds.warn) return "warn";
  return "ok";
}

export function tempLevel(c: number): Level | null {
  if (c >= 85) return "bad";
  if (c >= 70) return "warn";
  return null;
}

export const levelColor: Record<Level, string> = { ok: "#4ade80", warn: "#fbbf24", bad: "#f87171" };

/** "Debian GNU/Linux 12 (bookworm)" → "Debian 12", "6.1.0-28-amd64" → "6.1". */
export function shortOS(os: string): string {
  return os
    .replace(/GNU\/Linux\s*/i, "")
    .replace(/\s*\(.*\)\s*/, "")
    .replace(/\s+LTS$/i, "")
    .trim();
}

export function shortKernel(k: string): string {
  const m = /^(\d+\.\d+)/.exec(k);
  return m ? m[1] : k;
}

export function maxDiskPct(disks: { used: number; total: number }[] | null | undefined): number | null {
  if (!disks || disks.length === 0) return null;
  return Math.max(...disks.map((d) => percentOf(d.used, d.total)));
}
