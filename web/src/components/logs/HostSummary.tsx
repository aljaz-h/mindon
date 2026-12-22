import { Link } from "@tanstack/react-router";
import { clsx } from "clsx";
import { Cpu, HardDrive, MemoryStick } from "lucide-react";
import type { ReactNode } from "react";
import { bytes, cpuPct, pct, percentOf, timeAgo, version } from "../../lib/format";
import { useHostSeries, useSystem } from "../../lib/queries";
import { ContainerIcon } from "../ContainerIcon";
import { MiniBars } from "../MiniBars";
import { Skeleton } from "../ui";

function stats(values: number[]): { avg: number; peak: number } | null {
  if (!values.length) return null;
  let sum = 0;
  let peak = 0;
  for (const v of values) {
    sum += v;
    peak = Math.max(peak, v);
  }
  return { avg: sum / values.length, peak };
}

/** A server at a glance from the Logs page: CPU and memory over the last
 * hour, disks and Docker's own disk use, and its containers. */
export function HostSummary({ systemId, now, onOpen }: { systemId: string; now: number; onOpen: (id: number) => void }) {
  const sys = useSystem(systemId);
  const series = useHostSeries(systemId, "1h");
  const d = sys.data;
  if (!d) return <Skeleton className="m-7 h-64 flex-1" />;
  const h = d.status === "online" ? d.host : null;
  const s = series.data;
  const cpu = stats(s?.cpu ?? []);
  const mem = stats(s?.memUsed ?? []);
  const disks = d.disks ?? [];
  const used = disks.reduce((n, x) => n + x.used, 0);
  const total = disks.reduce((n, x) => n + x.total, 0);
  const docker = h?.docker;
  const list = d.containerList ?? [];
  const running = list.filter((c) => c.state === "running").length;

  return (
    <div className="min-h-0 min-w-0 flex-1 overflow-y-auto px-5 py-6 md:px-8">
      <header className="mb-6 flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2.5 text-[26px] font-semibold tracking-tight">
            <span className={clsx("size-2.5 rounded-full", d.status === "online" ? "bg-ok" : "bg-[#71717a]")} aria-hidden />
            {d.name}
          </h1>
          <p className="mt-1 text-[15px] text-muted">
            {list.length} containers · {running} running
            {d.dockerVersion && ` · Docker ${d.dockerVersion}`}
            {d.agentVersion && ` · agent ${version(d.agentVersion)}`}
          </p>
        </div>
        <Link to="/servers/$id" params={{ id: d.id }} className="text-sm text-link hover:underline">
          Open the server page
        </Link>
      </header>

      <div className="grid gap-4 lg:grid-cols-3">
        <Tile icon={<Cpu size={15} />} title="CPU" right={d.cores ? `${d.cores} cores` : undefined}>
          <p className="tabular text-[24px] font-semibold">{h ? pct(h.cpu) : "—"}</p>
          <p className="text-[13px] text-muted">{cpu ? `avg ${pct(cpu.avg)} · peak ${pct(cpu.peak)} in the last hour` : "No history yet"}</p>
          <div className="mt-3">
            <MiniBars values={s?.cpu ?? []} max={100} color="#60a5fa" height={34} bars={60} label="CPU, last hour" />
          </div>
        </Tile>
        <Tile icon={<MemoryStick size={15} />} title="Memory" right={d.ramBytes ? bytes(d.ramBytes) : undefined}>
          <p className="tabular text-[24px] font-semibold">{h ? bytes(h.memUsed) : "—"}</p>
          <p className="text-[13px] text-muted">{mem ? `avg ${bytes(mem.avg)} · peak ${bytes(mem.peak)} in the last hour` : "No history yet"}</p>
          <div className="mt-3">
            <MiniBars values={s?.memUsed ?? []} max={h?.memTotal || undefined} color="#a78bfa" height={34} bars={60} label="Memory, last hour" />
          </div>
        </Tile>
        <Tile icon={<HardDrive size={15} />} title="Disk" right={total ? pct(percentOf(used, total)) : undefined}>
          <p className="tabular text-[24px] font-semibold">{total ? bytes(used) : "—"}</p>
          <p className="text-[13px] text-muted">{total ? `of ${bytes(total)} on ${disks.length} filesystem${disks.length === 1 ? "" : "s"}` : "No filesystems reported"}</p>
          {total > 0 && (
            <div className="mt-3 h-2 overflow-hidden rounded-full bg-[#27272a]" role="meter" aria-valuenow={Math.round(percentOf(used, total))} aria-valuemin={0} aria-valuemax={100} aria-label="Disk used">
              <div className="h-full rounded-full bg-[#93c5fd]" style={{ width: `${percentOf(used, total)}%` }} />
            </div>
          )}
          {docker && (
            <dl className="mt-3 grid grid-cols-[1fr_auto] gap-x-3 gap-y-0.5 text-[13px]">
              <dt className="text-muted">Docker images</dt>
              <dd className="tabular text-right">{bytes(docker.images)}</dd>
              <dt className="text-muted">Build cache</dt>
              <dd className="tabular text-right">{bytes(docker.buildCache)}</dd>
              <dt className="text-muted">Containers' own files</dt>
              <dd className="tabular text-right">{bytes(docker.containers)}</dd>
              <dt className="text-ok">Reclaimable</dt>
              <dd className="tabular text-right text-ok" title="What docker image prune -a and docker builder prune would free">
                {bytes(docker.imagesReclaimable + docker.buildCacheReclaimable)}
              </dd>
              <dt className="col-span-2 mt-1 text-[12px] text-muted">checked {timeAgo(docker.at, now)}</dt>
            </dl>
          )}
        </Tile>
      </div>

      <h2 className="mb-2 mt-8 text-[13px] font-semibold uppercase tracking-wider text-muted">Containers</h2>
      <ul className="divide-y divide-divider rounded-xl border border-border bg-card">
        {[...list]
          .sort((a, b) => Number(b.state === "running") - Number(a.state === "running") || b.cpu - a.cpu)
          .map((c) => (
            <li key={c.id || c.name}>
              <button type="button" disabled={!c.id} onClick={() => onOpen(c.id)} className="flex w-full items-center gap-3 px-4 py-2.5 text-left hover:bg-card-hover">
                <ContainerIcon image={c.image} name={c.name} health={c.health} dot={c.state === "running" ? "bg-ok" : "bg-[#71717a]"} />
                <span className="min-w-0 flex-1 truncate font-mono text-[15px]">{c.name}</span>
                <span className="tabular w-16 text-right text-[14px] text-muted">{c.state === "running" ? cpuPct(c.cpu) : "stopped"}</span>
                <span className="tabular w-20 text-right text-[14px] text-muted">{c.state === "running" ? bytes(c.mem) : ""}</span>
              </button>
            </li>
          ))}
      </ul>
    </div>
  );
}

function Tile({ icon, title, right, children }: { icon: ReactNode; title: string; right?: string; children: ReactNode }) {
  return (
    <section className="rounded-xl border border-border bg-card p-5">
      <h3 className="mb-2 flex items-center gap-2 text-[14px] font-medium text-muted">
        {icon} {title}
        {right && <span className="ml-auto font-normal">{right}</span>}
      </h3>
      {children}
    </section>
  );
}
