import * as Menu from "@radix-ui/react-dropdown-menu";
import { useVirtualizer } from "@tanstack/react-virtual";
import { clsx } from "clsx";
import { ArrowDown, Clock, Columns2, Download, Pause, Play, Search, SlidersHorizontal, Terminal as TerminalIcon, X } from "lucide-react";
import { forwardRef, memo, useEffect, useImperativeHandle, useMemo, useRef, useState } from "react";
import { api } from "../../lib/api";
import { bytes, rate, shortDuration, timeAgo } from "../../lib/format";
import { isCrashLooping } from "../../lib/live";
import { compileFilter, type Entry, type Filter, highlightParts, LogBuffer, type LogLevel, prettyJSON, toLogFile } from "../../lib/logs";
import { foldRepeats, formatLogTime, type LogPrefs, readableJSON, setLogPrefs, useLogPrefs } from "../../lib/logPrefs";
import { useContainer, useContainerSeries } from "../../lib/queries";
import type { ContainerRow, LogSearchResult } from "../../lib/types";
import { useLogStream } from "../../lib/useLogStream";
import { ContainerActions } from "../ContainerActions";
import { MiniBars } from "../MiniBars";
import { Button, EmptyState, Pill } from "../ui";

const LEVELS: { key: LogLevel | "all"; label: string }[] = [
  { key: "all", label: "All" },
  { key: "error", label: "Error" },
  { key: "warn", label: "Warn" },
  { key: "info", label: "Info" },
  { key: "debug", label: "Debug" },
];

const levelText: Record<LogLevel, string> = { error: "text-bad", warn: "text-warn", info: "text-accent", debug: "text-muted", "": "text-muted" };
const levelDot: Record<LogLevel, string> = { error: "bg-bad", warn: "bg-warn", info: "bg-ok", debug: "bg-[#71717a]", "": "bg-[#3f3f46]" };

/** Characters the time column needs, so rows line up. */
function timeWidth(p: LogPrefs): number {
  return (p.timeFormat === "12h" ? 15 : 12) + (p.showDate ? 11 : 0);
}

export interface PaneHandle {
  focusSearch: () => void;
}

