import * as Dialog from "@radix-ui/react-dialog";
import * as Menu from "@radix-ui/react-dropdown-menu";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { clsx } from "clsx";
import { Bell, Box, ChevronDown, Copy, History, MoreHorizontal, Pause, Pencil, Play, ScrollText, SlidersHorizontal, Trash2 } from "lucide-react";
import { Children, isValidElement, type ReactElement, type ReactNode, useMemo, useState } from "react";
import { canEdit, canManage, useMe } from "../components/auth";
import { Switch } from "../components/Modal";
import { ChartCard } from "../components/ChartCard";
import { rainbow } from "../components/TimeChart";
import { DiskHealthCard } from "../components/server/DiskHealthCard";
import { DetailSheet, type DetailKind } from "../components/server/DetailSheet";
import { PageHeader } from "../components/PageHeader";
import { Button, Card, CardHeader, Chip, EmptyState, ErrorBox, Pill, Skeleton } from "../components/ui";
import { api } from "../lib/api";
import { bytes, cpuPct, level, longDuration, pct, percentOf, rate, shortDuration, shortKernel, shortOS, timeAgo, version } from "../lib/format";
import { useNow, useStored } from "../lib/hooks";
import { isCrashLooping } from "../lib/live";
import { keys, useHostSeries, useLogSettings, useSystem, useSystemContainerSeries, useSystemDetail } from "../lib/queries";
import type { Gpu, HostSeries, LiveContainer, RangeName, SystemDetail } from "../lib/types";
import { EventFeed } from "./Overview";

const RANGES: readonly RangeName[] = ["1h", "12h", "24h", "7d", "30d"];

const rangeNames: Record<RangeName, string> = { "1h": "1 hour", "12h": "12 hours", "24h": "24 hours", "7d": "7 days", "30d": "30 days" };

function RangePicker({ value, onChange }: { value: RangeName; onChange: (r: RangeName) => void }) {
  return (
    <label className="relative flex h-12 items-center">
      <span className="sr-only">Time range</span>
      <History size={16} className="pointer-events-none absolute left-3.5 text-muted" aria-hidden />
      <select
        value={value}
        onChange={(e) => onChange(e.target.value as RangeName)}
        className="h-12 appearance-none rounded-xl border border-border bg-card pl-10 pr-10 text-[15px] font-medium outline-none hover:border-[#2a2a30] focus:border-accent"
      >
        {RANGES.map((r) => (
          <option key={r} value={r}>
            {rangeNames[r]}
          </option>
        ))}
      </select>
      <ChevronDown size={16} className="pointer-events-none absolute right-3.5 text-muted" aria-hidden />
    </label>
  );
}

const menuItem = "flex cursor-pointer items-center gap-2.5 rounded-md px-3 py-2 text-sm outline-none data-[highlighted]:bg-[#1f1f24]";

/** Display (all charts, or one per tab) and chart width, saved per browser. */
function LayoutMenu({ layout, onChange }: { layout: ChartsLayout; onChange: (l: ChartsLayout) => void }) {
  const radio = "flex cursor-pointer items-center gap-2.5 rounded-md py-2 pl-3 pr-4 text-sm outline-none data-[highlighted]:bg-[#1f1f24]";
  const dot = (on: boolean) => <span className={clsx("size-1.5 rounded-full", on ? "bg-text" : "bg-transparent")} aria-hidden />;
  return (
    <Menu.Root>
      <Menu.Trigger asChild>
        <Button className="h-12 w-12 px-0" aria-label="Chart layout">
          <SlidersHorizontal size={17} />
        </Button>
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content align="end" sideOffset={6} className="z-50 min-w-48 rounded-lg border border-border bg-card p-1 shadow-xl">
          <Menu.Label className="px-3 pb-1 pt-2 text-[13px] font-semibold">Display</Menu.Label>
          <Menu.RadioGroup value={layout.display} onValueChange={(v) => onChange({ ...layout, display: v as ChartsLayout["display"] })}>
            <Menu.RadioItem value="all" className={radio}>
              {dot(layout.display === "all")} All charts
            </Menu.RadioItem>
            <Menu.RadioItem value="tabs" className={radio}>
              {dot(layout.display === "tabs")} Tabs
            </Menu.RadioItem>
          </Menu.RadioGroup>
          <Menu.Separator className="my-1 h-px bg-divider" />
          <Menu.Label className="px-3 pb-1 pt-2 text-[13px] font-semibold">Chart width</Menu.Label>
          <Menu.RadioGroup value={layout.width} onValueChange={(v) => onChange({ ...layout, width: v as ChartsLayout["width"] })}>
            <Menu.RadioItem value="grid" className={radio} disabled={layout.display === "tabs"}>
              {dot(layout.width === "grid")} Two columns
            </Menu.RadioItem>
            <Menu.RadioItem value="full" className={radio} disabled={layout.display === "tabs"}>
              {dot(layout.width === "full")} Full width
            </Menu.RadioItem>
          </Menu.RadioGroup>
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  );
}

