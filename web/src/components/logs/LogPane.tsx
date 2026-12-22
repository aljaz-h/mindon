import * as Menu from "@radix-ui/react-dropdown-menu";
import { useVirtualizer } from "@tanstack/react-virtual";
import { clsx } from "clsx";
import { AnsiHtml } from "fancy-ansi/react";
import {
  ArrowDown,
  CalendarRange,
  Check,
  ChevronDown,
  Clock,
  Columns2,
  Copy,
  Download,
  EllipsisVertical,
  Eraser,
  Info,
  Link2,
  Pause,
  Pin,
  Play,
  Search,
  SlidersHorizontal,
  Terminal as TerminalIcon,
  X,
} from "lucide-react";
import { useQuery } from "@tanstack/react-query";
import { forwardRef, memo, type ReactNode, useEffect, useImperativeHandle, useMemo, useRef, useState } from "react";
import { api } from "../../lib/api";
import { bytes, cpuPct, rate, shortDuration, timeAgo } from "../../lib/format";
import { isCrashLooping } from "../../lib/live";
import { ALL_LEVELS, compileFilter, type Entry, type Filter, filtering, highlightParts, LogBuffer, type LogLevel, noFilter, prettyJSON, toLogFile } from "../../lib/logs";
import { foldRepeats, formatLogTime, type LogPrefs, readableJSON, setLogPrefs, useLogPrefs } from "../../lib/logPrefs";
import { useContainer, useContainerSeries, useOverview } from "../../lib/queries";
import type { ContainerInstance, ContainerRow, LogSearchResult } from "../../lib/types";
import { useLogStream } from "../../lib/useLogStream";
import { useContainerActions } from "../ContainerActions";
import { MiniBars } from "../MiniBars";
import { canManage, useMe } from "../auth";
import { Modal } from "../Modal";
import { Button, EmptyState, Pill } from "../ui";

export const levelLabel: Record<LogLevel, string> = { fatal: "Fatal", error: "Error", warn: "Warn", info: "Info", debug: "Debug", trace: "Trace", "": "Unknown" };

/** Clicking a level with all shown picks just that one; after that, clicks
 * add or remove levels; none left means all again. */
export function toggleLevel(levels: LogLevel[] | null, l: LogLevel): LogLevel[] | null {
  if (!levels) return [l];
  const next = levels.includes(l) ? levels.filter((x) => x !== l) : [...levels, l];
  return next.length ? next : null;
}

const levelText: Record<LogLevel, string> = {
  fatal: "text-bad font-bold",
  error: "text-bad",
  warn: "text-warn",
  info: "text-accent",
  debug: "text-muted",
  trace: "text-[#c084fc]",
  "": "text-muted",
};
const levelDot: Record<LogLevel, string> = {
  fatal: "bg-bad ring-2 ring-bad/40",
  error: "bg-bad",
  warn: "bg-warn",
  info: "bg-ok",
  debug: "bg-[#71717a]",
  trace: "bg-[#c084fc]",
  "": "bg-[#3f3f46]",
};

/** Characters the time column needs, so rows line up. */
function timeWidth(p: LogPrefs): number {
  return (p.timeFormat === "12h" ? 15 : 12) + (p.showDate ? 11 : 0);
}

export interface PaneHandle {
  focusSearch: () => void;
}

/** What the pane shows: the live tail; the tail from a start time (the
 * last 5,000 lines since then, then follow); a time window (from stored
 * logs when kept, else the tail since its start, cut at its end); stored
 * search; or stored lines around a moment. */
type Mode =
  | { kind: "live" }
  | { kind: "since"; from: number; label: string }
  | { kind: "range"; from: number; to: number }
  | { kind: "stored" }
  | { kind: "jump"; ts: number };

interface Props {
  container: ContainerRow | undefined;
  containerId: number | null;
  active: boolean;
  split: boolean;
  canSplit: boolean;
  now: number;
  onFocus: () => void;
  onSplit: () => void;
  onClose?: () => void;
}

