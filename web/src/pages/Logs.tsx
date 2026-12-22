import { useNavigate, useSearch } from "@tanstack/react-router";
import { clsx } from "clsx";
import { useEffect, useMemo, useRef, useState } from "react";
import { ContainerList } from "../components/logs/ContainerList";
import { HostSummary } from "../components/logs/HostSummary";
import { LogPane, type PaneHandle } from "../components/logs/LogPane";
import { useLogPrefs } from "../lib/logPrefs";
import { ChevronLeft } from "lucide-react";
import { t } from "../i18n";
import { useMedia, useNow } from "../lib/hooks";
import { useContainers } from "../lib/queries";

const MAX_PANES = 4;

/** Parses ?c=12,15 into pane container ids (0 = empty pane). */
export function parsePanes(c: string | undefined): number[] {
  const ids = (c ?? "")
    .split(",")
    .map((x) => Number.parseInt(x, 10))
    .filter((n) => Number.isFinite(n) && n >= 0)
    .slice(0, MAX_PANES);
  return ids.length ? ids : [0];
}

export function LogsPage() {
  const search = useSearch({ from: "/logs" });
  const navigate = useNavigate();
  const containers = useContainers();
  const now = useNow(5000);
  const panes = useMemo(() => parsePanes(search.c), [search.c]);
  const [activeRaw, setActive] = useState(0);
  // Phones show either the container list or the active pane, never both.
  const phone = useMedia("(max-width: 767px)");
  const [listOpen, setListOpen] = useState(false);
  // Clamped on read: after a split the new pane index is set before the URL
  // (and so `panes`) catches up.
  const active = Math.min(activeRaw, panes.length - 1);
  const paneRefs = useRef<(PaneHandle | null)[]>([]);
  const findRef = useRef<HTMLInputElement>(null);
  const byId = useMemo(
    () => new Map((containers.data ?? []).map((c) => [c.id, c])),
    [containers.data],
  );

  const host = search.h;
  const prefs = useLogPrefs();
  const setPanes = (next: number[]) =>
    navigate({ to: "/logs", search: { c: next.join(",") }, replace: true });
  const showHost = (systemId: string) =>
    navigate({ to: "/logs", search: { c: panes.join(","), h: systemId }, replace: true });

  // With nothing selected, open the busiest running container.
  useEffect(() => {
    if (panes.length === 1 && panes[0] === 0 && containers.data?.length) {
      const first = [...containers.data]
        .filter((c) => c.id && c.state === "running")
        .sort((a, b) => b.cpu - a.cpu)[0];
      if (first) setPanes([first.id]);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [containers.data?.length]);

  // "/" focuses the search of the active pane; so does Ctrl+F (⌘F) unless
  // turned off in Settings, in place of the browser's own find, which only
  // sees the lines on screen.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const find = prefs.ctrlF && (e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "f";
      if (find && !host) {
        const pane = paneRefs.current[active];
        if (pane && panes[active]) {
          e.preventDefault();
          pane.focusSearch();
        }
        return;
      }
      if (e.key !== "/" || e.metaKey || e.ctrlKey || e.altKey) return;
      const t = e.target as HTMLElement;
      if (t.closest("input, textarea, [contenteditable=true], .xterm")) return;
      e.preventDefault();
      const pane = paneRefs.current[active];
      if (pane && panes[active]) pane.focusSearch();
      else findRef.current?.focus();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [active, panes, prefs.ctrlF, host]);

  const select = (id: number) => {
    const next = [...panes];
    next[active] = id;
    setPanes(next);
    setListOpen(false);
  };
  const openBeside = (id: number) => {
    if (panes.length >= MAX_PANES) return select(id);
    const next = panes[active] === 0 ? panes.map((p, i) => (i === active ? id : p)) : [...panes, id];
    setPanes(next);
    setActive(next.indexOf(id));
  };
  const split = () => {
    if (panes.length >= MAX_PANES) return;
    setPanes([...panes, 0]);
    setActive(panes.length);
    findRef.current?.focus();
  };
  const close = (i: number) => {
    const next = panes.filter((_, j) => j !== i);
    setPanes(next.length ? next : [0]);
    setActive(
      Math.max(0, Math.min(i < active ? active - 1 : active, next.length - 1)),
    );
  };

  return (
    <div className="flex h-[calc(100dvh-3.5rem)] min-h-0 md:h-screen">
      <ContainerList
        ref={findRef}
        rows={containers.data}
        selected={panes[active] || null}
        onSelect={select}
        onHost={showHost}
        onOpenBeside={phone ? undefined : openBeside}
        now={now}
        className={!phone || listOpen ? "flex" : "hidden"}
      />
      {phone ? (
        <div
          className={clsx(
            "min-h-0 min-w-0 flex-1 flex-col",
            listOpen ? "hidden" : "flex",
          )}
        >
          <button
            type="button"
            onClick={() => setListOpen(true)}
            className="flex h-11 shrink-0 items-center gap-2 border-b border-border px-4 text-left text-[15px] text-muted hover:text-text"
          >
            <ChevronLeft size={16} /> {t("logs.allContainers")}
          </button>
          {host ? (
            <HostSummary systemId={host} now={now} onOpen={select} />
          ) : panes[active] !== undefined && (
            <div className="flex min-h-0 min-w-0 flex-1">
              <LogPane
                key={panes[active]}
                containerId={panes[active] || null}
                container={byId.get(panes[active])}
                active={false}
                split
                canSplit={false}
                now={now}
                onFocus={() => {}}
                onSplit={() => {}}
                onClose={panes.length > 1 ? () => close(active) : undefined}
              />
            </div>
          )}
        </div>
      ) : host ? (
        <HostSummary systemId={host} now={now} onOpen={select} />
      ) : (
        <div
          className={clsx(
            "grid min-h-0 min-w-0 flex-1",
            panes.length === 1 && "grid-cols-1",
            panes.length === 2 && "grid-cols-2",
            panes.length >= 3 && "grid-cols-2 grid-rows-2",
          )}
        >
          {panes.map((id, i) => (
            <div
              key={i}
              className={clsx(
                "flex min-h-0 min-w-0",
                panes.length === 3 && i === 2 && "col-span-2",
                panes.length > 2 &&
                  "border-t border-border [&:nth-child(-n+2)]:border-t-0",
              )}
            >
              <LogPane
                key={id}
                ref={(h) => {
                  paneRefs.current[i] = h;
                }}
                containerId={id || null}
                container={byId.get(id)}
                active={i === active}
                split={panes.length > 1}
                canSplit={panes.length < MAX_PANES}
                now={now}
                onFocus={() => setActive(i)}
                onSplit={split}
                onClose={panes.length > 1 ? () => close(i) : undefined}
              />
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