function StatusPills({ d }: { d: SystemDetail }) {
  const pills: ReactNode[] = [];
  if (d.paused) pills.push(<Pill key="p" tone="neutral">Paused</Pill>);
  else if (d.status === "online") pills.push(<Pill key="s" tone="ok"><span className="size-2 rounded-full bg-ok" />Online</Pill>);
  else if (d.status === "offline") pills.push(<Pill key="s" tone="neutral">Offline · seen {timeAgo(d.lastSeenAt)}</Pill>);
  else pills.push(<Pill key="s" tone="warn">Waiting for agent</Pill>);
  const h = d.status === "online" ? d.host : null;
  if (h) {
    if (percentOf(h.memUsed, h.memTotal) >= 90) pills.push(<Pill key="m" tone="bad">Memory alert</Pill>);
    const disk = Math.max(0, ...(h.disks ?? []).map((x) => percentOf(x.used, x.total)));
    if (disk >= 90) pills.push(<Pill key="d" tone="bad">Disk almost full</Pill>);
    if ((h.tempMax ?? 0) >= 85) pills.push(<Pill key="t" tone="warn">Running hot</Pill>);
  }
  if (d.containers.restarting > 0) pills.push(<Pill key="r" tone="warn">{d.containers.restarting} restarting</Pill>);
  return <>{pills}</>;
}

function Chips({ d }: { d: SystemDetail }) {
  const uptime = d.host?.uptime ?? (d.bootTime ? Date.now() / 1000 - d.bootTime : 0);
  const chips = [
    d.ip,
    d.os && `${shortOS(d.os)}${d.kernel ? ` · kernel ${shortKernel(d.kernel)}` : ""}`,
    d.cpuModel && `${d.cpuModel.replace(/\(R\)|\(TM\)|CPU|Processor/g, "").replace(/\s+/g, " ").trim()}${d.cores ? ` · ${d.cores} cores` : ""}`,
    d.ramBytes > 0 && `${bytes(d.ramBytes)} RAM`,
    uptime > 0 && d.status === "online" && `Up ${longDuration(uptime)}`,
    d.agentVersion && `Agent ${version(d.agentVersion)}`,
  ].filter(Boolean) as string[];
  return (
    <div className="mt-4 flex flex-wrap gap-2.5">
      {chips.map((c) => (
        <Chip key={c}>{c}</Chip>
      ))}
    </div>
  );
}

export interface ChartsLayout {
  display: "all" | "tabs";
  width: "grid" | "full";
}

const containerChartTitles = { cpu: "Docker CPU", mem: "Docker memory", net: "Docker network I/O" } as const;

/** Lays the charts out in two columns or full width, all at once or one per
 * tab (each tab named after its chart's title). */
function ChartLayout({ layout, children }: { layout: ChartsLayout; children: ReactNode }) {
  const items = Children.toArray(children).filter(isValidElement) as ReactElement<{ title?: string; kind?: keyof typeof containerChartTitles }>[];
  const label = (el: (typeof items)[number]) => el.props.title ?? (el.props.kind ? containerChartTitles[el.props.kind] : "Chart");
  const [tab, setTab] = useState(0);
  if (layout.display === "tabs") {
    const i = Math.min(tab, items.length - 1);
    return (
      <div>
        <div role="tablist" aria-label="Charts" className="tab-strip mb-5">
          {items.map((el, j) => (
            <button
              key={j}
              type="button"
              role="tab"
              aria-selected={i === j}
              onClick={() => setTab(j)}
              className={clsx("shrink-0 whitespace-nowrap border-b-2 px-4 py-2.5 text-[15px]", i === j ? "border-accent font-medium text-text" : "border-transparent text-muted hover:text-text")}
            >
              {label(el)}
            </button>
          ))}
        </div>
        <div role="tabpanel">{items[i]}</div>
      </div>
    );
  }
  return <div className={clsx("grid grid-cols-1 gap-6", layout.width === "grid" && "xl:grid-cols-2")}>{items}</div>;
}

