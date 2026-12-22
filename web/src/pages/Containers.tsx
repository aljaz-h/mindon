import { Link } from "@tanstack/react-router";
import { clsx } from "clsx";
import { ArrowDown, ArrowUp, Box, ChevronRight } from "lucide-react";
import { useMemo, useState } from "react";
import { PageHeader } from "../components/PageHeader";
import { Card, EmptyState, ErrorBox, Pill, Skeleton } from "../components/ui";
import { t } from "../i18n";
import { bytes, clock, cpuPct, pct, rate } from "../lib/format";
import { useNow, useStored } from "../lib/hooks";
import { useContainers, useImageUpdates, useOverview } from "../lib/queries";
import { byContainer, effectiveStatus } from "../lib/updates";
import type { ContainerRow } from "../lib/types";
import { fuzzy } from "../lib/fuzzy";
import { groupStacks, loadCollapsed, saveCollapsed, stackSearchText, type Stack } from "../lib/stacks";
import { ContainerStatus, MemCell } from "./ServerDetail";
import { UpdateBadge } from "./Updates";
import { ContainerIcon } from "../components/ContainerIcon";

export function ContainersPage() {
  const q = useContainers();
  const overview = useOverview();
  const imageUpdates = useImageUpdates();
  const updates = useMemo(() => byContainer(imageUpdates.data?.items), [imageUpdates.data]);
  const now = useNow();
  const [query, setQuery] = useState("");
  const [view, setView] = useStored<"grouped" | "table">("mindon.containersView", "grouped", ["grouped", "table"]);
  const [collapsed, setCollapsed] = useState(loadCollapsed);
  const toggle = (key: string) => {
    const next = new Set(collapsed);
    if (!next.delete(key)) next.add(key);
    setCollapsed(next);
    saveCollapsed(next);
  };
  const ram = useMemo(() => new Map(overview.data?.systems.map((s) => [s.id, s.ramBytes]) ?? []), [overview.data]);

  const groups = useMemo(() => {
    const m = new Map<string, { name: string; id: string; rows: ContainerRow[] }>();
    for (const c of q.data ?? []) {
      if (query && !fuzzy(`${c.name} ${c.image} ${c.systemName} ${stackSearchText(c.labels)}`, query)) continue;
      const g = m.get(c.systemId) ?? { name: c.systemName, id: c.systemId, rows: [] };
      g.rows.push(c);
      m.set(c.systemId, g);
    }
    return [...m.values()]
      .sort((a, b) => a.name.localeCompare(b.name))
      .map((g) => ({ ...g, stacks: groupStacks(g.rows, (c) => c.name, (c) => c.labels) }));
  }, [q.data, query]);

  const total = q.data?.length ?? 0;
  const running = q.data?.filter((c) => c.state === "running").length ?? 0;

  return (
    <>
      <PageHeader title="Containers" subtitle={q.data ? `${running} running of ${total}` : " "} />
      {q.error && <ErrorBox error={q.error} />}
      <div className="mb-6 flex flex-wrap items-center gap-3">
        <label className="sr-only" htmlFor="ct-filter">
          Filter containers
        </label>
        <input
          id="ct-filter"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Fuzzy find by name, image or server…"
          className="h-11 w-full max-w-md flex-1 rounded-lg border border-border bg-card px-4 text-[15px] outline-none placeholder:text-[#8b8b94] focus:border-accent"
        />
        <div role="group" aria-label="Layout" className="ml-auto flex rounded-lg border border-border bg-card p-1">
          {(
            [
              ["grouped", "By server"],
              ["table", "One table"],
            ] as const
          ).map(([v, label]) => (
            <button
              key={v}
              type="button"
              aria-pressed={view === v}
              onClick={() => setView(v)}
              className={clsx("rounded-md px-3 py-1.5 text-sm", view === v ? "bg-[#27272a] font-medium text-text" : "text-muted hover:text-text")}
            >
              {label}
            </button>
          ))}
        </div>
      </div>
      {!q.data ? (
        <Skeleton className="h-64" />
      ) : total === 0 ? (
        <Card>
          <EmptyState icon={<Box size={28} />} title="No containers found">
            Containers appear when an agent can see a Docker or Podman socket.
          </EmptyState>
        </Card>
      ) : view === "table" ? (
        <FlatTable rows={groups.flatMap((g) => g.rows)} now={now} ram={ram} updates={updates} query={query} />
      ) : groups.length === 0 ? (
        <Card>
          <EmptyState title={`Nothing matches “${query}”`} />
        </Card>
      ) : (
        <div className="space-y-6">
          {groups.map((g) => (
            <Card key={g.id}>
              <div className="flex items-center justify-between px-6 pb-2 pt-5">
                <h2 className="text-[17px] font-semibold">
                  <Link to="/servers/$id" params={{ id: g.id }} className="hover:underline">
                    {g.name}
                  </Link>{" "}
                  <span className="font-normal text-muted">{g.rows.length}</span>
                </h2>
                {g.stacks.length > 1 && !query && (
                  <button
                    type="button"
                    className="text-sm text-link hover:underline"
                    onClick={() => {
                      const keys = g.stacks.map((st) => `${g.id}/${st.key}`);
                      const allClosed = keys.every((k) => collapsed.has(k));
                      const next = new Set(collapsed);
                      for (const k of keys) {
                        if (allClosed) next.delete(k);
                        else next.add(k);
                      }
                      setCollapsed(next);
                      saveCollapsed(next);
                    }}
                  >
                    {g.stacks.every((st) => collapsed.has(`${g.id}/${st.key}`)) ? t("stacks.expandAll") : t("stacks.collapseAll")}
                  </button>
                )}
              </div>
              <div className="overflow-x-auto">
                <table className="w-full min-w-[960px] border-collapse">
                  <thead>
                    <tr className="whitespace-nowrap text-left text-[14px] text-muted">
                      <th className="w-[22%] px-5 py-3 font-normal">Name</th>
                      <th className="px-5 py-3 font-normal">Image</th>
                      <th className="px-5 py-3 font-normal">Status</th>
                      <th className="px-5 py-3 font-normal">Health</th>
                      <th className="px-5 py-3 font-normal">CPU</th>
                      <th className="px-5 py-3 font-normal">Memory</th>
                      <th className="px-5 py-3 font-normal">Net I/O</th>
                      <th className="px-5 py-3 font-normal">Ports</th>
                    </tr>
                  </thead>
                  {g.stacks.map((st) => {
                    // A host with only loose containers needs no stack headings.
                    const headed = st.key !== "" || g.stacks.length > 1;
                    const ck = `${g.id}/${st.key}`;
                    const open = !headed || !!query || !collapsed.has(ck);
                    return (
                      <tbody key={st.key || "-"}>
                        {headed && <StackRow stack={st} open={open} onToggle={() => toggle(ck)} hostRam={ram.get(g.id) ?? 0} />}
                        {open &&
                          st.items.map((c) => (
                            <tr key={c.id || c.name} className="whitespace-nowrap border-t border-divider hover:bg-card-hover">
                              <td className={clsx("whitespace-nowrap py-3 pr-5 font-mono text-[15px] font-semibold", headed ? "pl-11" : "pl-5")}>
                                <span className="inline-flex items-center gap-2.5 align-middle">
                                  <ContainerIcon image={c.image} name={c.name} size={16} />
                                  {c.id ? (
                                    <Link to="/logs" search={{ c: String(c.id) }} className="hover:underline" title={`Logs of ${c.name}`}>
                                      {c.name}
                                    </Link>
                                  ) : (
                                    c.name
                                  )}
                                </span>
                                <UpdateBadge u={effectiveStatus(updates.get(c.id), c)} />
                              </td>
                              <td className="max-w-[220px] truncate px-5 py-3 font-mono text-[14px] text-muted" title={c.image}>
                                {c.image}
                              </td>
                              <td className="px-5 py-3">
                                <ContainerStatus c={c} now={now} />
                              </td>
                              <td className="px-5 py-3">
                                <HealthCell health={c.health} />
                              </td>
                              <td className="tabular px-5 py-3">{c.state === "running" ? cpuPct(c.cpu) : <span className="text-muted">—</span>}</td>
                              <td className="tabular px-5 py-3">
                                <MemCell c={c} hostRam={ram.get(c.systemId) ?? 0} />
                              </td>
                              <td className="tabular px-5 py-3 text-muted">{c.state === "running" ? rate(c.netRx + c.netTx) : "—"}</td>
                              <td className="px-5 py-3 font-mono text-[13px] text-muted">
                                <PortsCell ports={c.ports} />
                              </td>
                            </tr>
                          ))}
                      </tbody>
                    );
                  })}
                </table>
              </div>
            </Card>
          ))}
        </div>
      )}
    </>
  );
}