/** One log viewer pane: a live tail of one container, or stored history. */
export const LogPane = forwardRef<PaneHandle, Props>(function LogPane({ container, containerId, active, split, canSplit, now, onFocus, onSplit, onClose }, ref) {
  const running = container?.state === "running";
  const detail = useContainer(containerId);
  const [paused, setPaused] = useState<number | null>(null); // id of the last entry shown while paused
  const [filter, setFilter] = useState<Filter>(noFilter);
  const [mode, setMode] = useState<Mode>({ kind: "live" });
  const keeps = !!detail.data?.storesLogs;
  // Stream modes read the agent; the others read stored logs.
  const streamMode = mode.kind === "live" || mode.kind === "since" || (mode.kind === "range" && !keeps);
  const streamFrom = mode.kind === "since" || (mode.kind === "range" && !keeps) ? mode.from : 0;
  const stream = useLogStream(containerId, running, 300, streamFrom);
  const [clearedAfter, setClearedAfter] = useState(0); // "Clear": hide entries up to this id
  const [inspecting, setInspecting] = useState(false);
  const [stored, setStored] = useState<{ buf: LogBuffer; res?: LogSearchResult; loading: boolean; error: string } | null>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  useImperativeHandle(ref, () => ({ focusSearch: () => searchRef.current?.focus() }), []);

  // Reset per container.
  useEffect(() => {
    setPaused(null);
    setMode({ kind: "live" });
    setStored(null);
    setClearedAfter(0);
  }, [containerId]);

  const compiled = useMemo(() => compileFilter(filter), [filter]);
  const live = streamMode;
  const buf = live ? stream.buffer : (stored?.buf ?? new LogBuffer());
  const version = live ? stream.version : stored?.buf.version;

  const prefs = useLogPrefs();
  const view = useMemo((): Shown[] => {
    let list = buf.entries;
    if (live && paused !== null) list = list.filter((e) => e.id <= paused);
    if (live && clearedAfter) list = list.filter((e) => e.id > clearedAfter);
    if (mode.kind === "range" && live) list = list.filter((e) => e.ts <= mode.to);
    if (filtering(filter)) list = list.filter(compiled.test);
    return prefs.fold ? foldRepeats(list) : list;
    // version tracks in-place changes to the buffer
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [buf, version, paused, compiled, live, prefs.fold, clearedAfter, mode]);

  // Stored search: runs when the query changes (debounced) in stored mode.
  useEffect(() => {
    if (streamMode || !containerId) return;
    if (compiled.error) return;
    const ctl = new AbortController();
    const t = setTimeout(async () => {
      setStored((s) => ({ buf: s?.buf ?? new LogBuffer(), res: s?.res, loading: true, error: "" }));
      try {
        let res: LogSearchResult;
        if (mode.kind === "jump") {
          res = { ...(await api<{ lines: LogSearchResult["lines"] }>(`/api/logs/around?container=${containerId}&ts=${mode.ts}`, { signal: ctl.signal })), more: false, partial: false, tookMs: 0 };
        } else {
          const p = new URLSearchParams({ containers: String(containerId), limit: "2000" });
          if (filter.text) p.set("q", filter.text);
          if (filter.regex) p.set("regex", "1");
          if (filter.levels) p.set("levels", filter.levels.map((l) => l || "unknown").join(","));
          if (filter.stream !== "all") p.set("stream", filter.stream);
          if (mode.kind === "range") {
            p.set("from", String(mode.from));
            p.set("to", String(mode.to));
          }
          res = await api<LogSearchResult>(`/api/logs/search?${p}`, { signal: ctl.signal });
        }
        const b = new LogBuffer(10_000);
        b.add(res.lines.map((l) => ({ ts: l.ts, s: l.s, m: l.m, l: l.l ?? "" })));
        setStored({ buf: b, res, loading: false, error: "" });
      } catch (e) {
        if (ctl.signal.aborted) return;
        setStored({ buf: new LogBuffer(), loading: false, error: e instanceof Error ? e.message : "Search failed" });
      }
    }, 300);
    return () => {
      clearTimeout(t);
      ctl.abort();
    };
  }, [mode, streamMode, containerId, filter.text, filter.regex, filter.levels, filter.stream, compiled.error]);

  function download() {
    const name = `${container?.name ?? "logs"}-${new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19)}.log`;
    const blob = new Blob([toLogFile(view)], { type: "text/plain" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = name;
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  }

  const me = useMe();
  const admin = canManage(me.data);
  const overview = useOverview();
  const hostOf = (id: string) => overview.data?.systems.find((x) => x.id === id);
  const [flash, setFlash] = useState("");
  const say = (msg: string) => {
    setFlash(msg);
    setTimeout(() => setFlash(""), 1800);
  };
  const actions = {
    search: () => searchRef.current?.focus(),
    pin: () => {
      if (!containerId) return;
      const pins = prefs.pinned.includes(containerId) ? prefs.pinned.filter((x) => x !== containerId) : [...prefs.pinned, containerId];
      setLogPrefs({ pinned: pins });
      say(pins.includes(containerId) ? "Pinned to the top of the list" : "Unpinned");
    },
    clear: () => {
      setClearedAfter(buf.entries.at(-1)?.id ?? 0);
      say("Cleared: new lines keep coming");
    },
    download: () => {
      download();
      say(`Downloading ${view.length.toLocaleString()} lines`);
    },
    copyLogs: () => {
      navigator.clipboard?.writeText(toLogFile(view)).then(() => say(`Copied ${view.length.toLocaleString()} lines`), () => say("Could not copy"));
    },
    copyLink: () => {
      navigator.clipboard?.writeText(`${location.origin}/logs?c=${containerId}`).then(() => say("Link copied"), () => say("Could not copy"));
    },
    inspect: () => admin && setInspecting(true),
  };
  const containerMenu = useContainerActions(containerId);
  const actionsRef = useRef(actions);
  actionsRef.current = actions;

  // Single keys act on the active pane (P pin, D download, C copy, I inspect,
  // Ctrl+Shift+L clear), never while typing.
  useEffect(() => {
    if (!active || !containerId) return;
    const onKey = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement;
      if (t.closest("input, textarea, select, [contenteditable=true], .xterm, [role=dialog], [role=menu]")) return;
      const a = actionsRef.current;
      if (e.ctrlKey && e.shiftKey && !e.altKey && e.key.toLowerCase() === "l") {
        e.preventDefault();
        a.clear();
        return;
      }
      if (!prefs.singleKeys || e.ctrlKey || e.metaKey || e.altKey) return;
      const k = e.key.toLowerCase();
      const run = { p: a.pin, d: a.download, c: a.copyLogs, i: a.inspect }[k as "p" | "d" | "c" | "i"];
      if (run) {
        e.preventDefault();
        run();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [active, containerId, prefs.singleKeys]);

  useEffect(() => setPaused(null), [mode]);

  if (!containerId) {
    return (
      <section onMouseDown={onFocus} aria-label="Empty log pane" className={clsx("flex min-w-0 flex-1 flex-col", split && "border-l border-border first:border-l-0", active && split && "ring-1 ring-inset ring-accent/40")}>
        <div className="flex flex-1 items-center justify-center">
          <EmptyState icon={<TerminalIcon size={28} />} title="Pick a container" action={onClose && <Button onClick={onClose}>Close pane</Button>}>
            Choose a container from the list to tail its logs here. Type to fuzzy find.
          </EmptyState>
        </div>
      </section>
    );
  }

  const d = detail.data;
  const c = container;
  const looping = c ? isCrashLooping(c, now) : false;

  return (
    <section
      onMouseDown={onFocus}
      aria-label={`Logs of ${c?.name ?? "container"}`}
      className={clsx("relative flex min-h-0 min-w-0 flex-1 flex-col", split && "border-l border-border first:border-l-0", active && split && "ring-1 ring-inset ring-accent/40")}
    >
      {/* Header */}
      <header className={clsx("flex flex-wrap items-start justify-between gap-4 border-b border-border", split ? "px-4 py-3" : "px-7 py-5")}>
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-3">
            <h1 className={clsx("font-mono font-semibold", split ? "text-lg" : "text-[24px]")}>{c?.name ?? d?.name ?? "…"}</h1>
            <History containerId={containerId} keeps={keeps} now={now} onPick={(from, to) => setMode({ kind: "range", from, to })} onCurrent={() => setMode({ kind: "live" })} />
            <span className="text-muted">on {c?.systemName ?? d?.systemName}</span>
            {looping && c && <Pill tone="warn">Restarted {c.restartCount}× · up {shortDuration(now / 1000 - c.startedAt)}</Pill>}
            {c && c.state !== "running" && <Pill tone="neutral">{c.state === "exited" ? "Stopped" : c.state}</Pill>}
          </div>
          {c && !split && (
            <p className="mt-1 truncate font-mono text-[14px] text-muted" title={c.image}>
              {c.image}
            </p>
          )}
          {c && c.state === "running" && <LiveStats c={c} compact={split} host={hostOf(c.systemId)} />}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {live && (
            <Button size={split ? "sm" : "md"} onClick={() => setPaused((p) => (p === null ? (buf.entries.at(-1)?.id ?? 0) : null))} aria-pressed={paused === null} title={paused === null ? "Pause the tail" : "Resume the tail"}>
              {paused === null ? (
                <>
                  <span className={clsx("size-2 rounded-full", stream.status === "live" ? "bg-ok" : "bg-[#71717a]")} /> {!split && "Following"}
                </>
              ) : (
                <>
                  <Pause size={14} className="text-warn" /> Paused
                </>
              )}
            </Button>
          )}
          <RangeMenu mode={mode} setMode={setMode} keeps={keeps} filter={filter} setFilter={setFilter} counts={buf.counts} split={split} />
          {canSplit && (
            <Button size={split ? "sm" : "md"} className="px-3" onClick={onSplit} aria-label="Split view" title="Split view: show another container next to this one">
              <Columns2 size={15} />
            </Button>
          )}
          <ViewMenu prefs={prefs} split={split} />
          {containerMenu.status}
          <MoreMenu
            keys={prefs.singleKeys}
            containerItems={containerMenu.items}
            split={split}
            pinned={prefs.pinned.includes(containerId)}
            admin={admin}
            storesLogs={!!d?.storesLogs}
            containerId={containerId}
            shown={view.length}
            on={actions}
          />
          {onClose && (
            <Button size="sm" variant="ghost" onClick={onClose} aria-label="Close pane">
              <X size={16} />
            </Button>
          )}
        </div>
      </header>

      {/* Toolbar */}
      <div className={clsx("flex flex-wrap items-center gap-3 border-b border-border", split ? "px-4 py-2.5" : "px-7 py-3.5")}>
        <div className="relative min-w-[220px] flex-1">
          <Search size={16} className="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-muted" />
          <label htmlFor={`q-${containerId}`} className="sr-only">
            Search logs
          </label>
          <input
            id={`q-${containerId}`}
            ref={searchRef}
            value={filter.text}
            onChange={(e) => setFilter((f) => ({ ...f, text: e.target.value }))}
            onKeyDown={(e) => e.key === "Escape" && setFilter((f) => ({ ...f, text: "" }))}
            placeholder={mode.kind === "stored" ? "Search stored logs, e.g. timeout" : "Search logs, e.g. timeout"}
            aria-invalid={!!compiled.error}
            className={clsx(
              "h-11 w-full rounded-lg border bg-card pl-10 pr-14 font-mono text-[14px] outline-none placeholder:text-[#8b8b94]",
              compiled.error ? "border-bad" : "border-border focus:border-accent",
            )}
          />
          <button
            type="button"
            aria-pressed={filter.regex}
            onClick={() => setFilter((f) => ({ ...f, regex: !f.regex }))}
            title={filter.regex ? "Regular expression (click for plain text)" : "Plain text (click for a regular expression)"}
            className={clsx(
              "absolute right-2 top-1/2 -translate-y-1/2 rounded-md border px-2 py-0.5 font-mono text-xs",
              filter.regex ? "border-accent/50 bg-accent/15 text-link" : "border-border text-muted hover:text-text",
            )}
          >
            .*
          </button>
        </div>
        <div role="group" aria-label="Level" className="flex flex-wrap gap-1.5 max-md:w-full max-md:flex-nowrap max-md:overflow-x-auto max-md:[scrollbar-width:none]">
          <button
            type="button"
            aria-pressed={filter.levels === null}
            onClick={() => setFilter((f) => ({ ...f, levels: null }))}
            className={clsx(
              "h-10 shrink-0 whitespace-nowrap rounded-lg border px-3 text-[14px] transition-colors",
              filter.levels === null ? "border-[#3f3f46] bg-[#27272a] font-medium text-text" : "border-border text-muted hover:text-text",
            )}
          >
            All <span className="tabular">{buf.entries.length.toLocaleString()}</span>
          </button>
          {ALL_LEVELS.filter((l) => ["error", "warn", "info", "debug"].includes(l) || buf.counts[l] > 0 || filter.levels?.includes(l)).map((l) => {
            const on = filter.levels?.includes(l) ?? false;
            return (
              <button
                key={l || "unknown"}
                type="button"
                aria-pressed={on}
                onClick={() => setFilter((f) => ({ ...f, levels: toggleLevel(f.levels, l) }))}
                title={filter.levels ? "Click to add or remove this level" : "Show only this level; click others to add them"}
                className={clsx(
                  "h-10 shrink-0 whitespace-nowrap rounded-lg border px-3 text-[14px] transition-colors",
                  on ? "border-[#3f3f46] bg-[#27272a] font-medium text-text" : "border-border text-muted hover:text-text",
                )}
              >
                {levelLabel[l]} <span className="tabular">{buf.counts[l].toLocaleString()}</span>
              </button>
            );
          })}
        </div>
        {filter.levels && (
          <p className="basis-full text-[13px] text-muted">
            Showing {filter.levels.map((l) => levelLabel[l].toLowerCase()).join(", ")} only. Click more levels to add them, or{" "}
            <button type="button" className="text-link hover:underline" onClick={() => setFilter((f) => ({ ...f, levels: null }))}>
              show all
            </button>
            .
          </p>
        )}
      </div>
      {compiled.error && (
        <p role="alert" className="border-b border-border bg-bad/10 px-7 py-2 text-sm text-bad">
          Invalid regular expression: {compiled.error}
        </p>
      )}

      <LogList
        prefs={prefs}
        entries={view}
        version={version ?? 0}
        follow={live && paused === null}
        highlight={compiled.highlight}
        loading={(live && stream.status === "connecting" && buf.entries.length === 0) || !!stored?.loading}
        empty={emptyText(mode, live, filter, stream.status, buf.entries.length, stored?.error)}
        onScrolledUp={() => live && paused === null && setPaused(buf.entries.at(-1)?.id ?? 0)}
      />

      {/* Footer */}
      <footer className={clsx("flex flex-wrap items-center justify-between gap-4 border-t border-border text-[14px] text-muted", split ? "px-4 py-2" : "px-7 py-3")}>
        <span role="status">
          {footerText(mode, live, view.length, buf, stream.status, stream.error, paused, stored?.res)}
          {paused !== null && live && (
            <button type="button" onClick={() => setPaused(null)} className="ml-3 inline-flex items-center gap-1 text-link hover:underline">
              <Play size={13} /> Resume
              {stream.buffer.entries.length - stream.buffer.entries.filter((e) => e.id <= paused).length > 0 &&
                ` (${(stream.buffer.entries.length - stream.buffer.entries.filter((e) => e.id <= paused).length).toLocaleString()} new)`}
            </button>
          )}
          {stream.dropped > 0 && live && <span className="ml-3 text-warn">{stream.dropped.toLocaleString()} lines skipped: the connection could not keep up</span>}
        </span>
        {d?.lastAlert && (
          <span className="truncate" title={d.lastAlert.text}>
            <span className="text-bad">●</span> {d.lastAlert.text.replace(/ on .*$/, "")} · {timeAgo(d.lastAlert.ts, now)}
          </span>
        )}
      </footer>
      {flash && (
        <p role="status" className="pointer-events-none absolute bottom-16 left-1/2 z-20 -translate-x-1/2 rounded-lg border border-border bg-[#1f1f24] px-4 py-2 text-sm shadow-xl">
          {flash}
        </p>
      )}
      {containerMenu.dialogs}
      {inspecting && <InspectDialog containerId={containerId} name={c?.name ?? d?.name ?? ""} onClose={() => setInspecting(false)} />}
    </section>
  );
});

function emptyText(mode: Mode, live: boolean, f: Filter, status: string, total: number, err?: string): string {
  if (err) return err;
  if (!live) return f.text ? "No stored lines match." : "No stored lines in this range.";
  if (mode.kind !== "live" && total === 0 && status === "live") return "No lines in this time range.";
  if (total > 0) return "No lines match the filter.";
  if (status === "error") return "";
  if (status === "ended") return "The container has no log output yet.";
  return "Waiting for log lines…";
}

function footerText(mode: Mode, live: boolean, shown: number, buf: LogBuffer, status: string, error: string, paused: number | null, res?: LogSearchResult): string {
  if (mode.kind === "stored" || (mode.kind === "range" && !live)) {
    if (!res) return "Searching stored logs…";
    return `${shown.toLocaleString()} stored lines${res.more ? " (newest shown; narrow the search for older ones)" : ""}${res.partial ? " · regex search stopped early" : ""} · ${res.tookMs} ms`;
  }
  if (mode.kind === "jump") return `${shown.toLocaleString()} stored lines around ${new Date(mode.ts).toLocaleString()}`;
  const since = mode.kind === "since" ? ` since ${new Date(mode.from).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}` : mode.kind === "range" ? ` from ${new Date(mode.from).toLocaleString()} to ${new Date(mode.to).toLocaleString()}` : "";
  const base = `${shown.toLocaleString()} of ${buf.total.toLocaleString()} lines${since}`;
  if (status === "error") return `${base} · ${error}`;
  if (status === "ended") return `${base} · stream ended (container stopped)`;
  if (status === "connecting") return `${base} · connecting…`;
  return `${base} · ${paused === null ? "following" : "paused"}`;
}

/** The virtualised list. Follows the end while `follow` is on. */
/** An entry as shown: folded repeats carry their count. */
type Shown = Entry & { repeat?: number };

function LogList({
  prefs,
  entries,
  version,
  follow,
  highlight,
  loading,
  empty,
  onScrolledUp,
}: {
  prefs: LogPrefs;
  entries: Shown[];
  version: number;
  follow: boolean;
  highlight: RegExp | null;
  loading: boolean;
  empty: string;
  onScrolledUp: () => void;
}) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const [expanded, setExpanded] = useState<Set<number>>(new Set());
  const programmatic = useRef(false);
  const v = useVirtualizer({
    count: entries.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => 30,
    overscan: 25,
    getItemKey: (i) => entries[i]?.id ?? i,
  });

  // Stick to the bottom when following.
  useEffect(() => {
    if (!follow || entries.length === 0) return;
    programmatic.current = true;
    v.scrollToIndex(entries.length - 1, { align: "end" });
    const t = requestAnimationFrame(() => {
      programmatic.current = false;
    });
    return () => cancelAnimationFrame(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [version, follow, entries.length]);

  const onScroll = () => {
    const el = scrollRef.current;
    if (!el || programmatic.current) return;
    const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
    if (!atBottom && follow) onScrolledUp();
  };

  const toggle = (id: number) =>
    setExpanded((s) => {
      const n = new Set(s);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });

  return (
    <div className="relative min-h-0 flex-1">
      <div
        ref={scrollRef}
        onScroll={onScroll}
        onWheel={(e) => e.deltaY < 0 && follow && onScrolledUp()}
        className={clsx("absolute inset-0 overflow-y-auto py-2", !prefs.wrap && "overflow-x-auto")}
        role="log"
        aria-live="off"
      >
        {entries.length === 0 ? (
          <p className="px-7 py-6 text-[15px] text-muted">{loading ? "Loading…" : empty}</p>
        ) : (
          <div style={{ height: v.getTotalSize(), position: "relative" }}>
            {v.getVirtualItems().map((it) => {
              const e = entries[it.index];
              return (
                <div
                  key={it.key}
                  data-index={it.index}
                  ref={v.measureElement}
                  style={{ position: "absolute", top: 0, left: 0, minWidth: "100%", width: prefs.wrap ? "100%" : "max-content", transform: `translateY(${it.start}px)` }}
                >
                  <Row e={e} open={expanded.has(e.id)} onToggle={toggle} highlight={highlight} prefs={prefs} />
                </div>
              );
            })}
          </div>
        )}
      </div>
      {!follow && entries.length > 0 && (
        <button
          type="button"
          onClick={() => v.scrollToIndex(entries.length - 1, { align: "end" })}
          className="absolute bottom-4 right-6 flex items-center gap-1.5 rounded-full border border-border bg-card px-3 py-1.5 text-sm text-muted shadow-lg hover:text-text"
        >
          <ArrowDown size={14} /> Latest
        </button>
      )}
    </div>
  );
}

const fontClass: Record<LogPrefs["fontSize"], [string, string]> = {
  sm: ["text-[12px]", "leading-5"],
  md: ["text-[13px] md:text-[14px]", "leading-6"],
  lg: ["text-[15px] md:text-[16px]", "leading-7"],
};


const Row = memo(function Row({ e, open, onToggle, highlight, prefs }: { e: Shown; open: boolean; onToggle: (id: number) => void; highlight: RegExp | null; prefs: LogPrefs }) {
  const json = open ? prettyJSON(e.msg) : null;
  const readable = prefs.readable ? readableJSON(e.msg) : null;
  const [size, leading] = fontClass[prefs.fontSize];
  const text = prefs.wrap ? "whitespace-pre-wrap break-all" : "whitespace-pre";
  return (
    <div className={clsx("group px-4 font-mono md:px-7", size, prefs.compact ? "leading-5" : leading, prefs.highlightErrors && e.level === "error" && "bg-bad/[0.07]")}>
      <button
        type="button"
        onClick={() => onToggle(e.id)}
        aria-expanded={open}
        className={clsx("flex w-full gap-x-3 text-left hover:bg-white/[0.02] md:gap-5", prefs.compact ? "py-0" : "py-[3px]", prefs.wrap ? "flex-wrap md:flex-nowrap" : "flex-nowrap")}
      >
        {prefs.timestamps && (
          <time dateTime={new Date(e.ts).toISOString()} title={new Date(e.ts).toLocaleString()} className="shrink-0 whitespace-nowrap text-muted" style={{ minWidth: `${timeWidth(prefs)}ch` }}>
            {formatLogTime(e.ts, prefs)}
          </time>
        )}
        {prefs.levelDot ? (
          <span className="flex w-3 shrink-0 items-center justify-center self-stretch" title={e.level || (e.stream === "err" ? "stderr" : "no level")}>
            <span className={clsx("size-2 rounded-full", levelDot[e.level], !e.level && e.stream === "err" && "bg-bad/70")} />
          </span>
        ) : (
          <span className={clsx("shrink-0 uppercase md:w-[52px]", levelText[e.level])}>{e.level || (e.stream === "err" ? "err" : "")}</span>
        )}
        {prefs.streamLabels && (
          <span className={clsx("shrink-0 self-start rounded px-1 text-[0.8em] leading-[1.6]", e.stream === "err" ? "bg-bad/15 text-bad" : "bg-[#27272a] text-muted")}>{e.stream}</span>
        )}
        <span className={clsx("min-w-0 flex-1 text-text md:basis-auto", text, prefs.wrap && "basis-full")}>
          {readable ? (
            <>
              <Hl text={readable.lead} re={highlight} />
              {readable.fields.map(([k, v]) => (
                <span key={k} className="ml-3 text-muted">
                  {k}=<span className="text-[#d4d4d8]">{v}</span>
                </span>
              ))}
            </>
          ) : (
            <Hl text={e.msg} re={highlight} color={prefs.colors ? e.color : undefined} />
          )}
          {e.repeat && e.repeat > 1 && (
            <span className="ml-2 rounded bg-[#27272a] px-1.5 font-sans text-[12px] text-muted" title={`The same line ${e.repeat} times in a row`}>
              ×{e.repeat}
            </span>
          )}
          {e.cont.length > 0 &&
            (open || e.cont.length <= 6 ? (
              e.cont.map((c, i) => (
                <span key={i} className="block text-[#d4d4d8]">
                  <Hl text={c} re={highlight} color={prefs.colors ? e.contColor?.[i] : undefined} />
                </span>
              ))
            ) : (
              <>
                {e.cont.slice(0, 3).map((c, i) => (
                  <span key={i} className="block text-[#d4d4d8]">
                    <Hl text={c} re={highlight} color={prefs.colors ? e.contColor?.[i] : undefined} />
                  </span>
                ))}
                <span className="block text-muted">… {e.cont.length - 3} more lines (click to expand)</span>
              </>
            ))}
        </span>
      </button>
      {open && (
        <div className={clsx("mb-2 rounded-lg border border-border bg-[#0e0e10] p-3 text-[13px]", prefs.timestamps && "md:ml-[176px]")}>
          <p className="mb-2 font-sans text-muted">
            {new Date(e.ts).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "medium" })}.{String(e.ts % 1000).padStart(3, "0")} · {e.stream === "err" ? "stderr" : "stdout"}
            <button type="button" className="ml-3 text-link hover:underline" onClick={() => navigator.clipboard?.writeText([e.msg, ...e.cont].join("\n")).catch(() => {})}>
              Copy
            </button>
          </p>
          {json && <pre className="whitespace-pre-wrap break-all text-[#d4d4d8]">{json}</pre>}
        </div>
      )}
    </div>
  );
});


function Tick({ on }: { on: boolean }) {
  return <span className={clsx("size-4 shrink-0 rounded border text-center text-[11px] leading-[14px]", on ? "border-accent bg-accent text-bg" : "border-[#3f3f46]")}>{on ? "✓" : ""}</span>;
}

/** How lines look: saved in this browser, shared by every pane. */
function ViewMenu({ prefs, split }: { prefs: LogPrefs; split?: boolean }) {
  const toggles: { key: keyof LogPrefs; label: string; hint: string }[] = [
    { key: "wrap", label: "Soft wrap", hint: "Wrap long lines instead of scrolling sideways" },
    { key: "timestamps", label: "Timestamps", hint: "When each line was written" },
    { key: "showDate", label: "Show the date", hint: "Date as well as time" },
    { key: "compact", label: "Compact", hint: "Tighter rows, so more lines fit" },
    { key: "highlightErrors", label: "Highlight errors", hint: "Tint error rows" },
    { key: "colors", label: "App colours", hint: "Colours the app wrote itself" },
    { key: "fold", label: "Fold repeated lines", hint: "The same line in a row shows once, with a count" },
    { key: "readable", label: "Readable JSON", hint: "Lead a JSON line with its message" },
  ];
  return (
    <Menu.Root>
      <Menu.Trigger asChild>
        <Button size={split ? "sm" : "md"} className="px-3" title="How lines look" aria-label="View options">
          <SlidersHorizontal size={15} />
        </Button>
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content align="end" sideOffset={6} className="z-50 w-72 rounded-lg border border-border bg-card p-1 shadow-xl">
          <Menu.Label className="px-3 pb-1 pt-2 text-[12px] font-medium uppercase tracking-wider text-muted">Font size</Menu.Label>
          <Menu.RadioGroup value={prefs.fontSize} onValueChange={(v) => setLogPrefs({ fontSize: v as LogPrefs["fontSize"] })} className="flex gap-1 px-2 pb-2">
            {(["sm", "md", "lg"] as const).map((f) => (
              <Menu.RadioItem
                key={f}
                value={f}
                onSelect={(ev) => ev.preventDefault()}
                className={clsx(
                  "flex-1 cursor-pointer rounded-md px-2 py-1.5 text-center text-sm outline-none data-[highlighted]:bg-[#1f1f24]",
                  prefs.fontSize === f ? "bg-[#27272a] font-medium text-text" : "text-muted",
                )}
              >
                {{ sm: "Small", md: "Medium", lg: "Large" }[f]}
              </Menu.RadioItem>
            ))}
          </Menu.RadioGroup>
          <Menu.Separator className="my-1 h-px bg-divider" />
          {toggles.map((t) => (
            <Menu.CheckboxItem
              key={t.key}
              checked={prefs[t.key] as boolean}
              disabled={t.key === "showDate" && !prefs.timestamps}
              onCheckedChange={(v) => setLogPrefs({ [t.key]: v === true })}
              onSelect={(ev) => ev.preventDefault()}
              className={clsx(menuItem, "data-[disabled]:cursor-default data-[disabled]:opacity-50")}
            >
              <Tick on={prefs[t.key] as boolean} />
              <span className="min-w-0">
                <span className="block">{t.label}</span>
                <span className="block text-xs text-muted">{t.hint}</span>
              </span>
            </Menu.CheckboxItem>
          ))}
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  );
}

/** A line's text: search hits marked, or in the app's own colours. */
function Hl({ text, re, color }: { text: string; re: RegExp | null; color?: string }) {
  if (!re) return color ? <AnsiHtml text={color} /> : <>{text}</>;
  return (
    <>
      {highlightParts(text, re).map((p, i) =>
        p.hit ? (
          <mark key={i} className="rounded-sm bg-warn/30 text-text">
            {p.text}
          </mark>
        ) : (
          <span key={i}>{p.text}</span>
        ),
      )}
    </>
  );
}

/** The container right now: network and disk rates, and CPU and memory with
 * the last hour as small bars (refreshed every 30 s, the numbers live). */
function LiveStats({ c, compact, host }: { c: ContainerRow; compact?: boolean; host?: { cores: number; ramBytes: number } }) {
  const q = useContainerSeries(c.id);
  const cell = "flex items-center gap-2 rounded-md border border-border px-2.5 py-1 text-[13px]";
  return (
    <div className={clsx("mt-2 flex flex-wrap gap-2", compact && "text-[12px]")}>
      <span className={clsx(cell, "max-md:hidden")} title="Network: received and sent per second">
        <span className="text-muted">NET</span>
        <span className="tabular">↓ {rate(c.netRx)}</span>
        <span className="tabular">↑ {rate(c.netTx)}</span>
      </span>
      <span className={clsx(cell, "max-md:hidden")} title="Disk: read and written per second">
        <span className="text-muted">DISK</span>
        <span className="tabular">r {rate(c.blkRead)}</span>
        <span className="tabular">w {rate(c.blkWrite)}</span>
      </span>
      <span className={cell}>
        <span className="text-muted">CPU</span>
        <span className="tabular text-right" title="Share of the whole server's CPU">
          {cpuPct(c.cpu)}{host?.cores ? <span className="text-muted"> of {host.cores} cores</span> : null}
        </span>
        {!compact && (
          <span className="w-24">
            <MiniBars values={q.data?.cpu ?? []} color="#60a5fa" height={16} bars={30} label="CPU, last hour" />
          </span>
        )}
      </span>
      <span className={cell}>
        <span className="text-muted">MEM</span>
        <span className="tabular">
          {bytes(c.mem)}
          {c.memLimit > 0 && (!host?.ramBytes || c.memLimit < host.ramBytes * 0.95) ? (
            <span className="text-muted" title="The container's memory limit"> / {bytes(c.memLimit)} limit</span>
          ) : host?.ramBytes ? (
            <span className="text-muted" title="The server's memory"> / {bytes(host.ramBytes)}</span>
          ) : null}
        </span>
        {!compact && (
          <span className="w-24">
            <MiniBars values={q.data?.mem ?? []} max={c.memLimit || undefined} color="#a78bfa" height={16} bars={30} label="Memory, last hour" />
          </span>
        )}
      </span>
    </div>
  );
}

/** A few made-up lines drawn exactly like the viewer draws them, for the
 * preview in Settings → Log viewer. */
export function LogPreview({ prefs }: { prefs: LogPrefs }) {
  const [open, setOpen] = useState<Set<number>>(new Set());
  const base = useMemo(() => Date.now() - 60_000, []);
  const sample: Shown[] = useMemo(() => {
    const e = (i: number, level: LogLevel, msg: string, stream: "out" | "err" = "out", cont: string[] = []): Entry => ({ id: i, ts: base + i * 1730, stream, level, msg, cont });
    const list: Entry[] = [
      { ...e(1, "info", "[INF] server listening on :8080"), color: "\x1b[36m[INF]\x1b[0m server listening on \x1b[1m:8080\x1b[0m" },
      e(2, "warn", "slow query: SELECT * FROM photos took 1840 ms"),
      e(3, "error", "request failed: connection refused", "err", ["    at Db.connect (db.ts:41:7)", "    at async Worker.run (worker.ts:12:3)"]),
      e(4, "info", '{"time":"2026-12-18T21:35:39Z","level":"info","msg":"GET /api/orders","status":200,"duration_ms":42}'),
      e(5, "debug", "health check passed"),
      e(6, "debug", "health check passed"),
      e(7, "debug", "health check passed"),
      e(8, "info", "This is a long line that wraps when soft wrap is on and scrolls sideways when it is off, so you can see what each choice looks like with your font size."),
    ];
    return prefs.fold ? foldRepeats(list) : list;
  }, [base, prefs.fold]);
  const toggle = (id: number) =>
    setOpen((s) => {
      const n = new Set(s);
      if (!n.delete(id)) n.add(id);
      return n;
    });
  return (
    <div className={clsx("rounded-lg border border-border bg-[#0b0b0d] py-2", !prefs.wrap && "overflow-x-auto")} aria-label="Preview">
      <div className={prefs.wrap ? undefined : "w-max min-w-full"}>
        {sample.map((x) => (
          <Row key={x.id} e={x} open={open.has(x.id)} onToggle={toggle} highlight={null} prefs={prefs} />
        ))}
      </div>
    </div>
  );
}

const menuItem = "flex cursor-pointer items-center gap-2.5 rounded-md px-3 py-2 text-sm outline-none data-[highlighted]:bg-[#1f1f24] data-[disabled]:cursor-default data-[disabled]:opacity-50";

function Keys({ k }: { k: string[] }) {
  return (
    <span className="ml-auto hidden gap-1 pl-4 md:flex">
      {k.map((x) => (
        <kbd key={x} className="rounded border border-border px-1.5 font-mono text-[11px] text-muted">
          {x}
        </kbd>
      ))}
    </span>
  );
}

/** The pane's ⋮ menu, grouped like the shortcuts it lists. */
function MoreMenu({
  containerItems,
  keys,
  split,
  pinned,
  admin,
  storesLogs,
  containerId,
  shown,
  on,
}: {
  containerItems: ReactNode;
  /** Single-key shortcuts are on, so show them. */
  keys: boolean;
  split: boolean;
  pinned: boolean;
  admin: boolean;
  storesLogs: boolean;
  containerId: number;
  shown: number;
  on: Record<"search" | "pin" | "clear" | "download" | "copyLogs" | "copyLink" | "inspect", () => void>;
}) {
  const label = "px-3 pb-1 pt-2 text-[11px] font-semibold uppercase tracking-wider text-muted";
  return (
    <Menu.Root>
      <Menu.Trigger asChild>
        <Button size={split ? "sm" : "md"} aria-label="More log actions" className="px-3">
          <EllipsisVertical size={16} />
        </Button>
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content align="end" sideOffset={6} className="z-50 max-h-[var(--radix-dropdown-menu-content-available-height)] min-w-64 overflow-y-auto rounded-lg border border-border bg-card p-1 shadow-xl">
          <Menu.Label className={label}>Logs</Menu.Label>
          <Menu.Item className={menuItem} onSelect={on.search}>
            <Search size={15} /> Search <Keys k={["Ctrl", "F"]} />
          </Menu.Item>
          <Menu.Item className={menuItem} onSelect={on.pin}>
            <Pin size={15} /> {pinned ? "Unpin" : "Pin"} {keys && <Keys k={["P"]} />}
          </Menu.Item>
          <Menu.Item className={menuItem} onSelect={on.clear}>
            <Eraser size={15} /> Clear <Keys k={["Ctrl", "Shift", "L"]} />
          </Menu.Item>
          <Menu.Separator className="my-1 h-px bg-divider" />
          <Menu.Label className={label}>Export</Menu.Label>
          <Menu.Item className={menuItem} onSelect={on.download}>
            <Download size={15} /> Download ({shown.toLocaleString()} lines) {keys && <Keys k={["D"]} />}
          </Menu.Item>
          {storesLogs && (
            <Menu.Item asChild className={menuItem}>
              <a href={`/api/logs/export?container=${containerId}`} download>
                <Download size={15} /> All stored lines
              </a>
            </Menu.Item>
          )}
          <Menu.Item className={menuItem} onSelect={on.copyLogs}>
            <Copy size={15} /> Copy logs {keys && <Keys k={["C"]} />}
          </Menu.Item>
          <Menu.Item className={menuItem} onSelect={on.copyLink}>
            <Link2 size={15} /> Copy link to these logs
          </Menu.Item>
          <Menu.Separator className="my-1 h-px bg-divider" />
          <Menu.Label className={label}>Container</Menu.Label>
          <Menu.Item className={menuItem} onSelect={on.inspect} disabled={!admin} title={admin ? undefined : "Admins only"}>
            <Info size={15} /> Inspect {keys && <Keys k={["I"]} />}
          </Menu.Item>
          {containerItems}
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  );
}

const presets: { label: string; short: string; ms: number }[] = [
  { label: "Last 15 minutes", short: "15 min", ms: 15 * 60_000 },
  { label: "Last hour", short: "1 hour", ms: 3_600_000 },
  { label: "Last 6 hours", short: "6 hours", ms: 6 * 3_600_000 },
  { label: "Last 24 hours", short: "24 hours", ms: 24 * 3_600_000 },
];

/** Time range, streams and levels, in one menu next to Live. */
function RangeMenu({
  mode,
  setMode,
  keeps,
  filter,
  setFilter,
  counts,
  split,
}: {
  mode: Mode;
  setMode: (m: Mode) => void;
  keeps: boolean;
  filter: Filter;
  setFilter: (f: (old: Filter) => Filter) => void;
  counts: Record<LogLevel, number>;
  split: boolean;
}) {
  const [custom, setCustom] = useState(false);
  const [jumping, setJumping] = useState(false);
  const label =
    mode.kind === "live" ? "Live" : mode.kind === "since" ? mode.label : mode.kind === "range" ? "Custom" : mode.kind === "stored" ? "Stored" : new Date(mode.ts).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  const head = "px-3 pb-1 pt-2 text-[11px] font-semibold uppercase tracking-wider text-muted";
  const tick = (on: boolean) => <Check size={14} className={on ? "text-text" : "invisible"} aria-hidden />;
  return (
    <>
      <Menu.Root>
        <Menu.Trigger asChild>
          <Button size={split ? "sm" : "md"} aria-label={`Time range and filters: ${label}`}>
            <Clock size={15} /> {label}
            <span className="flex gap-0.5" aria-hidden title="Streams shown">
              <span className={clsx("size-2 rounded-full", filter.stream !== "err" ? "bg-[#60a5fa]" : "bg-[#3f3f46]")} />
              <span className={clsx("size-2 rounded-full", filter.stream !== "out" ? "bg-bad" : "bg-[#3f3f46]")} />
            </span>
            <ChevronDown size={14} className="text-muted" />
          </Button>
        </Menu.Trigger>
        <Menu.Portal>
          <Menu.Content align="start" sideOffset={6} className="z-50 max-h-[var(--radix-dropdown-menu-content-available-height)] min-w-60 overflow-y-auto rounded-lg border border-border bg-card p-1 shadow-xl">
            <Menu.Label className={head}>Time range</Menu.Label>
            <Menu.Item className={menuItem} onSelect={() => setMode({ kind: "live" })}>
              {tick(mode.kind === "live")} Live
            </Menu.Item>
            {presets.map((p) => (
              <Menu.Item key={p.ms} className={menuItem} onSelect={() => setMode({ kind: "since", from: Date.now() - p.ms, label: p.short })}>
                {tick(mode.kind === "since" && mode.label === p.short)} {p.label}
              </Menu.Item>
            ))}
            <Menu.Item className={menuItem} onSelect={() => setCustom(true)}>
              {tick(mode.kind === "range")} <CalendarRange size={15} className="-ml-0.5" /> Custom range…
            </Menu.Item>
            {keeps ? (
              <>
                <Menu.Item className={menuItem} onSelect={() => setMode({ kind: "stored" })}>
                  {tick(mode.kind === "stored")} All stored logs
                </Menu.Item>
                <Menu.Item className={menuItem} onSelect={() => setJumping(true)}>
                  {tick(mode.kind === "jump")} Jump to a time…
                </Menu.Item>
              </>
            ) : (
              <p className="max-w-60 px-3 pb-2 pt-1 text-xs text-muted">Not stored: only what Docker still has. Turn on log storage in the server's settings to search older logs.</p>
            )}
            <Menu.Separator className="my-1 h-px bg-divider" />
            <Menu.Label className={head}>Streams</Menu.Label>
            {(
              [
                ["all", "stdout and stderr"],
                ["out", "Only stdout"],
                ["err", "Only stderr"],
              ] as const
            ).map(([v, text]) => (
              <Menu.Item key={v} className={menuItem} onSelect={(e) => (e.preventDefault(), setFilter((f) => ({ ...f, stream: v })))}>
                {tick(filter.stream === v)} {text}
              </Menu.Item>
            ))}
            <Menu.Separator className="my-1 h-px bg-divider" />
            <Menu.Label className={head}>Levels</Menu.Label>
            <Menu.Item className={menuItem} onSelect={(e) => (e.preventDefault(), setFilter((f) => ({ ...f, levels: null })))}>
              {tick(filter.levels === null)} All levels
            </Menu.Item>
            {ALL_LEVELS.map((l) => {
              const on = filter.levels === null || filter.levels.includes(l);
              return (
                <Menu.CheckboxItem
                  key={l || "unknown"}
                  checked={on}
                  className={menuItem}
                  onSelect={(e) => e.preventDefault()}
                  onCheckedChange={() =>
                    setFilter((f) => {
                      // Unticking one level while all show keeps the others.
                      const cur = f.levels ?? ALL_LEVELS;
                      const next = cur.includes(l) ? cur.filter((x) => x !== l) : [...cur, l];
                      return { ...f, levels: next.length === ALL_LEVELS.length ? null : next };
                    })
                  }
                >
                  {tick(on)}
                  <span className={clsx("min-w-0 flex-1", levelText[l])}>{levelLabel[l]}</span>
                  <span className="tabular text-xs text-muted">{counts[l].toLocaleString()}</span>
                </Menu.CheckboxItem>
              );
            })}
          </Menu.Content>
        </Menu.Portal>
      </Menu.Root>
      {jumping && (
        <JumpTo
          onClose={() => setJumping(false)}
          onPick={(ts) => {
            setMode({ kind: "jump", ts });
            setJumping(false);
          }}
        />
      )}
      {custom && (
        <CustomRange
          keeps={keeps}
          onClose={() => setCustom(false)}
          onPick={(from, to) => {
            setMode({ kind: "range", from, to });
            setCustom(false);
          }}
        />
      )}
    </>
  );
}

/** Local time in the shape a datetime-local input wants. */
function localInput(ms: number): string {
  return new Date(ms - new Date(ms).getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}

/** Stored lines around one moment. */
function JumpTo({ onClose, onPick }: { onClose: () => void; onPick: (ts: number) => void }) {
  const [when, setWhen] = useState(localInput(Date.now()));
  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title="Jump to a time" description="Shows the stored lines around that moment.">
      <form
        className="mt-4 space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          const ts = new Date(when).getTime();
          if (!Number.isNaN(ts)) onPick(ts);
        }}
      >
        <label className="block text-[15px]">
          Time
          <input type="datetime-local" step="1" required value={when} onChange={(e) => setWhen(e.target.value)} className="mt-1.5 h-11 w-full rounded-lg border border-border bg-input px-3 [color-scheme:dark]" />
        </label>
        <div className="flex justify-end gap-3">
          <Button type="button" variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary">
            Jump
          </Button>
        </div>
      </form>
    </Modal>
  );
}

/** From and to, in local time. Without stored logs only what Docker still
 * has can be shown (the tail since "from", cut at "to"). */
function CustomRange({ keeps, onClose, onPick }: { keeps: boolean; onClose: () => void; onPick: (from: number, to: number) => void }) {
  const [from, setFrom] = useState(localInput(Date.now() - 3_600_000));
  const [to, setTo] = useState(localInput(Date.now()));
  const [error, setError] = useState("");
  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title="Custom range" description={keeps ? "Read from stored logs." : "This container's logs aren't stored, so this shows what Docker still has: up to 5,000 lines from the start, cut at the end."}>
      <form
        className="mt-4 space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          const f = new Date(from).getTime();
          const t = new Date(to).getTime();
          if (Number.isNaN(f) || Number.isNaN(t) || t <= f) {
            setError("Pick a start before the end.");
            return;
          }
          onPick(f, t);
        }}
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <label className="block text-[15px]">
            From
            <input type="datetime-local" required value={from} onChange={(e) => setFrom(e.target.value)} className="mt-1.5 h-11 w-full rounded-lg border border-border bg-input px-3 [color-scheme:dark]" />
          </label>
          <label className="block text-[15px]">
            To
            <input type="datetime-local" required value={to} onChange={(e) => setTo(e.target.value)} className="mt-1.5 h-11 w-full rounded-lg border border-border bg-input px-3 [color-scheme:dark]" />
          </label>
        </div>
        {error && (
          <p role="alert" className="text-sm text-bad">
            {error}
          </p>
        )}
        <div className="flex justify-end gap-3">
          <Button type="button" variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary">
            Show
          </Button>
        </div>
      </form>
    </Modal>
  );
}