type Mode = { kind: "live" } | { kind: "stored" } | { kind: "jump"; ts: number };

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
  const stream = useLogStream(containerId, running);
  const detail = useContainer(containerId);
  const [paused, setPaused] = useState<number | null>(null); // id of the last entry shown while paused
  const [filter, setFilter] = useState<Filter>({ text: "", regex: false, level: "all" });
  const [mode, setMode] = useState<Mode>({ kind: "live" });
  const [stored, setStored] = useState<{ buf: LogBuffer; res?: LogSearchResult; loading: boolean; error: string } | null>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  useImperativeHandle(ref, () => ({ focusSearch: () => searchRef.current?.focus() }), []);

  // Reset per container.
  useEffect(() => {
    setPaused(null);
    setMode({ kind: "live" });
    setStored(null);
  }, [containerId]);

  const compiled = useMemo(() => compileFilter(filter), [filter]);
  const live = mode.kind === "live";
  const buf = live ? stream.buffer : (stored?.buf ?? new LogBuffer());
  const version = live ? stream.version : stored?.buf.version;

  const prefs = useLogPrefs();
  const view = useMemo((): Shown[] => {
    let list = buf.entries;
    if (live && paused !== null) list = list.filter((e) => e.id <= paused);
    if (filter.text || filter.level !== "all") list = list.filter(compiled.test);
    return prefs.fold ? foldRepeats(list) : list;
    // version tracks in-place changes to the buffer
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [buf, version, paused, compiled, live, prefs.fold]);

  // Stored search: runs when the query changes (debounced) in stored mode.
  useEffect(() => {
    if (mode.kind === "live" || !containerId) return;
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
          if (filter.level !== "all") p.set("level", filter.level);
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
  }, [mode, containerId, filter.text, filter.regex, filter.level, compiled.error]);

  function download() {
    const name = `${container?.name ?? "logs"}-${new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19)}.log`;
    const blob = new Blob([toLogFile(view)], { type: "text/plain" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = name;
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  }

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
  const storeDays = d?.storesLogs ? "stored" : "";

  return (
    <section
      onMouseDown={onFocus}
      aria-label={`Logs of ${c?.name ?? "container"}`}
      className={clsx("flex min-h-0 min-w-0 flex-1 flex-col", split && "border-l border-border first:border-l-0", active && split && "ring-1 ring-inset ring-accent/40")}
    >
      {/* Header */}
      <header className={clsx("flex flex-wrap items-start justify-between gap-4 border-b border-border", split ? "px-4 py-3" : "px-7 py-5")}>
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-3">
            <h1 className={clsx("font-mono font-semibold", split ? "text-lg" : "text-[24px]")}>{c?.name ?? d?.name ?? "…"}</h1>
            <span className="text-muted">on {c?.systemName ?? d?.systemName}</span>
            {looping && c && <Pill tone="warn">Restarted {c.restartCount}× · up {shortDuration(now / 1000 - c.startedAt)}</Pill>}
            {c && c.state !== "running" && <Pill tone="neutral">{c.state === "exited" ? "Stopped" : c.state}</Pill>}
          </div>
          {c && !split && (
            <p className="mt-1 truncate font-mono text-[14px] text-muted" title={c.image}>
              {c.image}
            </p>
          )}
          {c && c.state === "running" && <LiveStats c={c} compact={split} />}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {live && (
            <Button size={split ? "sm" : "md"} onClick={() => setPaused((p) => (p === null ? (buf.entries.at(-1)?.id ?? 0) : null))} aria-pressed={paused === null} title={paused === null ? "Pause the tail" : "Resume the tail"}>
              {paused === null ? (
                <>
                  <span className={clsx("size-2 rounded-full", stream.status === "live" ? "bg-ok" : "bg-[#71717a]")} /> Live
                </>
              ) : (
                <>
                  <Pause size={14} className="text-warn" /> Paused
                </>
              )}
            </Button>
          )}
          {canSplit && (
            <Button size={split ? "sm" : "md"} onClick={onSplit} title="Show another container next to this one">
              <Columns2 size={15} /> {!split && "Split view"}
            </Button>
          )}
          <ViewMenu prefs={prefs} split={split} />
          <Menu.Root>
            <Menu.Trigger asChild>
              <Button size={split ? "sm" : "md"} aria-label="Download logs">
                <Download size={15} /> {!split && "Download"}
              </Button>
            </Menu.Trigger>
            <Menu.Portal>
              <Menu.Content align="end" sideOffset={6} className="z-50 min-w-56 rounded-lg border border-border bg-card p-1 shadow-xl">
                <Menu.Item className="cursor-pointer rounded-md px-3 py-2 text-sm outline-none data-[highlighted]:bg-[#1f1f24]" onSelect={download}>
                  Lines on screen ({view.length.toLocaleString()})
                </Menu.Item>
                {d?.storesLogs && (
                  <Menu.Item asChild className="block cursor-pointer rounded-md px-3 py-2 text-sm outline-none data-[highlighted]:bg-[#1f1f24]">
                    <a href={`/api/logs/export?container=${containerId}`} download>
                      All stored lines
                    </a>
                  </Menu.Item>
                )}
              </Menu.Content>
            </Menu.Portal>
          </Menu.Root>
          <ContainerActions containerId={containerId} compact={split} />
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
              "h-11 w-full rounded-lg border bg-card pl-10 pr-14 font-mono text-[14px] outline-none placeholder:text-[#71717a]",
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
        <div role="group" aria-label="Level" className="flex flex-wrap gap-1.5">
          {LEVELS.map((l) => {
            const n = l.key === "all" ? buf.entries.length : buf.counts[l.key];
            return (
              <button
                key={l.key}
                type="button"
                aria-pressed={filter.level === l.key}
                onClick={() => setFilter((f) => ({ ...f, level: l.key }))}
                className={clsx(
                  "h-10 rounded-lg border px-3 text-[14px] transition-colors",
                  filter.level === l.key ? "border-[#3f3f46] bg-[#27272a] font-medium text-text" : "border-border text-muted hover:text-text",
                )}
              >
                {l.label} <span className="tabular">{n.toLocaleString()}</span>
              </button>
            );
          })}
        </div>
        <StorageControl mode={mode} setMode={setMode} stored={!!storeDays} split={split} />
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
        empty={emptyText(mode, filter, stream.status, buf.entries.length, stored?.error)}
        onScrolledUp={() => live && paused === null && setPaused(buf.entries.at(-1)?.id ?? 0)}
      />

      {/* Footer */}
      <footer className={clsx("flex flex-wrap items-center justify-between gap-4 border-t border-border text-[14px] text-muted", split ? "px-4 py-2" : "px-7 py-3")}>
        <span role="status">
          {footerText(mode, view.length, buf, stream.status, stream.error, paused, stored?.res)}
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
    </section>
  );
});

function emptyText(mode: Mode, f: Filter, status: string, total: number, err?: string): string {
  if (err) return err;
  if (mode.kind !== "live") return f.text ? "No stored lines match." : "No stored lines in this range.";
  if (total > 0) return "No lines match the filter.";
  if (status === "error") return "";
  if (status === "ended") return "The container has no log output yet.";
  return "Waiting for log lines…";
}

function footerText(mode: Mode, shown: number, buf: LogBuffer, status: string, error: string, paused: number | null, res?: LogSearchResult): string {
  if (mode.kind === "stored") {
    if (!res) return "Searching stored logs…";
    return `${shown.toLocaleString()} stored lines${res.more ? " (newest shown; narrow the search for older ones)" : ""}${res.partial ? " · regex search stopped early" : ""} · ${res.tookMs} ms`;
  }
  if (mode.kind === "jump") return `${shown.toLocaleString()} stored lines around ${new Date(mode.ts).toLocaleString()}`;
  const base = `${shown.toLocaleString()} of ${buf.total.toLocaleString()} lines`;
  if (status === "error") return `${base} · ${error}`;
  if (status === "ended") return `${base} · stream ended (container stopped)`;
  if (status === "connecting") return `${base} · connecting…`;
  return `${base} · ${paused === null ? "following" : "paused"}`;
}

function StorageControl({ mode, setMode, stored, split }: { mode: Mode; setMode: (m: Mode) => void; stored: boolean; split: boolean }) {
  const [jumping, setJumping] = useState(false);
  const [when, setWhen] = useState("");
  if (!stored) {
    return (
      <span className={clsx("text-[14px] text-muted", split && "hidden")} title="Turn on log storage in the server's settings to search history">
        Live tail · not stored
      </span>
    );
  }
  return (
    <div className="flex items-center gap-2">
      <div role="group" aria-label="Source" className="flex rounded-lg border border-border p-0.5">
        {(["live", "stored"] as const).map((k) => (
          <button
            key={k}
            type="button"
            aria-pressed={mode.kind === k}
            onClick={() => setMode({ kind: k })}
            className={clsx("rounded-md px-3 py-1.5 text-[14px]", mode.kind === k ? "bg-[#27272a] text-text" : "text-muted hover:text-text")}
          >
            {k === "live" ? "Live" : "Stored"}
          </button>
        ))}
      </div>
      {jumping ? (
        <form
          className="flex items-center gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            const ts = new Date(when).getTime();
            if (!Number.isNaN(ts)) setMode({ kind: "jump", ts });
            setJumping(false);
          }}
        >
          <label htmlFor="jump-at" className="sr-only">
            Jump to time
          </label>
          <input id="jump-at" type="datetime-local" step="1" required value={when} onChange={(e) => setWhen(e.target.value)} className="h-9 rounded-lg border border-border bg-card px-2 text-sm [color-scheme:dark]" />
          <Button size="sm" type="submit">
            Go
          </Button>
        </form>
      ) : (
        <Button size="sm" variant="ghost" onClick={() => setJumping(true)} title="Jump to a time in stored logs">
          <Clock size={15} /> {!split && "Jump to time"}
        </Button>
      )}
    </div>
  );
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
            <Hl text={e.msg} re={highlight} />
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
                  <Hl text={c} re={highlight} />
                </span>
              ))
            ) : (
              <>
                {e.cont.slice(0, 3).map((c, i) => (
                  <span key={i} className="block text-[#d4d4d8]">
                    <Hl text={c} re={highlight} />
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

const menuItem = "flex cursor-pointer items-center gap-2 rounded-md px-3 py-2 text-sm outline-none data-[highlighted]:bg-[#1f1f24]";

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
    { key: "fold", label: "Fold repeated lines", hint: "The same line in a row shows once, with a count" },
    { key: "readable", label: "Readable JSON", hint: "Lead a JSON line with its message" },
  ];
  return (
    <Menu.Root>
      <Menu.Trigger asChild>
        <Button size={split ? "sm" : "md"} aria-label="View options">
          <SlidersHorizontal size={15} /> {!split && "View"}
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

function Hl({ text, re }: { text: string; re: RegExp | null }) {
  if (!re) return <>{text}</>;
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
function LiveStats({ c, compact }: { c: ContainerRow; compact?: boolean }) {
  const q = useContainerSeries(c.id);
  const cell = "flex items-center gap-2 rounded-md border border-border px-2.5 py-1 text-[13px]";
  return (
    <div className={clsx("mt-2 flex flex-wrap gap-2", compact && "text-[12px]")}>
      <span className={cell} title="Network: received and sent per second">
        <span className="text-muted">NET</span>
        <span className="tabular">↓ {rate(c.netRx)}</span>
        <span className="tabular">↑ {rate(c.netTx)}</span>
      </span>
      <span className={cell} title="Disk: read and written per second">
        <span className="text-muted">DISK</span>
        <span className="tabular">r {rate(c.blkRead)}</span>
        <span className="tabular">w {rate(c.blkWrite)}</span>
      </span>
      <span className={cell}>
        <span className="text-muted">CPU</span>
        <span className="tabular w-11 text-right">{Math.round(c.cpu)}%</span>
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
          {c.memLimit > 0 && <span className="text-muted"> / {bytes(c.memLimit)}</span>}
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
      e(1, "info", "server listening on :8080"),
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