function Charts({ d, series, range, loading, layout }: { d: SystemDetail; series: HostSeries | undefined; range: RangeName; loading: boolean; layout: ChartsLayout }) {
  const s = series;
  const derived = useMemo(() => {
    if (!s) return null;
    const cache = s.memCache ?? [];
    return {
      memPct: s.memUsed.map((u, i) => percentOf(u, s.memTotal[i])),
      diskPct: s.diskUsed.map((u, i) => percentOf(u, s.diskTotal[i])),
      tempMax: s.temp.reduce<number | null>((m, v) => (v != null && (m == null || v > m) ? v : m), null),
      hasCache: cache.some((v) => v > 0),
      memTop: Math.max(0, ...s.memTotal),
      diskTop: Math.max(0, ...s.diskTotal),
    };
  }, [s]);
  const h = d.status === "online" ? d.host : null;
  const ts = s?.ts ?? [];
  const memPct = h ? percentOf(h.memUsed, h.memTotal) : derived?.memPct.at(-1);
  const memAlert = memPct != null && level(memPct) === "bad";
  const diskUsed = (d.disks ?? []).reduce((a, x) => a + x.used, 0);
  const diskTotal = (d.disks ?? []).reduce((a, x) => a + x.total, 0);
  const mounts = (d.disks ?? []).map((x) => x.mount);
  const mountText = mounts.length <= 2 ? mounts.join(" and ") : `${mounts.length} filesystems`;
  const common = { ts, rangeLabel: range, loading: loading && !s };
  const hasContainers = (d.containerList ?? []).length > 0;
  const [detail, setDetail] = useState<DetailKind | null>(null);
  const fs = useSystemDetail(d.id, "fs", range);
  const gpu = useSystemDetail(d.id, "gpu", range);
  const gpuChart = (key: string, title: string, subtitle: string, format: (v: number) => string, live: (g: Gpu) => number | undefined, opts: { cap?: number; range?: [number, number] } = {}) => {
    const ids = Object.keys(gpu.data?.series ?? {}).filter((k) => k.startsWith("gpu|") && k.endsWith(`|${key}`)).sort();
    if (ids.length === 0) return null;
    const colors = ids.length === 1 ? ["#4ade80"] : rainbow(ids.length);
    const nameOf = (id: string) => h?.gpus?.find((g) => String(g.index) === id)?.name;
    const vals = (h?.gpus ?? []).map(live).filter((v): v is number => v != null);
    return (
      <ChartCard
        key={`gpu-${key}`}
        ts={gpu.data!.ts}
        rangeLabel={range}
        title={title}
        subtitle={ids.length === 1 ? (nameOf(ids[0].split("|")[1]) ?? "NVIDIA GPU") : subtitle}
        series={ids.map((k, i) => {
          const id = k.split("|")[1];
          return { label: ids.length === 1 ? title : `${id}: ${nameOf(id) ?? "GPU"}`, color: colors[i], values: gpu.data!.series[k] };
        })}
        current={vals.length ? Math.max(...vals) : null}
        format={format}
        {...opts}
      />
    );
  };
  const vram = Math.max(0, ...(h?.gpus ?? []).map((g) => g.memTotal));
  const mounts2 = useMemo(() => {
    const out = new Set<string>();
    for (const k of Object.keys(fs.data?.series ?? {})) if (k.startsWith("fs|")) out.add(k.split("|")[1]);
    return [...out].sort();
  }, [fs.data]);

  const memSeries = s
    ? [
        { label: "Used", color: memAlert ? "#f87171" : "#a78bfa", values: s.memUsed },
        ...(derived?.hasCache ? [{ label: "Cache / buffers", color: "#5b5390", values: s.memCache ?? [] }] : []),
      ]
    : [];

  return (
    <>
    <ChartLayout layout={layout}>
      <ChartCard
        {...common}
        title="CPU usage"
        cap={100}
        onDetails={() => setDetail("cpu")}
        subtitle={d.cores ? `Average across ${d.cores} cores` : "All cores"}
        series={[{ label: "CPU", color: "#60a5fa", values: s?.cpu ?? [] }]}
        current={h?.cpu ?? s?.cpu.at(-1)}
        format={(v) => pct(v)}
      />
      {hasContainers && <ContainerChart systemId={d.id} range={range} kind="cpu" />}
      <ChartCard
        {...common}
        title="Memory"
        subtitle={h ? `${bytes(h.memUsed)} used of ${bytes(h.memTotal)}${h.memCache ? ` · ${bytes(h.memCache)} cache` : ""}` : "Used memory"}
        series={memSeries}
        stacked
        total={derived?.hasCache}
        valueClass={memAlert ? "text-bad" : undefined}
        range={derived?.memTop ? [0, derived.memTop] : "auto"}
        current={memPct}
        formatCurrent={(v) => pct(v)}
        format={(v) => bytes(v)}
      />
      {hasContainers && <ContainerChart systemId={d.id} range={range} kind="mem" />}
      <ChartCard
        {...common}
        title="Disk I/O"
        onDetails={() => setDetail("disk")}
        subtitle="All devices"
        series={[
          { label: "Read", color: "#a78bfa", values: s?.diskRead ?? [] },
          { label: "Write", color: "#fb923c", values: s?.diskWrite ?? [] },
        ]}
        total
        current={h ? h.diskRead + h.diskWrite : s ? (s.diskRead.at(-1) ?? 0) + (s.diskWrite.at(-1) ?? 0) : null}
        format={rate}
      />
      <ChartCard
        {...common}
        title="Network"
        onDetails={() => setDetail("net")}
        subtitle="All interfaces"
        series={[
          { label: "Received", color: "#2dd4bf", values: s?.netRx ?? [] },
          { label: "Sent", color: "#f472b6", values: s?.netTx ?? [] },
        ]}
        total
        current={h ? h.netRx + h.netTx : s ? (s.netRx.at(-1) ?? 0) + (s.netTx.at(-1) ?? 0) : null}
        format={rate}
      />
      {hasContainers && <ContainerChart systemId={d.id} range={range} kind="net" />}
      <ChartCard
        {...common}
        title="Temperature"
        subtitle={derived?.tempMax != null ? `Hottest sensor · max ${Math.round(derived.tempMax)}°C` : "Hottest sensor"}
        series={[{ label: "Hottest sensor", color: "#fbbf24", values: s?.temp ?? [] }]}
        current={h?.tempMax ?? s?.temp.at(-1) ?? null}
        format={(v) => `${Math.round(v)}°C`}
        empty="No temperature sensors found on this machine"
      />
      {gpuChart("util", "GPU usage", "Busiest card shown", (v) => pct(v), (g) => g.util, { cap: 100 })}
      {gpuChart("mem", "GPU memory", "Fullest card shown", (v) => bytes(v), (g) => g.memUsed, vram ? { range: [0, vram] } : {})}
      {gpuChart("temp", "GPU temperature", "Hottest card shown", (v) => `${Math.round(v)}°C`, (g) => g.temp)}
      {gpuChart("power", "GPU power", "Hungriest card shown", (v) => `${Math.round(v)} W`, (g) => g.power)}
      {mounts2.length > 0 && fs.data
        ? mounts2.map((m) => {
            const used = fs.data!.series[`fs|${m}|used`] ?? [];
            const total = Math.max(0, ...(fs.data!.series[`fs|${m}|total`] ?? []).map((v) => v ?? 0));
            const live = (d.disks ?? []).find((x) => x.mount === m);
            return (
              <ChartCard
                key={m}
                ts={fs.data!.ts}
                rangeLabel={range}
                title={mounts2.length > 1 ? `Disk usage · ${m}` : "Disk usage"}
                subtitle={live ? `${bytes(live.used)} of ${bytes(live.total)} used` : m}
                series={[{ label: m, color: "#93c5fd", values: used }]}
                range={total ? [0, total] : "auto"}
                current={live ? percentOf(live.used, live.total) : null}
                formatCurrent={(v) => pct(v)}
                format={(v) => bytes(v)}
              />
            );
          })
        : (
          <ChartCard
            {...common}
            title="Disk usage"
            subtitle={diskTotal ? `${mountText} · ${bytes(diskUsed)} of ${bytes(diskTotal)}` : "All filesystems"}
            series={[{ label: "Used", color: "#93c5fd", values: s?.diskUsed ?? [] }]}
            range={derived?.diskTop ? [0, derived.diskTop] : "auto"}
            current={diskTotal ? percentOf(diskUsed, diskTotal) : derived?.diskPct.at(-1)}
            formatCurrent={(v) => pct(v)}
            format={(v) => bytes(v)}
          />
        )}
    </ChartLayout>
      <DetailSheet key={detail ?? "none"} systemId={d.id} kind={detail} range={range} onClose={() => setDetail(null)} />
    </>
  );
}

