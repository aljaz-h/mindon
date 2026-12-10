import { clsx } from "clsx";
import { Search } from "lucide-react";
import { forwardRef, useMemo, useState } from "react";
import { fuzzyScore } from "../../lib/fuzzy";
import { isCrashLooping } from "../../lib/live";
import type { ContainerRow } from "../../lib/types";
import { Skeleton } from "../ui";

function dotColor(c: ContainerRow, now: number) {
  if (isCrashLooping(c, now) || c.health === "unhealthy") return "bg-warn";
  if (c.state === "running") return "bg-ok";
  return "bg-[#71717a]";
}

/** Containers grouped by server, with fuzzy find. */
export const ContainerList = forwardRef<HTMLInputElement, { rows: ContainerRow[] | undefined; selected: number | null; onSelect: (id: number) => void; now: number; className?: string }>(
  function ContainerList({ rows, selected, onSelect, now, className }, inputRef) {
    const [query, setQuery] = useState("");
    const groups = useMemo(() => {
      const m = new Map<string, { id: string; name: string; rows: ContainerRow[]; best: number }>();
      const score = new Map<number, number>();
      for (const c of rows ?? []) {
        if (!c.id) continue;
        if (query) {
          // The name counts most; server and image only as a fallback.
          const byName = fuzzyScore(c.name, query);
          const other = fuzzyScore(`${c.systemName} ${c.image}`, query);
          const sc = byName ?? (other === null ? null : 100 + other);
          if (sc === null) continue;
          score.set(c.id, sc);
        }
        const g = m.get(c.systemId) ?? { id: c.systemId, name: c.systemName, rows: [], best: Infinity };
        g.rows.push(c);
        g.best = Math.min(g.best, score.get(c.id) ?? 0);
        m.set(c.systemId, g);
      }
      for (const g of m.values()) {
        // Best match first while searching; otherwise running first, then by
        // CPU, so busy containers are near the top.
        g.rows.sort(
          (a, b) =>
            (score.get(a.id) ?? 0) - (score.get(b.id) ?? 0) ||
            Number(b.state === "running") - Number(a.state === "running") ||
            b.cpu - a.cpu ||
            a.name.localeCompare(b.name),
        );
      }
      return [...m.values()].sort((a, b) => (query ? a.best - b.best : 0) || a.name.localeCompare(b.name));
    }, [rows, query]);

    return (
      <aside aria-label="Containers" className={clsx("h-full w-full shrink-0 flex-col border-r border-border bg-sidebar md:flex md:w-[300px]", className ?? "flex")}>
        <div className="px-5 pb-3 pt-6">
          <h2 className="text-[13px] font-semibold uppercase tracking-wider text-muted">Containers</h2>
          <div className="relative mt-3">
            <Search size={16} className="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-muted" />
            <label htmlFor="ct-find" className="sr-only">
              Find a container
            </label>
            <input
              id="ct-find"
              ref={inputRef}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  const first = groups[0]?.rows[0];
                  if (first) onSelect(first.id);
                }
              }}
              placeholder="Fuzzy find…"
              className="h-11 w-full rounded-lg border border-border bg-card pl-10 pr-3 text-[15px] outline-none placeholder:text-[#71717a] focus:border-accent"
            />
          </div>
        </div>
        <nav className="min-h-0 flex-1 overflow-y-auto px-3 pb-6">
          {!rows ? (
            <div className="space-y-2 px-2">
              {[0, 1, 2, 3, 4, 5].map((i) => (
                <Skeleton key={i} className="h-8" />
              ))}
            </div>
          ) : groups.length === 0 ? (
            <p className="px-3 py-4 text-sm text-muted">{rows.length === 0 ? "No containers yet. They appear when an agent can see Docker." : `Nothing matches “${query}”.`}</p>
          ) : (
            groups.map((g) => (
              <div key={g.id} className="mt-3 first:mt-0">
                <div className="flex items-center justify-between px-2 py-1.5 text-[15px] font-semibold">
                  <span className="truncate">{g.name}</span>
                  <span className="text-[13px] font-normal text-muted">{g.rows.length}</span>
                </div>
                <ul>
                  {g.rows.map((c) => (
                    <li key={c.id}>
                      <button
                        type="button"
                        onClick={() => onSelect(c.id)}
                        aria-current={selected === c.id ? "true" : undefined}
                        className={clsx(
                          "flex w-full items-center gap-3 rounded-lg px-3 py-2 text-left transition-colors",
                          selected === c.id ? "bg-[#1f1f24] text-text" : "text-[#d4d4d8] hover:bg-card-hover",
                        )}
                      >
                        <span aria-hidden="true" className={clsx("size-2 shrink-0 rounded-full", dotColor(c, now))} />
                        <span className="min-w-0 flex-1 truncate font-mono text-[15px]">{c.name}</span>
                        <span className="tabular shrink-0 text-[13px] text-muted">{c.state === "running" ? `${Math.round(c.cpu)}%` : c.state === "exited" ? "stopped" : c.state}</span>
                      </button>
                    </li>
                  ))}
                </ul>
              </div>
            ))
          )}
        </nav>
      </aside>
    );
  },
);
