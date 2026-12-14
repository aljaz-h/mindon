import { Link } from "@tanstack/react-router";
import { clsx } from "clsx";
import { Box, ChevronRight } from "lucide-react";
import { useMemo, useState } from "react";
import { PageHeader } from "../components/PageHeader";
import { Card, EmptyState, ErrorBox, Skeleton } from "../components/ui";
import { t } from "../i18n";
import { bytes, pct, rate } from "../lib/format";
import { useNow } from "../lib/hooks";
import { useContainers, useImageUpdates, useOverview } from "../lib/queries";
import { byContainer, effectiveStatus } from "../lib/updates";
import type { ContainerRow } from "../lib/types";
import { fuzzy } from "../lib/fuzzy";
import { groupStacks, loadCollapsed, saveCollapsed, stackSearchText, type Stack } from "../lib/stacks";
import { ContainerStatus, MemCell } from "./ServerDetail";
import { UpdateBadge } from "./Updates";

export function ContainersPage() {
  const q = useContainers();
  const overview = useOverview();
  const imageUpdates = useImageUpdates();
  const updates = useMemo(() => byContainer(imageUpdates.data?.items), [imageUpdates.data]);
  const now = useNow();
  const [query, setQuery] = useState("");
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
      <div className="mb-6">
        <label className="sr-only" htmlFor="ct-filter">
          Filter containers
        </label>
        <input
          id="ct-filter"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Fuzzy find by name, image or server…"
          className="h-11 w-full max-w-md rounded-lg border border-border bg-card px-4 text-[15px] outline-none placeholder:text-[#71717a] focus:border-accent"
        />
      </div>
      {!q.data ? (
        <Skeleton className="h-64" />
      ) : total === 0 ? (
        <Card>
          <EmptyState icon={<Box size={28} />} title="No containers found">
            Containers appear when an agent can see a Docker or Podman socket.
          </EmptyState>
        </Card>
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
                <table className="w-full min-w-[800px] border-collapse">
                  <thead>
                    <tr className="text-left text-[14px] text-muted">
                      <th className="w-[22%] px-5 py-3 font-normal">Name</th>
                      <th className="px-5 py-3 font-normal">Image</th>
                      <th className="px-5 py-3 font-normal">Status</th>
                      <th className="px-5 py-3 font-normal">CPU</th>
                      <th className="px-5 py-3 font-normal">Memory</th>
                      <th className="px-5 py-3 font-normal">Net I/O</th>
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
                            <tr key={c.id || c.name} className="border-t border-divider hover:bg-card-hover">
                              <td className={clsx("whitespace-nowrap py-3 pr-5 font-mono text-[15px] font-semibold", headed ? "pl-11" : "pl-5")}>
                                {c.id ? (
                                  <Link to="/logs" search={{ c: String(c.id) }} className="hover:underline" title={`Logs of ${c.name}`}>
                                    {c.name}
                                  </Link>
                                ) : (
                                  c.name
                                )}
                                <UpdateBadge u={effectiveStatus(updates.get(c.id), c)} />
                              </td>
                              <td className="max-w-[300px] truncate px-5 py-3 font-mono text-[14px] text-muted" title={c.image}>
                                {c.image}
                              </td>
                              <td className="px-5 py-3">
                                <ContainerStatus c={c} now={now} />
                              </td>
                              <td className="tabular px-5 py-3">{c.state === "running" ? pct(c.cpu) : <span className="text-muted">—</span>}</td>
                              <td className="tabular px-5 py-3">
                                <MemCell c={c} hostRam={ram.get(c.systemId) ?? 0} />
                              </td>
                              <td className="tabular px-5 py-3 text-muted">{c.state === "running" ? rate(c.netRx + c.netTx) : "—"}</td>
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
    <tr className="border-t border-divider bg-[#0f0f11]">
      <td colSpan={3} className="p-0">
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
      <td className="tabular px-5 py-2.5 text-sm text-muted">{running.length ? pct(cpu) : "—"}</td>
      <td className="tabular px-5 py-2.5 text-sm text-muted">{running.length ? bytes(mem) + (hostRam ? ` · ${pct((mem / hostRam) * 100)}` : "") : "—"}</td>
      <td className="tabular px-5 py-2.5 text-sm text-muted">{running.length ? rate(net) : "—"}</td>
    </tr>
  );
}
