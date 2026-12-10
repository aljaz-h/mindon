import { clsx } from "clsx";
import type { CheckRecord, Monitor, MonitorStatus, MonitorType } from "../../lib/types";
import { dateTime } from "../../lib/format";
import { Pill, StatusDot } from "../ui";

export const typeLabels: Record<MonitorType, string> = {
  http: "HTTP(S)",
  tcp: "TCP port",
  ping: "Ping",
  dns: "DNS",
  ssl: "SSL certificate",
  domain: "Domain expiry",
  push: "Push / heartbeat",
  docker: "Docker container",
};

export const statusLabel: Record<MonitorStatus, string> = {
  up: "Up",
  down: "Down",
  pending: "Pending",
  maintenance: "Maintenance",
  paused: "Paused",
};

export function statusTone(s: MonitorStatus) {
  return s === "up" ? "ok" : s === "down" ? "bad" : s === "pending" ? "warn" : s === "maintenance" ? "info" : "neutral";
}

export function MonitorStatusDot({ status }: { status: MonitorStatus }) {
  const tone = statusTone(status);
  return <StatusDot level={tone === "neutral" ? "idle" : tone} pulse={status === "down"} />;
}

export function MonitorStatusPill({ m }: { m: Pick<Monitor, "status" | "failCount" | "retries"> }) {
  const tone = statusTone(m.status);
  return (
    <Pill tone={tone}>
      {statusLabel[m.status]}
      {m.status === "pending" && m.failCount > 0 && ` · retry ${m.failCount}/${m.retries}`}
    </Pill>
  );
}

/** One bar per recent check: green up, red down, newest on the right. */
export function CheckStrip({ checks, slots = 40, className }: { checks: CheckRecord[] | null | undefined; slots?: number; className?: string }) {
  const list = (checks ?? []).slice(-slots);
  const pad = slots - list.length;
  return (
    <div className={clsx("flex h-6 items-stretch gap-[2px]", className)} role="img" aria-label={stripLabel(list)}>
      {Array.from({ length: pad }, (_, i) => (
        <span key={`p${i}`} className="w-[5px] rounded-sm bg-[#1f1f24]" />
      ))}
      {list.map((c) => (
        <span
          key={c.ts}
          title={`${dateTime(c.ts)} · ${c.ok ? "up" : "down"}${c.latencyMs != null ? ` · ${Math.round(c.latencyMs)} ms` : ""}${c.msg ? ` · ${c.msg}` : ""}`}
          className={clsx("w-[5px] rounded-sm", c.ok ? "bg-ok/80" : "bg-bad")}
        />
      ))}
    </div>
  );
}

function stripLabel(list: CheckRecord[]) {
  if (!list.length) return "No checks yet";
  const down = list.filter((c) => !c.ok).length;
  return `Last ${list.length} checks: ${list.length - down} up, ${down} down`;
}

export function uptimeText(v: number | null | undefined) {
  if (v == null) return "—";
  if (v >= 99.995) return "100%";
  return `${v.toFixed(v >= 99 ? 2 : 1)}%`;
}

export function uptimeTone(v: number | null | undefined) {
  if (v == null) return "text-muted";
  return v >= 99.5 ? "text-ok" : v >= 95 ? "text-warn" : "text-bad";
}

export function latencyText(v: number | null | undefined) {
  if (v == null) return "—";
  return v < 10 ? `${v.toFixed(1)} ms` : `${Math.round(v)} ms`;
}

export function intervalText(sec: number) {
  if (sec % 3600 === 0) return `${sec / 3600}h`;
  if (sec % 60 === 0) return `${sec / 60}m`;
  return `${sec}s`;
}
