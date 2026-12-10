import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { clsx } from "clsx";
import { Activity, CalendarClock, Lightbulb, Plus, Search, X } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { canEdit, useMe } from "../components/auth";
import { MaintenanceDialog, maintenanceActive } from "../components/monitors/Maintenance";
import { CheckStrip, intervalText, latencyText, MonitorStatusDot, statusLabel, typeLabels, uptimeText, uptimeTone } from "../components/monitors/bits";
import { type MonitorDraft, MonitorDialog } from "../components/monitors/MonitorDialog";
import { PageHeader } from "../components/PageHeader";
import { Button, Card, EmptyState, ErrorBox, Pill, Skeleton } from "../components/ui";
import { api } from "../lib/api";
import { timeAgo } from "../lib/format";
import { fuzzy } from "../lib/fuzzy";
import { useNow } from "../lib/hooks";
import { keys, useMaintenance, useMonitors, useSuggestions } from "../lib/queries";
import type { Monitor, MonitorStatus, Suggestion } from "../lib/types";

const filters: { key: MonitorStatus | "all"; label: string }[] = [
  { key: "all", label: "All" },
  { key: "down", label: "Down" },
  { key: "pending", label: "Pending" },
  { key: "up", label: "Up" },
  { key: "maintenance", label: "Maintenance" },
  { key: "paused", label: "Paused" },
];

