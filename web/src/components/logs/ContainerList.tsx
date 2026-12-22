import { clsx } from "clsx";
import * as Menu from "@radix-ui/react-dropdown-menu";
import { ChevronRight, Pin, Search, SlidersHorizontal } from "lucide-react";
import { forwardRef, useMemo, useState } from "react";
import { cpuPct } from "../../lib/format";
import { fuzzyScore } from "../../lib/fuzzy";
import { type LogPrefs, setLogPrefs, useLogPrefs } from "../../lib/logPrefs";
import { ContainerIcon } from "../ContainerIcon";
import { ContainerHoverCard } from "./ContainerHoverCard";
import { isCrashLooping } from "../../lib/live";
import { groupStacks, loadCollapsed, saveCollapsed, stackSearchText, type Stack } from "../../lib/stacks";
import type { ContainerRow } from "../../lib/types";
import { t } from "../../i18n";
import { Skeleton } from "../ui";

function dotColor(c: ContainerRow, now: number) {
  if (isCrashLooping(c, now) || c.health === "unhealthy") return "bg-warn";
  if (c.state === "running") return "bg-ok";
  return "bg-[#71717a]";
}

/** Containers grouped by server, with fuzzy find. */
interface ListProps {
  rows: ContainerRow[] | undefined;
  selected: number | null;
  onSelect: (id: number) => void;
  now: number;
  className?: string;
  /** Opens a server's summary (its name is a button when set). */
  onHost?: (systemId: string) => void;
  /** Opens a container in a new pane next to the current ones. */
  onOpenBeside?: (id: number) => void;
}

export const ContainerList = forwardRef<HTMLInputElement, ListProps>(
  function ContainerList({ rows, selected, onSelect, now, className, onHost, onOpenBeside }, inputRef) {
    const [query, setQuery] = useState("");
    const prefs = useLogPrefs();
    const [collapsed, setCollapsed] = useState(() => loadCollapsed("logs"));
    const toggle = (key: string) => {
      const next = new Set(collapsed);
      if (!next.delete(key)) next.add(key);
      setCollapsed(next);
      saveCollapsed(next, "logs");
    };
    const groups = useMemo(() => {
      const m = new Map<string, { id: string; name: string; rows: ContainerRow[]; best: number }>();
      const score = new Map<number, number>();
      for (const c of rows ?? []) {
        if (!c.id) continue;
        // Hidden stopped containers still show while selected or searched for.
        if (!prefs.showStopped && !query && c.state !== "running" && c.id !== selected) continue;
        if (query) {
          // The name counts most; server and image only as a fallback.
          const byName = fuzzyScore(c.name, query);
          const other = fuzzyScore(`${c.systemName} ${stackSearchText(c.labels)} ${c.image}`, query);
          const sc = byName ?? (other === null ? null : 100 + other);
          if (sc === null) continue;
          score.set(c.id, sc);
        }
        const g = m.get(c.systemId) ?? { id: c.systemId, name: c.systemName, rows: [], best: Infinity };
        g.rows.push(c);
        g.best = Math.min(g.best, score.get(c.id) ?? 0);
        m.set(c.systemId, g);
      }
      // Best match first while searching; otherwise running first, then by
      // CPU, so busy containers are near the top.
      const order = (a: ContainerRow, b: ContainerRow) =>
        (score.get(a.id) ?? 0) - (score.get(b.id) ?? 0) ||
        Number(b.state === "running") - Number(a.state === "running") ||
        b.cpu - a.cpu ||
        a.name.localeCompare(b.name);
      return [...m.values()]
        .sort((a, b) => (query ? a.best - b.best : 0) || a.name.localeCompare(b.name))
        .map((g) => ({
          ...g,
          rows: g.rows.sort(order),
          // While searching the list stays flat, ranked by match.
          stacks: query || !prefs.groupStacks ? null : groupStacks(g.rows, (c) => c.name, (c) => c.labels, order),
        }));
    }, [rows, query, prefs.showStopped, prefs.groupStacks, selected]);

    return (
      <aside aria-label="Containers" className={clsx("h-full w-full shrink-0 flex-col border-r border-border bg-sidebar md:flex md:w-[300px]", className ?? "flex")}>
        <div className="px-5 pb-3 pt-6">
          <div className="flex items-center justify-between">
            <h2 className="text-[13px] font-semibold uppercase tracking-wider text-muted">Containers</h2>
            <ListOptions prefs={prefs} />
          </div>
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
              className="h-11 w-full rounded-lg border border-border bg-card pl-10 pr-3 text-[15px] outline-none placeholder:text-[#8b8b94] focus:border-accent"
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
            <>
            {!query && prefs.pinned.length > 0 && (
              <div className="mb-3 border-b border-divider pb-3">
                <div className="flex items-center gap-1.5 px-2 py-1.5 text-[13px] font-semibold uppercase tracking-wider text-muted">
                  <Pin size={13} aria-hidden /> Pinned
                </div>
                <Rows
                  rows={(rows ?? []).filter((c) => prefs.pinned.includes(c.id))}
                  selected={selected}
                  onSelect={onSelect}
                  now={now}
                  icons={prefs.appIcons}
                  onOpenBeside={onOpenBeside}
                />
              </div>
            )}
            {groups.map((g) => (
              <div key={g.id} className="mt-3 first:mt-0">
                <div className="flex items-center justify-between px-2 py-1.5 text-[15px] font-semibold">
                  {onHost ? (
                    <button type="button" onClick={() => onHost(g.id)} className="truncate text-left hover:underline" title={`Summary of ${g.name}`}>
                      {g.name}
                    </button>
                  ) : (
                    <span className="truncate">{g.name}</span>
                  )}
                  <span className="text-[13px] font-normal text-muted">{g.rows.length}</span>
                </div>
                {!g.stacks || (g.stacks.length === 1 && !g.stacks[0].key) ? (
                  <Rows rows={g.rows} selected={selected} onSelect={onSelect} now={now} icons={prefs.appIcons} onOpenBeside={onOpenBeside} />
                ) : (
                  g.stacks.map((st) => {
                    const key = `${g.id}/${st.key}`;
                    const open = !collapsed.has(key);
                    // A collapsed stack still shows the container being read.
                    const shown = open ? st.items : st.items.filter((c) => c.id === selected);
                    return (
                      <div key={key}>
                        <StackHeading stack={st} open={open} onToggle={() => toggle(key)} />
                        <Rows rows={shown} selected={selected} onSelect={onSelect} now={now} icons={prefs.appIcons} onOpenBeside={onOpenBeside} indent />
                      </div>
                    );
                  })
                )}
              </div>
            ))}
            </>
          )}
        </nav>
      </aside>
    );
  },
);

