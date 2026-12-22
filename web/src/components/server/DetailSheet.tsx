import * as Dialog from "@radix-ui/react-dialog";
import { clsx } from "clsx";
import { X } from "lucide-react";
import { useMemo, useState } from "react";
import { bytes, pct, rate } from "../../lib/format";
import { useSystemDetail } from "../../lib/queries";
import type { DetailSeries, RangeName } from "../../lib/types";
import { ChartCard } from "../ChartCard";
import { type ChartSeries, rainbow } from "../TimeChart";

export type DetailKind = "cpu" | "disk" | "net";

const RANGES: { value: RangeName; label: string }[] = [
  { value: "1h", label: "1 hour" },
  { value: "12h", label: "12 hours" },
  { value: "24h", label: "24 hours" },
  { value: "7d", label: "7 days" },
  { value: "30d", label: "30 days" },
];

const titles: Record<DetailKind, string> = { cpu: "CPU", disk: "Disks", net: "Network" };

/** A side panel with the finer charts behind a server chart's ⋯ button. */
export function DetailSheet({ systemId, kind, range: initial, onClose }: { systemId: string; kind: DetailKind | null; range: RangeName; onClose: () => void }) {
  const [range, setRange] = useState<RangeName>(initial);
  return (
    <Dialog.Root open={kind !== null} onOpenChange={(o) => !o && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-40 bg-black/50" />
        <Dialog.Content className="fixed inset-y-0 right-0 z-50 flex w-[min(780px,100vw)] flex-col border-l border-border bg-bg shadow-2xl outline-none">
          <div className="flex items-center gap-3 border-b border-border px-5 py-4">
            <Dialog.Title className="text-[18px] font-semibold">{kind ? titles[kind] : ""}</Dialog.Title>
            <Dialog.Description className="sr-only">Detailed charts</Dialog.Description>
            <label className="ml-auto flex items-center gap-2 text-sm text-muted">
              <span className="sr-only">Time range</span>
              <select
                value={range}
                onChange={(e) => setRange(e.target.value as RangeName)}
                className="h-9 rounded-lg border border-border bg-input px-3 text-[15px] text-text outline-none focus:border-accent"
              >
                {RANGES.map((r) => (
                  <option key={r.value} value={r.value}>
                    {r.label}
                  </option>
                ))}
              </select>
            </label>
            <Dialog.Close className="flex size-9 items-center justify-center rounded-lg text-muted hover:bg-card-hover hover:text-text" aria-label="Close">
              <X size={18} />
            </Dialog.Close>
          </div>
          <div className="min-h-0 flex-1 space-y-5 overflow-y-auto p-5">
            {kind === "cpu" && <CPUDetail systemId={systemId} range={range} />}
            {kind === "disk" && <DiskDetail systemId={systemId} range={range} />}
            {kind === "net" && <NetDetail systemId={systemId} range={range} />}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

function values(d: DetailSeries | undefined, key: string): (number | null)[] {
  return d?.series[key] ?? [];
}

/** Names found in keys like "disk|sda|util" (part 1), in order. */
function names(d: DetailSeries | undefined, prefix: string): string[] {
  const out = new Set<string>();
  for (const k of Object.keys(d?.series ?? {})) if (k.startsWith(prefix)) out.add(k.split("|")[1]);
  return [...out].sort((a, b) => a.localeCompare(b, undefined, { numeric: true }));
}

function Missing() {
  return (
    <p className="rounded-lg border border-border bg-card px-4 py-6 text-center text-sm text-muted">
      No detail data yet. It comes from agents 0.8 and newer, one sample a minute, so give it a minute after updating.
    </p>
  );
}

const cpuStates: { key: string; label: string; color: string }[] = [
  { key: "user", label: "User", color: "#60a5fa" },
  { key: "system", label: "System", color: "#fb923c" },
  { key: "nice", label: "Nice", color: "#e879f9" },
  { key: "iowait", label: "I/O wait", color: "#a78bfa" },
  { key: "irq", label: "IRQ", color: "#38bdf8" },
  { key: "softirq", label: "SoftIRQ", color: "#facc15" },
  { key: "steal", label: "Steal", color: "#f87171" },
  { key: "other", label: "Other (guests)", color: "#a3e635" },
  { key: "idle", label: "Idle", color: "#1f6f5c" },
];

function CPUDetail({ systemId, range }: { systemId: string; range: RangeName }) {
  const q = useSystemDetail(systemId, "cpu", range);
  const d = q.data;
  const cores = names(d, "core|");
  const coreColors = rainbow(cores.length).reverse();
  const common = { ts: d?.ts ?? [], rangeLabel: range, loading: q.isLoading };
  if (d && d.ts.length === 0) return <Missing />;
  const states: ChartSeries[] = cpuStates.filter((s) => d?.series[`cpu|${s.key}`]).map((s) => ({ label: s.label, color: s.color, values: values(d, `cpu|${s.key}`) }));
  return (
    <>
      <ChartCard
        {...common}
        title="CPU time breakdown"
        subtitle="Share of time spent in each state"
        series={states}
        stacked
        range={[0, 100]}
        format={(v) => pct(v, v < 10 ? 1 : 0)}
      />
      {cores.length > 0 && (
        <ChartCard
          {...common}
          title="CPU cores"
          subtitle="Busy time of each core"
          series={cores.map((c, i) => ({ label: `Core ${c}`, color: coreColors[i], values: values(d, `core|${c}`) }))}
          range={[0, 100]}
          format={(v) => pct(v)}
        />
      )}
      <div className="grid gap-5 sm:grid-cols-2">
        {cores.map((c, i) => (
          <ChartCard
            key={c}
            {...common}
            title={`Core ${c}`}
            subtitle="Busy time"
            series={[{ label: `Core ${c}`, color: coreColors[i], values: values(d, `core|${c}`) }]}
            cap={100}
            height={120}
            format={(v) => pct(v)}
          />
        ))}
      </div>
    </>
  );
}

function DiskDetail({ systemId, range }: { systemId: string; range: RangeName }) {
  const q = useSystemDetail(systemId, "disk", range);
  const d = q.data;
  const disks = names(d, "disk|");
  const [picked, setPicked] = useState("");
  const disk = disks.includes(picked) ? picked : (disks[0] ?? "");
  const k = (m: string) => values(d, `disk|${disk}|${m}`);
  const common = { ts: d?.ts ?? [], rangeLabel: range, loading: q.isLoading };
  if (d && d.ts.length === 0) return <Missing />;
  return (
    <>
      {disks.length > 1 && (
        <div role="group" aria-label="Disk" className="flex flex-wrap gap-1.5">
          {disks.map((n) => (
            <button
              key={n}
              type="button"
              aria-pressed={n === disk}
              onClick={() => setPicked(n)}
              className={clsx("h-9 rounded-lg border px-3 font-mono text-sm", n === disk ? "border-[#3f3f46] bg-[#27272a] text-text" : "border-border text-muted hover:text-text")}
            >
              {n}
            </button>
          ))}
        </div>
      )}
      <ChartCard
        {...common}
        title={`I/O · ${disk}`}
        subtitle="Bytes read and written per second"
        series={[
          { label: "Read", color: "#a78bfa", values: k("read") },
          { label: "Write", color: "#fb923c", values: k("write") },
        ]}
        total
        format={rate}
      />
      <ChartCard
        {...common}
        title="I/O utilization"
        cap={100}
        subtitle="Share of time the disk was busy"
        series={[{ label: "Busy", color: "#60a5fa", values: k("util") }]}
        format={(v) => pct(v, v < 10 ? 1 : 0)}
      />
      <ChartCard
        {...common}
        title="I/O time"
        subtitle="Time spent reading and writing; passes 100% when requests overlap"
        series={[
          { label: "Read", color: "#a78bfa", values: k("rtime") },
          { label: "Write", color: "#fb923c", values: k("wtime") },
        ]}
        format={(v) => pct(v, v < 10 ? 1 : 0)}
      />
      <ChartCard
        {...common}
        title="Queue depth"
        subtitle="Average number of requests waiting"
        series={[{ label: "Queue", color: "#2dd4bf", values: k("queue") }]}
        format={(v) => (v < 10 ? v.toFixed(2) : v.toFixed(0))}
      />
      <ChartCard
        {...common}
        title="I/O await"
        subtitle="Average time a request took, waiting included"
        series={[{ label: "Await", color: "#fbbf24", values: k("await") }]}
        format={(v) => `${v < 10 ? v.toFixed(1) : Math.round(v)} ms`}
      />
    </>
  );
}

function NetDetail({ systemId, range }: { systemId: string; range: RangeName }) {
  const q = useSystemDetail(systemId, "net", range);
  const d = q.data;
  const ifaces = names(d, "net|");
  const colors = useMemo(() => (ifaces.length <= 1 ? ["#2dd4bf"] : rainbow(ifaces.length)), [ifaces.length]);
  const per = (m: string): ChartSeries[] => ifaces.map((n, i) => ({ label: n, color: colors[i], values: values(d, `net|${n}|${m}`) }));
  const common = { ts: d?.ts ?? [], rangeLabel: range, loading: q.isLoading };
  if (d && d.ts.length === 0) return <Missing />;
  return (
    <>
      <ChartCard {...common} title="Download" subtitle="Received per interface" series={per("rx")} total={ifaces.length > 1} format={rate} />
      <ChartCard {...common} title="Upload" subtitle="Sent per interface" series={per("tx")} total={ifaces.length > 1} format={rate} />
      <ChartCard {...common} title="Cumulative download" subtitle="Total received since the interface came up" series={per("rxTotal")} format={(v) => bytes(v)} />
      <ChartCard {...common} title="Cumulative upload" subtitle="Total sent since the interface came up" series={per("txTotal")} format={(v) => bytes(v)} />
    </>
  );
}
