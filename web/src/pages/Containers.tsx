import { Link } from "@tanstack/react-router";
import { Box } from "lucide-react";
import { useMemo, useState } from "react";
import { PageHeader } from "../components/PageHeader";
import { Card, EmptyState, ErrorBox, Skeleton } from "../components/ui";
import { pct, rate } from "../lib/format";
import { useNow } from "../lib/hooks";
import { useContainers, useImageUpdates, useOverview } from "../lib/queries";
import { byContainer, effectiveStatus } from "../lib/updates";
import type { ContainerRow } from "../lib/types";
import { fuzzy } from "../lib/fuzzy";
import { ContainerStatus, MemCell } from "./ServerDetail";
import { UpdateBadge } from "./Updates";

export function ContainersPage() {
  const q = useContainers();
  const overview = useOverview();
  const imageUpdates = useImageUpdates();
  const updates = useMemo(() => byContainer(imageUpdates.data?.items), [imageUpdates.data]);
  const now = useNow();
  const [query, setQuery] = useState("");
  const ram = useMemo(() => new Map(overview.data?.systems.map((s) => [s.id, s.ramBytes]) ?? []), [overview.data]);

  const groups = useMemo(() => {
    const m = new Map<string, { name: string; id: string; rows: ContainerRow[] }>();
    for (const c of q.data ?? []) {
      if (query && !fuzzy(`${c.name} ${c.image} ${c.systemName}`, query)) continue;
      const g = m.get(c.systemId) ?? { name: c.systemName, id: c.systemId, rows: [] };
      g.rows.push(c);
      m.set(c.systemId, g);
    }
    for (const g of m.values()) g.rows.sort((a, b) => a.name.localeCompare(b.name));
    return [...m.values()].sort((a, b) => a.name.localeCompare(b.name));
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
                  <tbody>
                    {g.rows.map((c) => (
                      <tr key={c.id || c.name} className="border-t border-divider hover:bg-card-hover">
                        <td className="px-5 py-3 font-mono text-[15px] font-semibold">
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
                </table>
              </div>
            </Card>
          ))}
        </div>
      )}
    </>
  );
}