/** `docker inspect` for the container, with secret-looking environment
 * values already masked by the agent. */
function InspectDialog({ containerId, name, onClose }: { containerId: number; name: string; onClose: () => void }) {
  const q = useQuery({ queryKey: ["inspect", containerId], queryFn: () => api<unknown>(`/api/containers/${containerId}/inspect`), staleTime: 0, retry: false });
  const text = q.data ? JSON.stringify(q.data, null, 2) : "";
  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title={`Inspect ${name}`} description="docker inspect, with environment values that look like secrets masked on the server." wide>
      <div className="mt-4">
        {q.isLoading ? (
          <p className="text-sm text-muted">Asking the agent…</p>
        ) : q.error ? (
          <p role="alert" className="text-sm text-bad">
            {q.error instanceof Error ? q.error.message : "Could not inspect"}
          </p>
        ) : (
          <>
            <pre className="max-h-[60vh] overflow-auto rounded-lg border border-border bg-[#0b0b0d] p-3 font-mono text-[12.5px] leading-5 text-[#d4d4d8]">{text}</pre>
            <div className="mt-3 flex justify-end">
              <Button size="sm" onClick={() => navigator.clipboard?.writeText(text).catch(() => {})}>
                <Copy size={14} /> Copy
              </Button>
            </div>
          </>
        )}
      </div>
    </Modal>
  );
}

