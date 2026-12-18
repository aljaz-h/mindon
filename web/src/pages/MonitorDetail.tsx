import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { clsx } from "clsx";
import { Copy, Pause, Pencil, Play, ScrollText, Server, Trash2, Zap } from "lucide-react";
import { type ReactNode, useMemo, useState } from "react";
import { TimeChart } from "../components/TimeChart";
import { canEdit, useMe } from "../components/auth";
import { ConfirmDialog } from "../components/Modal";
import { CheckStrip, intervalText, latencyText, MonitorStatusPill, typeLabels, uptimeText, uptimeTone } from "../components/monitors/bits";
import { MonitorDialog } from "../components/monitors/MonitorDialog";
import { PageHeader } from "../components/PageHeader";
import { Button, Card, CardHeader, EmptyState, ErrorBox, Pill, Skeleton } from "../components/ui";
import { api } from "../lib/api";
import { dateTime, longDuration, timeAgo } from "../lib/format";
import { useNow } from "../lib/hooks";
import { keys, useContainers, useMonitor, useMonitorSeries, useOverview } from "../lib/queries";
import type { Monitor, SentNotification } from "../lib/types";
import { EventFeed } from "./Overview";

const RANGES = ["1h", "24h", "7d", "30d", "90d"] as const;
type Range = (typeof RANGES)[number];

export function MonitorDetailPage() {
  const { id } = useParams({ from: "/monitors/$id" });
  const mid = Number(id);
  const q = useMonitor(mid);
  const now = useNow(10_000);
  if (q.error) return <ErrorBox error={q.error} />;
  if (!q.data) {
    return (
      <div className="space-y-6" aria-busy="true">
        <Skeleton className="h-16 w-1/2" />
        <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
          {[0, 1, 2, 3].map((i) => (
            <Skeleton key={i} className="h-28" />
          ))}
        </div>
        <Skeleton className="h-64" />
      </div>
    );
  }
  return <Detail m={q.data.monitor} notifications={q.data.notifications ?? []} events={q.data.events ?? []} now={now} />;
}