/** Every container's CPU or memory stacked, biggest on top, with a filter. */
function ContainerChart({ systemId, range, kind }: { systemId: string; range: RangeName; kind: "cpu" | "mem" | "net" }) {
  const q = useSystemContainerSeries(systemId, range);
  const [filter, setFilter] = useState("");
  const { series, totalNow } = useMemo(() => {
    const list = (q.data?.containers ?? [])
      .filter((c) => !filter || c.name.toLowerCase().includes(filter.toLowerCase()))
      .map((c) => {
        const values = kind === "cpu" ? c.cpu : kind === "mem" ? c.mem : (c.net ?? []);
        let sum = 0;
        let n = 0;
        for (const v of values) if (v != null) (sum += v), n++;
        return { name: c.name, values, avg: n ? sum / n : 0 };
      })
      .filter((c) => c.avg > 0)
      // Smallest at the bottom, so the busiest sit on top.
      .sort((a, b) => a.avg - b.avg);
    const colors = rainbow(list.length);
    const out = list.map((c, i) => ({ label: c.name, color: colors[list.length - 1 - i], values: c.values }));
    const last = out.reduce((n, sr) => n + (sr.values.at(-1) ?? 0), 0);
    return { series: out, totalNow: last };
  }, [q.data, filter, kind]);
  const title = kind === "cpu" ? "Docker CPU" : kind === "mem" ? "Docker memory" : "Docker network I/O";
  return (
    <ChartCard
      title={title}
      subtitle={
        kind === "cpu" ? `All containers · ${pct(totalNow, 1)} now` : kind === "mem" ? `All containers · ${bytes(totalNow)} now` : `All containers, in and out · ${rate(totalNow)} now`
      }
      ts={q.data?.ts ?? []}
      series={series}
      stacked
      total
      rangeLabel={range}
      loading={q.isLoading}
      format={kind === "cpu" ? (v) => pct(v, v < 10 ? 1 : 0) : kind === "mem" ? (v) => bytes(v) : rate}
      empty={filter ? `No container matches “${filter}”` : "No container data for this range yet"}
      right={
        <>
          <label htmlFor={`filter-${kind}`} className="sr-only">
            Filter {title} by container
          </label>
          <input
            id={`filter-${kind}`}
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            placeholder="Filter…"
            className="h-9 w-32 shrink-0 rounded-lg border border-border bg-input px-3 text-sm outline-none placeholder:text-[#8b8b94] focus:border-accent sm:w-40"
          />
        </>
      }
    />
  );
}

