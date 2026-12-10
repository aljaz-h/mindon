import { clsx } from "clsx";
import type { Incident, IncidentRow, TimelineSource } from "../../lib/types";
import { Pill } from "../ui";

/** "INC-0042". */
export const incidentRef = (id: number) => `INC-${String(id).padStart(4, "0")}`;

/** "4m 12s", "2h 5m", "3d". */
export function clockDuration(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  if (s < 60) return `${s}s`;
  if (s < 600) return `${Math.floor(s / 60)}m ${s % 60}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  if (s < 172_800) {
    const m = Math.floor(s / 60) % 60;
    return `${Math.floor(s / 3600)}h${m ? ` ${m}m` : ""}`;
  }
  return `${Math.floor(s / 86400)}d`;
}

/** Time with seconds: 14:32:01. */
export function clockSec(ms: number): string {
  return new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
}

export function IncidentStatusPill({ inc, now }: { inc: Pick<Incident, "status" | "silencedUntil">; now: number }) {
  if (inc.status === "resolved") return <Pill tone="ok">Resolved</Pill>;
  const silenced = inc.silencedUntil > now;
  return (
    <span className="inline-flex items-center gap-2">
      <Pill tone={inc.status === "acknowledged" ? "warn" : "bad"}>
        <span aria-hidden="true" className={clsx("size-1.5 rounded-full", inc.status === "acknowledged" ? "bg-warn" : "bg-bad")} />
        {inc.status === "acknowledged" ? "Acknowledged" : "Ongoing"}
      </Pill>
      {silenced && <Pill tone="neutral">Silenced</Pill>}
    </span>
  );
}

const sourceStyle: Record<TimelineSource, { label: string; cls: string; dot: string }> = {
  container: { label: "Container", cls: "border-warn/50 text-warn", dot: "border-warn" },
  logs: { label: "Logs", cls: "border-warn/50 text-warn", dot: "border-warn" },
  metrics: { label: "Metrics", cls: "border-[#a78bfa]/60 text-[#c4b5fd]", dot: "border-[#a78bfa]" },
  uptime: { label: "Uptime", cls: "border-bad/50 text-bad", dot: "border-bad" },
  alert: { label: "Alert", cls: "border-accent/60 text-link", dot: "border-accent" },
  notify: { label: "Notify", cls: "border-accent/60 text-link", dot: "border-accent" },
  user: { label: "Note", cls: "border-border text-muted", dot: "border-[#71717a]" },
};

export function SourceChip({ source }: { source: TimelineSource }) {
  const s = sourceStyle[source] ?? sourceStyle.alert;
  return <span className={clsx("inline-flex items-center rounded-full border px-2 py-px text-[13px] font-medium", s.cls)}>{s.label}</span>;
}

export function sourceDot(source: TimelineSource, bad: boolean) {
  if (bad) return "border-bad";
  return (sourceStyle[source] ?? sourceStyle.alert).dot;
}

/** Severity colour of a row in a list. */
export function rowTone(r: Pick<IncidentRow, "status" | "severity">) {
  if (r.status === "resolved") return "ok" as const;
  return r.severity === "bad" ? ("bad" as const) : ("warn" as const);
}