function Detail({ m, notifications, events, now }: { m: Monitor; notifications: SentNotification[]; events: Parameters<typeof EventFeed>[0]["events"]; now: number }) {
  const me = useMe();
  const editor = canEdit(me.data);
  const qc = useQueryClient();
  const navigate = useNavigate();
  const overview = useOverview();
  const [range, setRange] = useState<Range>("24h");
  const [editing, setEditing] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [testResult, setTestResult] = useState<{ ok: boolean; latencyMs: number | null; msg: string } | null>(null);
  const containers = useContainers();
  const system = overview.data?.systems.find((s) => s.id === m.systemId);
  const container = m.containerName ? containers.data?.find((c) => c.systemId === m.systemId && c.name === m.containerName) : undefined;

  async function run(label: string, fn: () => Promise<void>) {
    setBusy(label);
    setError("");
    try {
      await fn();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Something went wrong");
    } finally {
      setBusy("");
    }
  }
  const refresh = () => {
    qc.invalidateQueries({ queryKey: keys.monitor(m.id) });
    qc.invalidateQueries({ queryKey: keys.monitors });
  };

  const since = m.lastChangeAt ? longDuration(Math.max(0, (now - m.lastChangeAt) / 1000)) : null;
  const certDays = m.certExpiresAt ? Math.floor((m.certExpiresAt - now) / 86_400_000) : null;

  return (
    <>
      <PageHeader
        breadcrumb={
          <Link to="/monitors" className="hover:text-text">
            Monitors
          </Link>
        }
        title={m.name}
        subtitle={
          <span className="flex flex-wrap items-center gap-2">
            <MonitorStatusPill m={m} />
            {since && m.status !== "paused" && <span>for {since}</span>}
            <span>·</span>
            <span>{typeLabels[m.type]}</span>
            {m.target && <span className="max-w-[520px] truncate font-mono text-[14px]">· {m.target}</span>}
          </span>
        }
        primary={
          editor && (
            <div className="flex gap-2">
              <Button
                className="h-12"
                disabled={!!busy}
                onClick={() =>
                  run("test", async () => {
                    setTestResult(await api(`/api/monitors/${m.id}/test`, { method: "POST" }));
                  })
                }
              >
                <Zap size={16} /> {busy === "test" ? "Checking…" : "Check now"}
              </Button>
              <Button
                className="h-12"
                disabled={!!busy}
                onClick={() =>
                  run("pause", async () => {
                    await api(`/api/monitors/${m.id}/pause`, { method: "POST", body: { paused: m.enabled } });
                    refresh();
                  })
                }
              >
                {m.enabled ? <Pause size={16} /> : <Play size={16} />} {m.enabled ? "Pause" : "Resume"}
              </Button>
              <Button className="h-12" onClick={() => setEditing(true)}>
                <Pencil size={16} /> Edit
              </Button>
              <Button className="h-12" variant="ghost" aria-label="Delete monitor" onClick={() => setConfirmDelete(true)}>
                <Trash2 size={16} />
              </Button>
            </div>
          )
        }
      />

      {error && (
        <p role="alert" className="mb-4 text-sm text-bad">
          {error}
        </p>
      )}
      {testResult && (
        <div role="status" className={clsx("mb-6 rounded-lg border px-4 py-3 text-sm", testResult.ok ? "border-ok/30 bg-ok/10 text-ok" : "border-bad/30 bg-bad/10 text-bad")}>
          {testResult.ok ? "Check passed" : "Check failed"}
          {testResult.latencyMs != null && ` in ${latencyText(testResult.latencyMs)}`}
          {testResult.msg && `: ${testResult.msg}`}
          <span className="text-muted"> (one-off, not recorded)</span>
        </div>
      )}
      {m.status === "down" && m.lastMsg && (
        <div role="alert" className="mb-6 rounded-lg border border-bad/30 bg-bad/10 px-4 py-3 text-[15px] text-bad">
          {m.lastMsg}
        </div>
      )}

      <div className="mb-6 grid grid-cols-2 gap-4 lg:grid-cols-4">
        <Stat label="Uptime 24h" value={uptimeText(m.uptime24h)} className={uptimeTone(m.uptime24h)} />
        <Stat label="Uptime 30d" value={uptimeText(m.uptime30d)} className={uptimeTone(m.uptime30d)} />
        <Stat label="Avg response 24h" value={latencyText(m.latency24h)} sub={`now ${latencyText(m.lastLatencyMs)}`} />
        {m.certExpiresAt ? (
          <Stat
            label={m.type === "domain" ? "Domain expires" : "Certificate expires"}
            value={certDays! < 0 ? "Expired" : `${certDays} days`}
            className={certDays! < 14 ? "text-bad" : certDays! < 30 ? "text-warn" : undefined}
            sub={dateTime(m.certExpiresAt)}
          />
        ) : (
          <Stat label="Checked every" value={intervalText(m.intervalSec)} sub={`down after ${m.retries} failed check${m.retries === 1 ? "" : "s"}`} />
        )}
      </div>

      <Card className="mb-6">
        <CardHeader title="Recent checks" right={<span className="text-sm text-muted">{m.lastCheckAt ? `last ${timeAgo(m.lastCheckAt, now)}` : "waiting for the first check"}</span>} />
        <div className="px-5 pb-5">
          <CheckStrip checks={m.recent} slots={100} className="h-8" />
        </div>
      </Card>

      <LatencyCard id={m.id} range={range} setRange={setRange} />

      {m.type === "push" && m.pushUrl && <PushCard url={m.pushUrl} interval={m.intervalSec} />}

      <div className="grid gap-6 xl:grid-cols-2">
        <Card>
          <CardHeader title="Status changes" />
          <div className="px-5 pb-5">
            <EventFeed events={events} now={now} />
          </div>
        </Card>
        <Card>
          <CardHeader title="Notifications" />
          <NotificationList items={notifications} now={now} />
        </Card>
      </div>

      {(m.systemId || m.group || m.tags.length > 0) && (
        <Card className="mt-6">
          <CardHeader title="Linked" />
          <div className="flex flex-wrap gap-3 px-5 pb-5">
            {m.systemId && (
              <Link to="/servers/$id" params={{ id: m.systemId }} className="inline-flex items-center gap-2 rounded-lg border border-border px-3 py-2 text-[15px] hover:border-[#2a2a30]">
                <Server size={16} className="text-muted" /> {system?.name ?? m.systemId}
              </Link>
            )}
            {container?.id ? (
              <Link to="/logs" search={{ c: String(container.id) }} className="inline-flex items-center gap-2 rounded-lg border border-border px-3 py-2 text-[15px] hover:border-[#2a2a30]">
                <ScrollText size={16} className="text-muted" /> Logs of {m.containerName}
              </Link>
            ) : (
              m.containerName && <Pill tone="neutral">Container: {m.containerName}</Pill>
            )}
            {m.group && <Pill tone="neutral">Group: {m.group}</Pill>}
            {m.tags.map((t) => (
              <Pill key={t} tone="info">
                #{t}
              </Pill>
            ))}
          </div>
        </Card>
      )}

      {editing && (
        <MonitorDialog
          initial={m}
          onClose={() => setEditing(false)}
          onSaved={() => {
            setEditing(false);
            refresh();
          }}
        />
      )}
      <ConfirmDialog
        open={confirmDelete}
        onOpenChange={setConfirmDelete}
        title={`Delete ${m.name}?`}
        description="Its check history goes too. Status pages stop showing it."
        confirm="Delete monitor"
        busy={busy === "delete"}
        error={error}
        onConfirm={() =>
          run("delete", async () => {
            await api(`/api/monitors/${m.id}`, { method: "DELETE" });
            qc.invalidateQueries({ queryKey: keys.monitors });
            navigate({ to: "/monitors" });
          })
        }
      />
    </>
  );
}