export function ContainerStatus({ c, now }: { c: LiveContainer; now: number }) {
  if (isCrashLooping(c, now)) return <Pill tone="warn">Restarting ×{c.restartCount}</Pill>;
  if (c.health === "unhealthy") return <Pill tone="bad">Unhealthy</Pill>;
  if (c.state === "running") {
    const up = c.startedAt ? shortDuration(now / 1000 - c.startedAt) : "";
    return <Pill tone="ok">Running{up && ` · ${up}`}</Pill>;
  }
  if (c.state === "paused") return <Pill tone="neutral">Paused</Pill>;
  const m = /^(Exited \(\d+\))/.exec(c.status);
  return <Pill tone="neutral">{m ? m[1] : c.state || "Stopped"}</Pill>;
}

type SortKey = "name" | "cpu" | "mem" | "net";

export function MemCell({ c, hostRam }: { c: LiveContainer; hostRam: number }) {
  if (c.state !== "running") return <span className="text-muted">—</span>;
  const limited = c.memLimit > 0 && (hostRam === 0 || c.memLimit < hostRam * 0.95);
  if (!limited) return <>{bytes(c.mem)}</>;
  const p = percentOf(c.mem, c.memLimit);
  return <span className={clsx(p >= 90 && "text-bad", p >= 75 && p < 90 && "text-warn")}>{`${(c.mem / 2 ** 30).toFixed(1)} / ${bytes(c.memLimit)}`}</span>;
}

function copy(text: string) {
  navigator.clipboard?.writeText(text).catch(() => {});
}