/** A stack's heading row: name, how many run, and summed CPU and memory. */
function StackRow({ stack, open, onToggle, hostRam }: { stack: Stack<ContainerRow>; open: boolean; onToggle: () => void; hostRam: number }) {
  const running = stack.items.filter((c) => c.state === "running");
  const down = stack.items.length - running.length;
  const cpu = running.reduce((n, c) => n + c.cpu, 0);
  const mem = running.reduce((n, c) => n + c.mem, 0);
  const net = running.reduce((n, c) => n + c.netRx + c.netTx, 0);
  const label = stack.key ? stack.name : t("stacks.standalone");
  return (
    <tr className="whitespace-nowrap border-t border-divider bg-[#0f0f11]">
      <td colSpan={4} className="p-0">
        <button
          type="button"
          onClick={onToggle}
          aria-expanded={open}
          className="flex w-full items-center gap-2 px-5 py-2.5 text-left hover:bg-card-hover focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-accent"
        >
          <ChevronRight size={16} aria-hidden className={clsx("shrink-0 text-muted transition-transform", open && "rotate-90")} />
          <span className={clsx("font-medium", !stack.key && "text-muted")}>{label}</span>
          <span className="text-sm text-muted">
            {down > 0 ? t("stacks.someDown", { running: running.length, total: stack.items.length }) : t("stacks.count", { count: stack.items.length })}
          </span>
          {down > 0 && <span className="size-2 rounded-full bg-bad" aria-hidden />}
          {stack.guessed && (
            <span className="text-xs text-muted" title={t("stacks.guessedHint")}>
              {t("stacks.guessed")}
            </span>
          )}
        </button>
      </td>
      <td className="tabular px-5 py-2.5 text-sm text-muted">{running.length ? cpuPct(cpu) : "—"}</td>
      <td className="tabular px-5 py-2.5 text-sm text-muted">{running.length ? bytes(mem) + (hostRam ? ` · ${pct((mem / hostRam) * 100)}` : "") : "—"}</td>
      <td className="tabular px-5 py-2.5 text-sm text-muted">{running.length ? rate(net) : "—"}</td>
      <td />
    </tr>
  );
}

