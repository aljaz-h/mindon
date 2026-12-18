import * as HoverCard from "@radix-ui/react-hover-card";
import { Link } from "@tanstack/react-router";
import { Columns2, Copy, Server } from "lucide-react";
import { type ReactNode, useState } from "react";
import { bytes, pct, shortDuration, timeAgo } from "../../lib/format";
import { useContainerSeries } from "../../lib/queries";
import type { ContainerRow } from "../../lib/types";
import { ContainerIcon } from "../ContainerIcon";
import { MiniBars } from "../MiniBars";

/** Hovering a container in the list shows its last hour, state and a few
 * actions. Its history is fetched only while the card is open. */
export function ContainerHoverCard({ c, children, onSplit, now }: { c: ContainerRow; children: ReactNode; onSplit?: () => void; now: number }) {
  const [open, setOpen] = useState(false);
  return (
    <HoverCard.Root openDelay={450} closeDelay={120} open={open} onOpenChange={setOpen}>
      <HoverCard.Trigger asChild>{children}</HoverCard.Trigger>
      <HoverCard.Portal>
        <HoverCard.Content side="right" align="start" sideOffset={10} collisionPadding={12} className="z-50 w-80 rounded-xl border border-border bg-card p-4 shadow-2xl">
          {open && <CardBody c={c} onSplit={onSplit} now={now} />}
        </HoverCard.Content>
      </HoverCard.Portal>
    </HoverCard.Root>
  );
}

function CardBody({ c, onSplit, now }: { c: ContainerRow; onSplit?: () => void; now: number }) {
  const q = useContainerSeries(c.id);
  const running = c.state === "running";
  const rows: [string, string][] = [
    ["Status", c.health ? `${c.state} · ${c.health}` : c.status || c.state],
    ["Created", c.created ? timeAgo(c.created * 1000, now) : "—"],
    ["Uptime", running && c.startedAt ? shortDuration(now / 1000 - c.startedAt) : "—"],
  ];
  return (
    <div className="space-y-3 text-[13px]">
      <div className="flex items-start gap-2.5">
        <ContainerIcon image={c.image} name={c.name} size={22} health={c.health} />
        <div className="min-w-0">
          <p className="truncate font-mono text-[14px] font-semibold">{c.name}</p>
          <p className="truncate font-mono text-[12px] text-muted" title={c.image}>
            {c.image}
          </p>
        </div>
      </div>
      <Meter label="CPU" value={running ? pct(c.cpu, c.cpu < 10 ? 1 : 0) : "—"} values={q.data?.cpu ?? []} color="#60a5fa" />
      <Meter label="Memory" value={running ? bytes(c.mem) : "—"} values={q.data?.mem ?? []} color="#a78bfa" />
      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 border-t border-divider pt-3">
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-muted">{k}</dt>
            <dd className="truncate text-right">{v}</dd>
          </div>
        ))}
      </dl>
      <div className="flex gap-1 border-t border-divider pt-3">
        {onSplit && (
          <button type="button" onClick={onSplit} className="flex items-center gap-1.5 rounded-md px-2 py-1.5 text-muted hover:bg-card-hover hover:text-text">
            <Columns2 size={14} /> Open beside
          </button>
        )}
        <Link to="/servers/$id" params={{ id: c.systemId }} className="flex items-center gap-1.5 rounded-md px-2 py-1.5 text-muted hover:bg-card-hover hover:text-text">
          <Server size={14} /> {c.systemName}
        </Link>
        <button
          type="button"
          onClick={() => navigator.clipboard?.writeText(c.name).catch(() => {})}
          className="ml-auto flex items-center gap-1.5 rounded-md px-2 py-1.5 text-muted hover:bg-card-hover hover:text-text"
          title="Copy the container name"
        >
          <Copy size={14} />
        </button>
      </div>
    </div>
  );
}

function Meter({ label, value, values, color }: { label: string; value: string; values: number[]; color: string }) {
  return (
    <div className="grid grid-cols-[56px_1fr_auto] items-end gap-3">
      <span className="text-muted">{label}</span>
      <MiniBars values={values} color={color} height={20} label={`${label}, last hour`} />
      <span className="tabular w-[64px] text-right font-medium">{value}</span>
    </div>
  );
}