function ContainersCard({ d, now }: { d: SystemDetail; now: number }) {
  const me = useMe();
  const qc = useQueryClient();
  const setStorage = async (id: number, mode: string) => {
    await api(`/api/containers/${id}`, { method: "PATCH", body: { logStorage: mode } }).catch(() => {});
    qc.invalidateQueries({ queryKey: keys.system(d.id) });
    qc.invalidateQueries({ queryKey: keys.container(id) });
  };
  const [sort, setSort] = useState<{ key: SortKey; desc: boolean }>({ key: "mem", desc: true });
  const list = useMemo(() => {
    const val = (c: LiveContainer): number | string =>
      sort.key === "name" ? c.name : sort.key === "cpu" ? c.cpu : sort.key === "mem" ? c.mem : c.netRx + c.netTx;
    return [...d.containerList].sort((a, b) => {
      const x = val(a);
      const y = val(b);
      const r = typeof x === "string" ? x.localeCompare(y as string) : (x as number) - (y as number);
      return sort.desc ? -r : r;
    });
  }, [d.containerList, sort]);
  const sortLabel = { name: "name", cpu: "CPU", mem: "memory", net: "network" }[sort.key];
  const head = (key: SortKey | null, label: string) => (
    <th className="whitespace-nowrap px-5 py-4 text-left text-[15px] font-normal text-muted" aria-sort={key && sort.key === key ? (sort.desc ? "descending" : "ascending") : undefined}>
      {key ? (
        <button type="button" className="hover:text-text" onClick={() => setSort((s) => ({ key, desc: s.key === key ? !s.desc : key !== "name" }))}>
          {label}
          {sort.key === key && <span aria-hidden="true">{sort.desc ? " ↓" : " ↑"}</span>}
        </button>
      ) : (
        label
      )}
    </th>
  );

  return (
    <Card className="mt-8">
      <CardHeader
        title={
          <>
            Containers <span className="font-normal text-muted">{d.containerList.length}</span>
          </>
        }
        right={d.containerList.length > 0 && `Sorted by ${sortLabel}`}
      />
      {d.containerList.length === 0 ? (
        <EmptyState icon={<Box size={28} />} title={d.hasDocker ? "No containers on this server" : "Docker not detected"}>
          {d.hasDocker
            ? "Containers appear here as soon as they are created."
            : "Mount /var/run/docker.sock (read-only) into the agent to see containers. Podman's Docker-compatible socket works too."}
        </EmptyState>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full min-w-[900px] border-collapse">
            <thead>
              <tr className="whitespace-nowrap">
                {head("name", "Name")}
                {head(null, "Image")}
                {head(null, "Status")}
                {head("cpu", "CPU")}
                {head("mem", "Memory")}
                {head("net", "Net I/O")}
                {head(null, "Actions")}
              </tr>
            </thead>
            <tbody>
              {list.map((c) => (
                <tr key={c.id || c.name} className="whitespace-nowrap border-t border-divider hover:bg-card-hover">
                  <td className="px-5 py-4 font-mono text-[15px] font-semibold">
                    {c.id ? (
                      <Link to="/logs" search={{ c: String(c.id) }} className="hover:underline" title={`Logs of ${c.name}`}>
                        {c.name}
                      </Link>
                    ) : (
                      c.name
                    )}
                  </td>
                  <td className="max-w-[320px] truncate px-5 py-4 font-mono text-[14px] text-muted" title={c.image}>
                    {c.image}
                  </td>
                  <td className="px-5 py-4">
                    <ContainerStatus c={c} now={now} />
                  </td>
                  <td className="tabular px-5 py-4">{c.state === "running" ? cpuPct(c.cpu) : <span className="text-muted">—</span>}</td>
                  <td className="tabular px-5 py-4">
                    <MemCell c={c} hostRam={d.ramBytes} />
                  </td>
                  <td className="tabular px-5 py-4 text-muted">{c.state === "running" ? rate(c.netRx + c.netTx) : "—"}</td>
                  <td className="px-5 py-3">
                    <div className="flex items-center gap-2">
                      {c.id > 0 && (
                        <Link to="/logs" search={{ c: String(c.id) }} className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-border bg-[#18181b] px-3 text-sm hover:bg-[#202024]">
                          <ScrollText size={15} /> Logs
                        </Link>
                      )}
                      <Menu.Root>
                        <Menu.Trigger asChild>
                          <Button size="sm" aria-label={`More actions for ${c.name}`}>
                            <MoreHorizontal size={16} />
                          </Button>
                        </Menu.Trigger>
                        <Menu.Portal>
                          <Menu.Content align="end" sideOffset={6} className="z-50 min-w-56 rounded-lg border border-border bg-card p-1 shadow-xl">
                            <Menu.Item className={menuItem} onSelect={() => copy(c.dockerId)}>
                              Copy container ID
                            </Menu.Item>
                            <Menu.Item className={menuItem} onSelect={() => copy(c.image)}>
                              Copy image name
                            </Menu.Item>
                            {canEdit(me.data) && c.id > 0 && (
                              <>
                                <Menu.Separator className="my-1 h-px bg-border" />
                                <Menu.Label className="px-3 py-1 text-xs text-muted">Store logs</Menu.Label>
                                <Menu.RadioGroup value={d.logOverrides[c.name] ?? "inherit"} onValueChange={(v) => setStorage(c.id, v)}>
                                  {[
                                    ["inherit", `Like the server (${d.logStorage ? "on" : "off"})`],
                                    ["on", "Always"],
                                    ["off", "Never"],
                                  ].map(([v, label]) => (
                                    <Menu.RadioItem key={v} value={v} className={`${menuItem} flex items-center gap-2`}>
                                      <span className="w-3">
                                        <Menu.ItemIndicator>✓</Menu.ItemIndicator>
                                      </span>
                                      {label}
                                    </Menu.RadioItem>
                                  ))}
                                </Menu.RadioGroup>
                              </>
                            )}
                          </Menu.Content>
                        </Menu.Portal>
                      </Menu.Root>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

function SettingsCard({ d }: { d: SystemDetail }) {
  const me = useMe();
  const qc = useQueryClient();
  const logSettings = useLogSettings();
  const [error, setError] = useState("");
  const admin = canManage(me.data);
  const features = d.agentFeatures ?? [];
  const agentRefuses = d.agentVersion !== "" && !features.includes("actions");
  async function save(body: { actionsEnabled?: boolean; logStorage?: boolean }) {
    setError("");
    try {
      await api(`/api/systems/${d.id}/settings`, { method: "PUT", body });
      qc.invalidateQueries({ queryKey: keys.system(d.id) });
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not save");
    }
  }
  return (
    <Card className="mt-8">
      <CardHeader title="Settings" right={!admin && "Only admins can change these"} />
      <div className="grid gap-6 px-6 pb-6 md:grid-cols-2">
        <Switch
          checked={d.actionsEnabled}
          disabled={!admin}
          onChange={(v) => save({ actionsEnabled: v })}
          label="Container actions and shell"
          hint={
            agentRefuses
              ? "The agent on this server refuses actions (it runs with DISABLE_ACTIONS, or needs an update)."
              : "Lets admins start, stop, restart, update and remove containers and open a shell. Every action is written to the audit log."
          }
        />
        <Switch
          checked={d.logStorage}
          disabled={!admin}
          onChange={(v) => save({ logStorage: v })}
          label="Store logs"
          hint={`Keeps every container's logs for ${logSettings.data?.retentionDays ?? 7} days so they can be searched and downloaded later. Single containers can opt in or out from their menu below.`}
        />
      </div>
      {error && (
        <p role="alert" className="px-6 pb-4 text-sm text-bad">
          {error}
        </p>
      )}
    </Card>
  );
}

function RenameDialog({ d, open, onOpenChange }: { d: SystemDetail; open: boolean; onOpenChange: (o: boolean) => void }) {
  const qc = useQueryClient();
  const [name, setName] = useState(d.name);
  const [tags, setTags] = useState(d.tags);
  const [error, setError] = useState("");
  async function save(e: React.FormEvent) {
    e.preventDefault();
    try {
      await api(`/api/systems/${d.id}`, { method: "PATCH", body: { name, tags } });
      qc.invalidateQueries({ queryKey: keys.system(d.id) });
      onOpenChange(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    }
  }
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-40 bg-black/70" />
        <Dialog.Content className="fixed left-1/2 top-1/2 z-50 w-[min(480px,92vw)] -translate-x-1/2 -translate-y-1/2 rounded-xl border border-border bg-card p-6">
          <Dialog.Title className="text-xl font-semibold">Edit server</Dialog.Title>
          <Dialog.Description className="mt-1 text-sm text-muted">The agent keeps working; only the name in Mindon changes.</Dialog.Description>
          <form onSubmit={save} className="mt-5 space-y-4">
            <label className="block">
              <span className="text-sm">Name</span>
              <input required maxLength={64} value={name} onChange={(e) => setName(e.target.value)} className="mt-1 h-11 w-full rounded-lg border border-border bg-input px-3 outline-none focus:border-accent" />
            </label>
            <label className="block">
              <span className="text-sm">Tags</span>
              <input value={tags} onChange={(e) => setTags(e.target.value)} className="mt-1 h-11 w-full rounded-lg border border-border bg-input px-3 outline-none focus:border-accent" />
            </label>
            {error && <p className="text-sm text-bad" role="alert">{error}</p>}
            <div className="flex justify-end gap-3">
              <Dialog.Close asChild>
                <Button variant="ghost">Cancel</Button>
              </Dialog.Close>
              <Button type="submit" variant="primary">Save</Button>
            </div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

function RemoveDialog({ d, open, onOpenChange }: { d: SystemDetail; open: boolean; onOpenChange: (o: boolean) => void }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function remove() {
    setBusy(true);
    try {
      await api(`/api/systems/${d.id}`, { method: "DELETE" });
      qc.invalidateQueries();
      navigate({ to: "/servers" });
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not remove");
      setBusy(false);
    }
  }
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-40 bg-black/70" />
        <Dialog.Content className="fixed left-1/2 top-1/2 z-50 w-[min(480px,92vw)] -translate-x-1/2 -translate-y-1/2 rounded-xl border border-border bg-card p-6">
          <Dialog.Title className="text-xl font-semibold">Remove {d.name}?</Dialog.Title>
          <Dialog.Description className="mt-2 text-[15px] text-muted">
            This deletes its metrics history and revokes its agent key, so the agent is disconnected and cannot reconnect. Uninstall the agent on the machine afterwards.
          </Dialog.Description>
          {error && <p className="mt-3 text-sm text-bad" role="alert">{error}</p>}
          <div className="mt-6 flex justify-end gap-3">
            <Dialog.Close asChild>
              <Button variant="ghost">Cancel</Button>
            </Dialog.Close>
            <Button variant="danger" onClick={remove} disabled={busy}>
              {busy ? "Removing…" : "Remove server"}
            </Button>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

export function ServerDetailPage() {
  const { id } = useParams({ from: "/servers/$id" });
  const q = useSystem(id);
  const [range, setRange] = useStored<RangeName>("mindon.range", "24h", RANGES);
  const series = useHostSeries(id, range);
  const now = useNow();
  const me = useMe();
  const [renaming, setRenaming] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [display, setDisplay] = useStored<ChartsLayout["display"]>("mindon.chartsDisplay", "all", ["all", "tabs"]);
  const [width, setWidth] = useStored<ChartsLayout["width"]>("mindon.chartsWidth", "grid", ["grid", "full"]);
  const qc = useQueryClient();
  const [menuError, setMenuError] = useState("");
  const d = q.data;

  if (q.error) {
    return (
      <>
        <PageHeader title="Server" actions={false} breadcrumb={<Link to="/servers" className="hover:text-text">Servers</Link>} />
        <ErrorBox error={q.error} />
      </>
    );
  }
  if (!d) {
    return (
      <div className="space-y-6">
        <Skeleton className="h-10 w-72" />
        <Skeleton className="h-8 w-[600px] max-w-full" />
        <div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
          {[0, 1, 2, 3].map((i) => (
            <Skeleton key={i} className="h-[260px]" />
          ))}
        </div>
      </div>
    );
  }

  return (
    <>
      <div className="mb-8 flex flex-col gap-5 lg:flex-row lg:items-start lg:justify-between lg:gap-6">
        <div className="min-w-0 flex-1">
          <nav aria-label="Breadcrumb" className="mb-3 text-[15px] text-muted">
            <Link to="/servers" className="hover:text-text">
              Servers
            </Link>{" "}
            / <span className="text-text">{d.name}</span>
          </nav>
          <div className="flex flex-wrap items-center gap-3">
            <h1 className="text-[34px] font-semibold leading-tight tracking-tight">{d.name}</h1>
            <StatusPills d={d} />
          </div>
          <Chips d={d} />
        </div>
        <div className="flex shrink-0 items-center gap-3">
          <RangePicker value={range} onChange={setRange} />
          <LayoutMenu
            layout={{ display, width }}
            onChange={(l) => {
              setDisplay(l.display);
              setWidth(l.width);
            }}
          />
          <Menu.Root>
            <Menu.Trigger asChild>
              <Button className="h-12 w-12 px-0" aria-label="Server actions">
                <MoreHorizontal size={18} />
              </Button>
            </Menu.Trigger>
            <Menu.Portal>
              <Menu.Content align="end" sideOffset={6} className="z-50 min-w-52 rounded-lg border border-border bg-card p-1 shadow-xl">
                <Menu.Item asChild className={menuItem}>
                  <Link to="/incidents" search={{ tab: "rules" }}>
                    <Bell size={15} /> Alerts
                  </Link>
                </Menu.Item>
                {canManage(me.data) && (
                  <>
                    <Menu.Item className={menuItem} onSelect={() => setRenaming(true)}>
                      <Pencil size={15} /> Edit
                    </Menu.Item>
                    <Menu.Item
                      className={menuItem}
                      onSelect={async () => {
                        setMenuError("");
                        try {
                          await api(`/api/systems/${d.id}/settings`, { method: "PUT", body: { paused: !d.paused } });
                          qc.invalidateQueries({ queryKey: keys.system(d.id) });
                          qc.invalidateQueries({ queryKey: keys.overview });
                        } catch (e) {
                          setMenuError(e instanceof Error ? e.message : "Could not save");
                        }
                      }}
                    >
                      {d.paused ? <Play size={15} /> : <Pause size={15} />} {d.paused ? "Resume" : "Pause"}
                    </Menu.Item>
                  </>
                )}
                <Menu.Item className={menuItem} onSelect={() => copy(d.name)}>
                  <Copy size={15} /> Copy name
                </Menu.Item>
                <Menu.Item className={menuItem} onSelect={() => copy(d.ip || d.hostname)} disabled={!d.ip && !d.hostname}>
                  <Copy size={15} /> Copy host
                </Menu.Item>
                {canManage(me.data) && !d.isLocal && (
                  <>
                    <Menu.Separator className="my-1 h-px bg-divider" />
                    <Menu.Item className={clsx(menuItem, "text-bad")} onSelect={() => setRemoving(true)}>
                      <Trash2 size={15} /> Delete
                    </Menu.Item>
                  </>
                )}
              </Menu.Content>
            </Menu.Portal>
          </Menu.Root>
        </div>
      </div>
      {menuError && <ErrorBox error={new Error(menuError)} />}
      {d.paused && (
        <p className="mb-6 rounded-lg border border-border bg-card px-4 py-3 text-sm text-muted">
          This server is paused: its agent stays connected, but nothing it sends is stored and no alert rules look at it. Resume it from the ⋯ menu.
        </p>
      )}

      {d.status === "pending" ? (
        <Card>
          <EmptyState title="Waiting for the agent to connect">
            Run the install command from "Add server" on the machine. Tokens expire after one hour; if it expired, remove this server and add it again.
          </EmptyState>
        </Card>
      ) : (
        <>
          <Charts d={d} series={series.data} range={range} loading={series.isLoading} layout={{ display, width }} />
          {(d.host?.diskHealth?.length ?? 0) > 0 && <DiskHealthCard disks={d.host!.diskHealth!} now={now} />}
          <ContainersCard d={d} now={now} />
          <Card className="mt-8">
            <CardHeader title="Recent events" />
            <EventFeed events={d.events} now={now} />
          </Card>
          {d.hasDocker && <SettingsCard d={d} />}
        </>
      )}
      {renaming && <RenameDialog d={d} open onOpenChange={setRenaming} />}
      {removing && <RemoveDialog d={d} open onOpenChange={setRemoving} />}
    </>
  );
}