export function MonitorsPage() {
  const me = useMe();
  const editor = canEdit(me.data);
  const monitors = useMonitors();
  const maintenance = useMaintenance();
  const suggestions = useSuggestions(editor);
  const navigate = useNavigate();
  const now = useNow(10_000);
  const [query, setQuery] = useState("");
  const [status, setStatus] = useState<MonitorStatus | "all">("all");
  const [tag, setTag] = useState<string | null>(null);
  const [draft, setDraft] = useState<MonitorDraft | null>(null);
  const [showMaint, setShowMaint] = useState(false);
  const [showSuggestions, setShowSuggestions] = useState(false);
  // ⌘K "Add monitor" arrives as /monitors?new=1.
  const search = useSearch({ strict: false }) as { new?: boolean };
  useEffect(() => {
    if (search.new) {
      setDraft({});
      navigate({ to: "/monitors", search: {}, replace: true });
    }
  }, [search.new, navigate]);

  const list = monitors.data ?? [];
  const counts = useMemo(() => {
    const c: Record<string, number> = { all: list.length };
    for (const m of list) c[m.status] = (c[m.status] ?? 0) + 1;
    return c;
  }, [list]);
  const tags = useMemo(() => [...new Set(list.flatMap((m) => m.tags))].sort(), [list]);
  const groups = useMemo(() => {
    const out = new Map<string, Monitor[]>();
    for (const m of list) {
      if (status !== "all" && m.status !== status) continue;
      if (tag && !m.tags.includes(tag)) continue;
      if (query && !fuzzy(`${m.name} ${m.target ?? ""} ${m.group} ${m.tags.join(" ")} ${m.containerName}`, query)) continue;
      const g = out.get(m.group) ?? [];
      g.push(m);
      out.set(m.group, g);
    }
    // Down first inside each group, so problems are on top.
    const rank: Record<MonitorStatus, number> = { down: 0, pending: 1, maintenance: 2, up: 3, paused: 4 };
    for (const g of out.values()) g.sort((a, b) => rank[a.status] - rank[b.status] || a.name.localeCompare(b.name));
    // Groups with a problem come first, then by name (ungrouped last).
    const bad = (g: Monitor[]) => (g.some((m) => m.status === "down") ? 0 : 1);
    return [...out.entries()].sort(([a, ga], [b, gb]) => bad(ga) - bad(gb) || (a === "" ? 1 : b === "" ? -1 : a.localeCompare(b)));
  }, [list, status, tag, query]);
  const activeMaint = (maintenance.data ?? []).filter((w) => maintenanceActive(w, now));
  const sugg = suggestions.data ?? [];

  return (
    <>
      <PageHeader
        title="Monitors"
        subtitle={
          monitors.data &&
          (list.length === 0
            ? "Uptime checks for websites, ports, certificates, domains, jobs and containers"
            : `${counts.up ?? 0} up · ${counts.down ?? 0} down${counts.pending ? ` · ${counts.pending} pending` : ""}${counts.paused ? ` · ${counts.paused} paused` : ""}`)
        }
        primary={
          <>
            <Button className="h-12 px-4" onClick={() => setShowMaint(true)}>
              <CalendarClock size={17} /> Maintenance
            </Button>
            {editor && (
              <Button variant="primary" className="h-12 px-5 text-[16px]" onClick={() => setDraft({})}>
                <Plus size={18} /> Add monitor
              </Button>
            )}
          </>
        }
      />

      {activeMaint.length > 0 && (
        <div role="status" className="mb-6 flex items-center gap-3 rounded-lg border border-accent/30 bg-accent/10 px-4 py-3 text-sm text-link">
          <CalendarClock size={16} /> Maintenance in progress: {activeMaint.map((w) => w.name).join(", ")}. Notifications are paused for the monitors it covers.
        </div>
      )}

      {editor && sugg.length > 0 && (
        <Card className="mb-6">
          <div className="flex flex-wrap items-center gap-3 px-5 py-4">
            <Lightbulb size={18} className="text-warn" />
            <p className="flex-1 text-[15px]">
              {sugg.length} monitor{sugg.length === 1 ? "" : "s"} suggested from your containers' published ports, Traefik and Caddy labels and health checks.
            </p>
            <Button size="sm" onClick={() => setShowSuggestions((v) => !v)} aria-expanded={showSuggestions}>
              {showSuggestions ? "Hide" : "Review"}
            </Button>
          </div>
          {showSuggestions && <SuggestionList items={sugg} onCustomize={(s) => setDraft(fromSuggestion(s))} />}
        </Card>
      )}

      {monitors.error ? (
        <ErrorBox error={monitors.error} />
      ) : !monitors.data ? (
        <Card className="space-y-3 p-5">
          {[0, 1, 2, 3].map((i) => (
            <Skeleton key={i} className="h-12" />
          ))}
        </Card>
      ) : list.length === 0 ? (
        <Card>
          <EmptyState
            icon={<Activity size={28} />}
            title="No monitors yet"
            action={
              editor && (
                <Button variant="primary" onClick={() => setDraft({})}>
                  <Plus size={16} /> Add your first monitor
                </Button>
              )
            }
          >
            Check a website, a port, a certificate or a cron job. You'll get one message when something goes down and one when it's back.
            {sugg.length > 0 && " Or start from the suggestions above."}
          </EmptyState>
        </Card>
      ) : (
        <>
          <div className="mb-4 flex flex-wrap items-center gap-3">
            <div className="relative w-full max-w-sm">
              <Search size={16} className="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-muted" />
              <label htmlFor="mon-find" className="sr-only">
                Find a monitor
              </label>
              <input
                id="mon-find"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder="Find a monitor…"
                className="h-11 w-full rounded-lg border border-border bg-card pl-10 pr-3 text-[15px] outline-none placeholder:text-[#71717a] focus:border-accent"
              />
            </div>
            <div role="group" aria-label="Status" className="flex flex-wrap gap-1.5">
              {filters
                .filter((f) => f.key === "all" || counts[f.key])
                .map((f) => (
                  <button
                    key={f.key}
                    type="button"
                    aria-pressed={status === f.key}
                    onClick={() => setStatus(f.key)}
                    className={clsx(
                      "h-10 rounded-lg border px-3 text-[14px]",
                      status === f.key ? "border-[#3f3f46] bg-[#27272a] font-medium text-text" : "border-border text-muted hover:text-text",
                    )}
                  >
                    {f.label} <span className="tabular">{counts[f.key] ?? 0}</span>
                  </button>
                ))}
            </div>
            {tags.length > 0 && (
              <div role="group" aria-label="Tags" className="flex flex-wrap gap-1.5">
                {tags.map((t) => (
                  <button
                    key={t}
                    type="button"
                    aria-pressed={tag === t}
                    onClick={() => setTag(tag === t ? null : t)}
                    className={clsx("h-8 rounded-full border px-3 text-[13px]", tag === t ? "border-accent/50 bg-accent/15 text-link" : "border-border text-muted hover:text-text")}
                  >
                    #{t}
                  </button>
                ))}
              </div>
            )}
          </div>
          {groups.length === 0 ? (
            <Card>
              <EmptyState title="Nothing matches">Try another search or clear the filters.</EmptyState>
            </Card>
          ) : (
            <div className="space-y-6">
              {groups.map(([group, rows]) => (
                <Card key={group || "_"}>
                  <h2 className="px-5 pb-2 pt-4 text-[13px] font-semibold uppercase tracking-wider text-muted">{group || "Ungrouped"}</h2>
                  <div className="overflow-x-auto">
                    <table className="w-full min-w-[860px] table-fixed text-left">
                      <colgroup>
                        <col />
                        <col className="w-[230px]" />
                        <col className="w-[96px]" />
                        <col className="w-[96px]" />
                        <col className="w-[100px]" />
                        <col className="w-[130px]" />
                      </colgroup>
                      <thead className="sr-only">
                        <tr>
                          <th>Monitor</th>
                          <th>Recent checks</th>
                          <th>Uptime 24h</th>
                          <th>Uptime 30d</th>
                          <th>Response</th>
                          <th>Last check</th>
                        </tr>
                      </thead>
                      <tbody>
                        {rows.map((m) => (
                          <tr
                            key={m.id}
                            onClick={(e) => !(e.target as HTMLElement).closest("a,button") && navigate({ to: "/monitors/$id", params: { id: String(m.id) } })}
                            className="cursor-pointer border-t border-divider hover:bg-card-hover"
                          >
                            <td className="px-5 py-3.5">
                              <div className="flex items-center gap-3">
                                <MonitorStatusDot status={m.status} />
                                <div className="min-w-0">
                                  <Link to="/monitors/$id" params={{ id: String(m.id) }} className="block truncate font-medium hover:underline">
                                    {m.name}
                                  </Link>
                                  <p className="truncate text-sm text-muted">
                                    <span className={m.status === "down" ? "text-bad" : undefined}>{statusLabel[m.status]}</span>
                                    {" · "}
                                    {typeLabels[m.type]}
                                    {m.target && ` · ${m.target}`}
                                    {m.containerName && ` · ${m.containerName}`}
                                  </p>
                                </div>
                              </div>
                            </td>
                            <td className="px-3 py-3.5">
                              <CheckStrip checks={m.recent} slots={30} />
                            </td>
                            <td className={clsx("px-3 py-3.5 text-right tabular", uptimeTone(m.uptime24h))}>
                              {uptimeText(m.uptime24h)}
                              <span className="block text-xs text-muted">24h</span>
                            </td>
                            <td className={clsx("px-3 py-3.5 text-right tabular", uptimeTone(m.uptime30d))}>
                              {uptimeText(m.uptime30d)}
                              <span className="block text-xs text-muted">30d</span>
                            </td>
                            <td className="px-3 py-3.5 text-right tabular">
                              {latencyText(m.lastLatencyMs)}
                              <span className="block text-xs text-muted">now</span>
                            </td>
                            <td className="px-5 py-3.5 text-right text-sm text-muted">
                              {m.lastCheckAt ? timeAgo(m.lastCheckAt, now) : m.enabled ? "waiting" : "—"}
                              <span className="block text-xs">every {intervalText(m.intervalSec)}</span>
                            </td>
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
      )}

      {draft && (
        <MonitorDialog
          initial={draft}
          onClose={() => setDraft(null)}
          onSaved={(m) => {
            setDraft(null);
            navigate({ to: "/monitors/$id", params: { id: String(m.id) } });
          }}
        />
      )}
      {showMaint && <MaintenanceDialog onClose={() => setShowMaint(false)} />}
    </>
  );
}

function fromSuggestion(s: Suggestion): MonitorDraft {
  return { name: s.name, type: s.type, config: s.config, systemId: s.systemId, containerName: s.containerName };
}

function SuggestionList({ items, onCustomize }: { items: Suggestion[]; onCustomize: (s: Suggestion) => void }) {
  const qc = useQueryClient();
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [hidden, setHidden] = useState<string[]>([]);
  async function add(s: Suggestion) {
    setBusy(s.key);
    setError("");
    try {
      await api("/api/monitors", {
        method: "POST",
        body: { name: s.name, type: s.type, config: s.config, systemId: s.systemId, containerName: s.containerName, intervalSec: 60, retryIntervalSec: 20, retries: 3, timeoutSec: 10 },
      });
      qc.invalidateQueries({ queryKey: keys.monitors });
      qc.invalidateQueries({ queryKey: keys.suggestions });
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not add");
    } finally {
      setBusy(null);
    }
  }
  return (
    <div className="border-t border-divider">
      {error && (
        <p role="alert" className="px-5 pt-3 text-sm text-bad">
          {error}
        </p>
      )}
      <ul>
        {items
          .filter((s) => !hidden.includes(s.key))
          .map((s) => (
            <li key={s.key} className="flex flex-wrap items-center gap-3 border-t border-divider px-5 py-3 first:border-t-0">
              <Pill tone="neutral">{typeLabels[s.type]}</Pill>
              <div className="min-w-0 flex-1">
                <p className="truncate font-mono text-[14px]">{s.config.url ?? s.name}</p>
                <p className="text-sm text-muted">
                  {s.reason} · {s.systemName}
                </p>
              </div>
              <Button size="sm" onClick={() => onCustomize(s)}>
                Customize
              </Button>
              <Button size="sm" variant="primary" disabled={busy === s.key} onClick={() => add(s)}>
                {busy === s.key ? "Adding…" : "Add"}
              </Button>
              <Button size="sm" variant="ghost" aria-label={`Dismiss ${s.name}`} onClick={() => setHidden((h) => [...h, s.key])}>
                <X size={15} />
              </Button>
            </li>
          ))}
      </ul>
    </div>
  );
}