function Rows({
  rows,
  selected,
  onSelect,
  now,
  indent,
  icons,
  onOpenBeside,
}: {
  rows: ContainerRow[];
  selected: number | null;
  onSelect: (id: number) => void;
  now: number;
  indent?: boolean;
  icons: boolean;
  onOpenBeside?: (id: number) => void;
}) {
  if (rows.length === 0) return null;
  return (
    <ul>
      {rows.map((c) => (
        <li key={c.id}>
          <ContainerHoverCard c={c} now={now} onSplit={onOpenBeside && selected !== c.id ? () => onOpenBeside(c.id) : undefined}>
            <button
              type="button"
              onClick={() => onSelect(c.id)}
              aria-current={selected === c.id ? "true" : undefined}
              className={clsx(
                "flex w-full items-center gap-3 rounded-lg py-2 pr-3 text-left transition-colors",
                indent ? "pl-7" : "pl-3",
                selected === c.id ? "bg-[#1f1f24] text-text" : "text-[#d4d4d8] hover:bg-card-hover",
              )}
            >
              {icons ? (
                <ContainerIcon image={c.image} name={c.name} dot={dotColor(c, now)} health={c.health} />
              ) : (
                <span aria-hidden="true" className={clsx("size-2 shrink-0 rounded-full", dotColor(c, now))} />
              )}
              <span className="min-w-0 flex-1 truncate font-mono text-[15px]" title={c.name}>
                {c.name}
              </span>
              <span className="tabular shrink-0 text-[13px] text-muted">{c.state === "running" ? cpuPct(c.cpu) : c.state === "exited" ? "stopped" : c.state}</span>
            </button>
          </ContainerHoverCard>
        </li>
      ))}
    </ul>
  );
}

/** A stack's heading in the list: name, count, a dot when one is down. */
function StackHeading({ stack, open, onToggle }: { stack: Stack<ContainerRow>; open: boolean; onToggle: () => void }) {
  const down = stack.items.some((c) => c.state !== "running");
  return (
    <button
      type="button"
      onClick={onToggle}
      aria-expanded={open}
      className="mt-1 flex w-full items-center gap-1.5 rounded-md px-2 py-1.5 text-left text-[13px] text-muted hover:bg-card-hover hover:text-text"
    >
      <ChevronRight size={14} aria-hidden className={clsx("shrink-0 transition-transform", open && "rotate-90")} />
      <span className={clsx("min-w-0 truncate font-medium", stack.key && "text-[#d4d4d8]")}>{stack.key ? stack.name : t("stacks.standalone")}</span>
      {down && <span className="size-1.5 shrink-0 rounded-full bg-bad" aria-label={t("stacks.someStopped")} />}
      <span className="ml-auto shrink-0">{stack.items.length}</span>
    </button>
  );
}

/** Options for this list, saved in the browser. */
function ListOptions({ prefs }: { prefs: LogPrefs }) {
  const items: { key: "appIcons" | "showStopped" | "groupStacks"; label: string }[] = [
    { key: "showStopped", label: "Show stopped containers" },
    { key: "groupStacks", label: "Group by stack" },
    { key: "appIcons", label: "App icons" },
  ];
  return (
    <Menu.Root>
      <Menu.Trigger className="flex size-8 items-center justify-center rounded-md text-muted hover:bg-card-hover hover:text-text" aria-label="List options">
        <SlidersHorizontal size={15} />
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content align="end" sideOffset={6} className="z-50 min-w-60 rounded-lg border border-border bg-card p-1 shadow-xl">
          {items.map((it) => (
            <Menu.CheckboxItem
              key={it.key}
              checked={prefs[it.key]}
              onCheckedChange={(v) => setLogPrefs({ [it.key]: v === true })}
              onSelect={(e) => e.preventDefault()}
              className="flex cursor-pointer items-center gap-2 rounded-md px-3 py-2 text-sm outline-none data-[highlighted]:bg-[#1f1f24]"
            >
              <span className={clsx("size-4 shrink-0 rounded border text-center text-[11px] leading-[14px]", prefs[it.key] ? "border-accent bg-accent text-bg" : "border-[#3f3f46]")}>
                {prefs[it.key] ? "✓" : ""}
              </span>
              {it.label}
            </Menu.CheckboxItem>
          ))}
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  );
}