/** Docker's health check result, when the image has one. */
function HealthCell({ health }: { health?: string }) {
  if (health === "healthy") return <Pill tone="ok">Healthy</Pill>;
  if (health === "unhealthy") return <Pill tone="bad">Unhealthy</Pill>;
  if (health === "starting") return <Pill tone="warn">Starting</Pill>;
  return <span className="text-muted" title="No health check in this image">—</span>;
}

/** Published ports ("8090:80/tcp" shows as 8090), full mapping on hover. */
function PortsCell({ ports }: { ports?: string[] | null }) {
  if (!ports?.length) return <span>—</span>;
  const pub = [...new Set(ports.map((p) => p.split(":")[0]))];
  return (
    <span title={ports.join(", ")} className="block max-w-[110px] truncate">
      {pub.slice(0, 3).join(", ")}
      {pub.length > 3 && ` +${pub.length - 3}`}
    </span>
  );
}

type SortKey = "name" | "system" | "cpu" | "mem" | "net" | "health" | "status" | "updated";

const healthRank: Record<string, number> = { unhealthy: 0, starting: 1, healthy: 2 };

function sortValue(c: ContainerRow, key: SortKey): number | string {
  switch (key) {
    case "name":
      return c.name.toLowerCase();
    case "system":
      return c.systemName.toLowerCase();
    case "cpu":
      return c.state === "running" ? c.cpu : -1;
    case "mem":
      return c.state === "running" ? c.mem : -1;
    case "net":
      return c.state === "running" ? c.netRx + c.netTx : -1;
    case "health":
      return healthRank[c.health ?? ""] ?? 3;
    case "status":
      return c.state === "running" ? 1 : 0;
    case "updated":
      return c.updatedAt ?? 0;
  }
}

