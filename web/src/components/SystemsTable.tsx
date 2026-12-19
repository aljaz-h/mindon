import { Link } from "@tanstack/react-router";
import { clsx } from "clsx";
import { mbps, maxDiskPct, percentOf, shortDuration, tempLevel, timeAgo } from "../lib/format";
import type { SystemView } from "../lib/types";
import { Meter } from "./Meter";
import { Skeleton, StatusDot } from "./ui";

const th = "px-5 py-4 text-left text-[15px] font-normal text-muted whitespace-nowrap";
const td = "px-5 py-4 align-middle";

function ContainersCell({ s }: { s: SystemView }) {
  const c = s.containers;
  if (!s.hasDocker && c.total === 0) return <span className="text-muted">—</span>;
  const extra = c.restarting > 0 ? { text: `${c.restarting} restarting`, cls: "text-warn" } : c.unhealthy > 0 ? { text: `${c.unhealthy} unhealthy`, cls: "text-bad" } : null;
  return (
    <span className="tabular">
      {c.total}
      {extra && <span className={extra.cls}> · {extra.text}</span>}
    </span>
  );
}

export function SystemRow({ s, now }: { s: SystemView; now: number }) {
  const h = s.status === "online" ? s.host : null;
  const temp = h?.tempMax ?? null;
  const tl = temp != null ? tempLevel(temp) : null;

  if (s.status === "pending") {
    return (
      <tr className="border-t border-divider">
        <td className={td}>
          <Link to="/servers/$id" params={{ id: s.id }} className="flex items-center gap-3 font-medium hover:underline">
            <StatusDot level="warn" pulse /> {s.name}
          </Link>
        </td>
        <td className={clsx(td, "text-muted")} colSpan={7}>
          Waiting for the agent to connect…
        </td>
      </tr>
    );
  }

  return (
    <tr className={clsx("border-t border-divider transition-colors hover:bg-card-hover", (s.status === "offline" || s.paused) && "opacity-60")}>
      <td className={td}>
        <Link to="/servers/$id" params={{ id: s.id }} className="flex items-center gap-3 text-[16px] font-medium hover:underline">
          <StatusDot level={s.status === "online" && !s.paused ? "ok" : "idle"} />
          {s.name}
        </Link>
      </td>
      {s.paused ? (
        <td className={clsx(td, "text-muted")} colSpan={7}>
          Paused: nothing is stored or alerted on until it's resumed
        </td>
      ) : s.status === "offline" ? (
        <td className={clsx(td, "text-muted")} colSpan={7}>
          Offline · last seen {timeAgo(s.lastSeenAt, now)}
        </td>
      ) : !h ? (
        <td className={td} colSpan={7}>
          <Skeleton className="h-4 w-1/2" />
        </td>
      ) : (
        <>
          <td className={td}>
            <Meter value={h.cpu} label={`${s.name} CPU`} />
          </td>
          <td className={td}>
            <Meter value={percentOf(h.memUsed, h.memTotal)} label={`${s.name} memory`} />
          </td>
          <td className={td}>
            <Meter value={maxDiskPct(h.disks)} label={`${s.name} disk`} />
          </td>
          <td className={clsx(td, "tabular whitespace-nowrap text-muted")}>
            ↓ {mbps(h.netRx)} ↑ {mbps(h.netTx)} MB/s
          </td>
          <td className={clsx(td, "tabular", tl === "warn" && "text-warn", tl === "bad" && "text-bad")}>
            {temp != null ? `${Math.round(temp)}°C` : <span className="text-muted">—</span>}
          </td>
          <td className={td}>
            <ContainersCell s={s} />
          </td>
          <td className={clsx(td, "tabular text-muted")}>{shortDuration(h.uptime)}</td>
        </>
      )}
    </tr>
  );
}

export function SystemsTable({ systems, now }: { systems: SystemView[]; now: number }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full min-w-[980px] border-collapse">
        <thead>
          <tr>
            <th className={clsx(th, "w-[20%]")}>System</th>
            <th className={clsx(th, "w-[14%]")}>CPU</th>
            <th className={clsx(th, "w-[14%]")}>Memory</th>
            <th className={clsx(th, "w-[14%]")}>Disk</th>
            <th className={th}>Network</th>
            <th className={th}>Temp</th>
            <th className={th}>Containers</th>
            <th className={th}>Uptime</th>
          </tr>
        </thead>
        <tbody>
          {systems.map((s) => (
            <SystemRow key={s.id} s={s} now={now} />
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function SystemsTableSkeleton() {
  return (
    <div className="space-y-4 px-6 py-4">
      {[0, 1, 2].map((i) => (
        <Skeleton key={i} className="h-6 w-full" />
      ))}
    </div>
  );
}