function Stat({ label, value, sub, className }: { label: string; value: ReactNode; sub?: ReactNode; className?: string }) {
  return (
    <Card className="px-5 py-4">
      <p className="text-sm text-muted">{label}</p>
      <p className={clsx("mt-1 text-[28px] font-semibold tabular", className)}>{value}</p>
      {sub && <p className="text-sm text-muted">{sub}</p>}
    </Card>
  );
}

function LatencyCard({ id, range, setRange }: { id: number; range: Range; setRange: (r: Range) => void }) {
  const q = useMonitorSeries(id, range);
  const [hover, setHover] = useState<number | null>(null);
  const pts = useMemo(() => q.data ?? [], [q.data]);
  const ts = useMemo(() => pts.map((p) => p.ts), [pts]);
  const values = useMemo(() => pts.map((p) => p.avg), [pts]);
  const h = hover != null ? pts[hover] : null;
  const avg = useMemo(() => {
    const v = pts.filter((p) => p.avg != null);
    return v.length ? v.reduce((a, p) => a + (p.avg ?? 0), 0) / v.length : null;
  }, [pts]);
  return (
    <Card className="mb-6">
      <CardHeader
        title={
          <span>
            Response time{" "}
            <span className="ml-2 text-[15px] font-normal text-muted tabular">
              {h ? `${latencyText(h.avg)} · ${dateTime(h.ts)}${h.down ? ` · ${h.down} failed` : ""}` : `avg ${latencyText(avg)}`}
            </span>
          </span>
        }
        right={
          <div role="group" aria-label="Time range" className="flex rounded-lg border border-border p-0.5">
            {RANGES.map((r) => (
              <button
                key={r}
                type="button"
                aria-pressed={range === r}
                onClick={() => setRange(r)}
                className={clsx("rounded-md px-3 py-1 text-sm", range === r ? "bg-[#27272a] font-medium text-text" : "text-muted hover:text-text")}
              >
                {r}
              </button>
            ))}
          </div>
        }
      />
      <div className="px-5 pb-5">
        {!q.data ? (
          <Skeleton className="h-[180px]" />
        ) : pts.length < 2 ? (
          <div className="flex h-[180px] items-center justify-center text-muted">Not enough checks in this range yet.</div>
        ) : (
          <TimeChart
            ts={ts}
            series={[{ label: "Response time", color: "#60a5fa", values }]}
            format={(v) => latencyText(v)}
            longRange={range !== "24h" && range !== "1h"}
            height={180}
            label="Response time in milliseconds"
            onHover={setHover}
          />
        )}
      </div>
    </Card>
  );
}

function PushCard({ url, interval }: { url: string; interval: number }) {
  const [copied, setCopied] = useState(false);
  const cmd = `curl -fsS -m 10 --retry 3 "${url}"`;
  return (
    <Card className="mb-6">
      <CardHeader title="Push URL" />
      <div className="space-y-3 px-5 pb-5 text-[15px]">
        <p className="text-muted">
          Call this URL at least every {intervalText(interval)} from your job. Missing a call marks it down. Add <code className="font-mono">?status=down&amp;msg=…</code> to report a failure.
        </p>
        <div className="flex items-center gap-2">
          <code className="min-w-0 flex-1 truncate rounded-lg border border-border bg-input px-3 py-2 font-mono text-[14px]">{cmd}</code>
          <Button
            size="sm"
            onClick={() => {
              navigator.clipboard?.writeText(cmd);
              setCopied(true);
              setTimeout(() => setCopied(false), 1500);
            }}
          >
            <Copy size={14} /> {copied ? "Copied" : "Copy"}
          </Button>
        </div>
      </div>
    </Card>
  );
}

function NotificationList({ items, now }: { items: SentNotification[]; now: number }) {
  if (!items.length) {
    return <EmptyState title="Nothing sent yet">You'll get one message when this goes down and one when it's back up.</EmptyState>;
  }
  return (
    <ul className="pb-2">
      {items.map((n) => (
        <li key={n.id} className="flex items-start gap-3 border-t border-divider px-5 py-3 text-[15px]">
          <Pill tone={n.ok ? (n.kind === "down" ? "bad" : n.kind === "up" ? "ok" : "neutral") : "warn"}>{n.ok ? n.kind : "failed"}</Pill>
          <div className="min-w-0 flex-1">
            <p className="truncate">{n.title}</p>
            <p className="text-sm text-muted">
              via {n.channel}
              {n.error && <span className="text-bad"> · {n.error}</span>}
            </p>
          </div>
          <time className="shrink-0 text-sm text-muted" dateTime={new Date(n.ts).toISOString()} title={dateTime(n.ts)}>
            {timeAgo(n.ts, now)}
          </time>
        </li>
      ))}
    </ul>
  );
}