/** The Docker containers that had this name: the current one, and the ones
 * it replaced (compose up, an update). An earlier one's logs come from the
 * log store, if logs were kept; Docker removed them with the container. */
function History({ containerId, keeps, now, onPick, onCurrent }: { containerId: number; keeps: boolean; now: number; onPick: (from: number, to: number) => void; onCurrent: () => void }) {
  const q = useQuery({
    queryKey: ["instances", containerId],
    queryFn: () => api<ContainerInstance[]>(`/api/containers/${containerId}/instances`),
    refetchInterval: 60_000,
  });
  const list = q.data ?? [];
  if (list.length < 2) return null;
  const stateColor = (st: string) => (st === "running" ? "text-ok" : st === "removed" ? "text-muted" : "text-bad");
  return (
    <Menu.Root>
      <Menu.Trigger
        className="flex h-7 items-center gap-1 rounded-full border border-border bg-[#27272a] px-2 text-[13px] font-semibold text-text hover:border-[#3f3f46]"
        aria-label={`${list.length} containers have had this name`}
        title="Earlier containers with this name"
      >
        {list.length} <ChevronDown size={13} />
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content align="start" sideOffset={6} className="z-50 w-80 rounded-lg border border-border bg-card p-1 shadow-xl">
          <Menu.Label className="px-3 pb-1 pt-2 text-[13px] text-muted">{list.length} containers have had this name</Menu.Label>
          {list.map((x) => (
            <Menu.Item
              key={x.dockerId}
              disabled={!x.current && !keeps}
              className={clsx(menuItem, "items-start")}
              onSelect={() => (x.current ? onCurrent() : onPick(x.created ? Math.min(x.created * 1000, x.firstSeen) : x.firstSeen - 60_000, x.lastSeen))}
              title={!x.current && !keeps ? "Its logs went with it: turn on log storage to keep the logs of replaced containers" : x.image}
            >
              <span className={clsx("mt-1.5 size-2 shrink-0 rounded-full", x.state === "running" ? "bg-ok" : x.state === "removed" ? "bg-[#52525b]" : "bg-bad")} aria-hidden />
              <span className="min-w-0 flex-1">
                <span className="block truncate font-mono">{x.dockerId.slice(0, 12)}</span>
                <span className="block truncate text-xs text-muted">{x.image}</span>
              </span>
              <span className="shrink-0 text-right text-xs">
                <span className={clsx("block", stateColor(x.state))}>{x.current ? `${x.state} · now` : x.state}</span>
                <span className="block text-muted">{timeAgo(x.firstSeen, now)}</span>
              </span>
            </Menu.Item>
          ))}
          {!keeps && <p className="px-3 pb-2 pt-1 text-xs text-muted">Docker deletes a container's logs with it. Turn on log storage for this server to read replaced containers' logs.</p>}
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  );
}