/** Every container of every server in one sortable table. */
function FlatTable({
  rows,
  now,
  ram,
  updates,
  query,
}: {
  rows: ContainerRow[];
  now: number;
  ram: Map<string, number>;
  updates: ReturnType<typeof byContainer>;
  query: string;
}) {
  const [sort, setSort] = useState<{ key: SortKey; desc: boolean }>({ key: "name", desc: false });
  const sorted = useMemo(() => {
    const dir = sort.desc ? -1 : 1;
    return [...rows].sort((a, b) => {
      const x = sortValue(a, sort.key);
      const y = sortValue(b, sort.key);
      const c = typeof x === "string" ? x.localeCompare(y as string) : x - (y as number);
      return c * dir || a.name.localeCompare(b.name);
    });
  }, [rows, sort]);
  // Columns nothing fills only push the others off the screen.
  const hasHealth = rows.some((c) => c.health);
  const hasPorts = rows.some((c) => c.ports?.length);
  if (rows.length === 0) {
    return (
      <Card>
        <EmptyState title={`Nothing matches “${query}”`} />
      </Card>
    );
  }
  const head = (key: SortKey, label: string) => (
    <th className="px-3 py-3 font-normal" aria-sort={sort.key === key ? (sort.desc ? "descending" : "ascending") : "none"}>
      <button
        type="button"
        onClick={() => setSort((s) => ({ key, desc: s.key === key ? !s.desc : key === "cpu" || key === "mem" || key === "net" || key === "updated" }))}
        className={clsx("inline-flex items-center gap-1 hover:text-text", sort.key === key && "text-text")}
      >
        {label}
        {sort.key === key && (sort.desc ? <ArrowDown size={13} aria-hidden /> : <ArrowUp size={13} aria-hidden />)}
      </button>
    </th>
  );
  return (
    <Card>
      <div className="overflow-x-auto">
        <table className="w-full min-w-[900px] border-collapse">
          <thead>
            <tr className="whitespace-nowrap text-left text-[14px] text-muted">
              {head("name", "Name")}
              {head("system", "Server")}
              {head("status", "Status")}
              {head("cpu", "CPU")}
              {head("mem", "Memory")}
              {head("net", "Net I/O")}
              {hasHealth && head("health", "Health")}
              {hasPorts && <th className="px-3 py-3 font-normal">Ports</th>}
              {head("updated", "Updated")}
            </tr>
          </thead>
          <tbody>
            {sorted.map((c) => (
              <tr key={`${c.systemId}/${c.id || c.name}`} className="whitespace-nowrap border-t border-divider hover:bg-card-hover">
                <td className="px-3 py-2.5 font-mono text-[14px] font-semibold">
                  <span className="inline-flex items-center gap-2.5 align-middle">
                    <ContainerIcon image={c.image} name={c.name} size={16} />
                    {c.id ? (
                      <Link to="/logs" search={{ c: String(c.id) }} className="hover:underline" title={`Logs of ${c.name}`}>
                        {c.name}
                      </Link>
                    ) : (
                      c.name
                    )}
                  </span>
                  <UpdateBadge u={effectiveStatus(updates.get(c.id), c)} />
                  <span className="block max-w-[185px] truncate pl-[26px] text-[12px] font-normal text-muted" title={c.image}>
                    {c.image}
                  </span>
                </td>
                <td className="px-3 py-3 text-[15px]">
                  <Link to="/servers/$id" params={{ id: c.systemId }} className="text-muted hover:text-text hover:underline">
                    {c.systemName}
                  </Link>
                </td>
                <td className="px-3 py-3">
                  <ContainerStatus c={c} now={now} />
                </td>
                <td className="tabular px-3 py-3">{c.state === "running" ? cpuPct(c.cpu) : <span className="text-muted">—</span>}</td>
                <td className="tabular px-3 py-3">
                  <MemCell c={c} hostRam={ram.get(c.systemId) ?? 0} />
                </td>
                <td className="tabular px-3 py-3 text-muted">{c.state === "running" ? rate(c.netRx + c.netTx) : "—"}</td>
                {hasHealth && (
                  <td className="px-3 py-3">
                    <HealthCell health={c.health} />
                  </td>
                )}
                {hasPorts && (
                  <td className="px-3 py-3 font-mono text-[13px] text-muted">
                    <PortsCell ports={c.ports} />
                  </td>
                )}
                <td className="tabular px-3 py-3 text-[14px] text-muted" title={c.updatedAt ? new Date(c.updatedAt).toLocaleString() : "No sample since the hub started"}>
                  {c.updatedAt ? clock(c.updatedAt) : "—"}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}
