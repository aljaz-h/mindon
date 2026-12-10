import { useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { clsx } from "clsx";
import { Bell, BellOff, Check, Megaphone } from "lucide-react";
import { type FormEvent, useState } from "react";
import { canEdit, useMe } from "../components/auth";
import { inputClass } from "../components/form";
import { clockDuration, clockSec, IncidentStatusPill, incidentRef, SourceChip, sourceDot } from "../components/incidents/bits";
import { Sparkline } from "../components/incidents/Sparkline";
import { Modal } from "../components/Modal";
import { PageHeader } from "../components/PageHeader";
import { Button, Card, CardHeader, EmptyState, ErrorBox, Pill, Skeleton, StatusDot } from "../components/ui";
import { api } from "../lib/api";
import { clock, dateTime } from "../lib/format";
import { useNow } from "../lib/hooks";
import { keys, useIncident } from "../lib/queries";
import type { Alert, IncidentDetail, IncidentEvent, LinkedItem } from "../lib/types";

export function IncidentDetailPage() {
  const { id } = useParams({ from: "/incidents/$id" });
  const q = useIncident(Number(id));
  const now = useNow(1000);
  if (q.error) return <ErrorBox error={q.error} />;
  if (!q.data) {
    return (
      <div className="space-y-6" aria-busy="true">
        <Skeleton className="h-16 w-1/2" />
        <div className="grid gap-6 lg:grid-cols-[1fr_420px]">
          <Skeleton className="h-[480px]" />
          <Skeleton className="h-[480px]" />
        </div>
      </div>
    );
  }
  return <Detail d={q.data} now={now} />;
}

function Detail({ d, now }: { d: IncidentDetail; now: number }) {
  const inc = d.incident;
  const me = useMe();
  const editor = canEdit(me.data);
  const qc = useQueryClient();
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [posting, setPosting] = useState(false);
  const resolved = inc.status === "resolved";
  const silenced = inc.silencedUntil > now;
  const end = inc.resolvedAt || now;

  async function act(action: string, body: object = {}) {
    setBusy(action);
    setError("");
    try {
      await api(`/api/incidents/${inc.id}/${action}`, { method: "POST", body });
      qc.invalidateQueries({ queryKey: keys.incident(inc.id) });
    } catch (e) {
      setError(e instanceof Error ? e.message : "Something went wrong");
    } finally {
      setBusy("");
    }
  }

  const subtitle = [
    `Started ${clockSec(inc.startedAt)}`,
    resolved ? `resolved after ${clockDuration(end - inc.startedAt)}` : `ongoing for ${clockDuration(end - inc.startedAt)}`,
    inc.summary,
    inc.ackedBy ? `acknowledged by ${inc.ackedBy}` : "",
  ].filter(Boolean);

  return (
    <>
      <PageHeader
        breadcrumb={
          <span>
            <Link to="/incidents" className="hover:text-text">
              Incidents
            </Link>{" "}
            / <span className="text-text">{incidentRef(inc.id)}</span>
          </span>
        }
        title={
          <span className="flex flex-wrap items-center gap-3">
            {inc.title}
            <IncidentStatusPill inc={inc} now={now} />
          </span>
        }
        subtitle={subtitle.join(" · ")}
        primary={
          editor && (
            <div className="flex flex-wrap gap-2">
              {inc.status === "open" && (
                <Button className="h-12" disabled={!!busy} onClick={() => act("ack")}>
                  <Check size={16} /> Acknowledge
                </Button>
              )}
              {!resolved &&
                (silenced ? (
                  <Button className="h-12" disabled={!!busy} onClick={() => act("silence", { minutes: 0 })}>
                    <Bell size={16} /> Unmute
                  </Button>
                ) : (
                  <Button className="h-12" disabled={!!busy} onClick={() => act("silence", { minutes: 60 })}>
                    <BellOff size={16} /> Silence 1h
                  </Button>
                ))}
              {d.statusPages.length > 0 && (
                <Button className="h-12" variant="primary" onClick={() => setPosting(true)}>
                  <Megaphone size={16} /> Post to status page
                </Button>
              )}
            </div>
          )
        }
      />
      {error && (
        <p role="alert" className="mb-4 text-sm text-bad">
          {error}
        </p>
      )}
      <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_420px]">
        <Timeline d={d} editor={editor} onNote={(text) => act("note", { text })} />
        <div className="space-y-6">
          <CauseCard d={d} resolved={resolved} />
          {d.memory && (
            <Card className="p-6">
              <div className="mb-3 flex items-baseline justify-between gap-3">
                <h2 className="text-[17px] font-semibold">{d.memory.label}</h2>
                <span className={clsx("text-2xl font-semibold tabular", d.memory.peak >= 85 ? "text-bad" : d.memory.peak >= 65 ? "text-warn" : "text-ok")}>
                  {Math.round(d.memory.peak)}%
                </span>
              </div>
              <Sparkline ts={d.memory.ts} values={d.memory.values} marker={d.memory.marker} color={d.memory.peak >= 85 ? "#f87171" : "#a78bfa"} />
            </Card>
          )}
          <LinkedCard items={d.linked} />
          <AlertsCard alerts={d.alerts} />
          <NotificationsCard d={d} resolved={resolved} silenced={silenced} />
        </div>
      </div>
      {posting && <PostDialog d={d} onClose={() => setPosting(false)} />}
    </>
  );
}

function parseRef(ref?: string): Record<string, string | number> {
  if (!ref) return {};
  try {
    return JSON.parse(ref);
  } catch {
    return {};
  }
}

function eventIsBad(e: IncidentEvent) {
  return /oom|die|fail|down|crash|exited|killed|error|fatal/i.test(e.kind + " " + (e.source === "logs" ? e.text : ""));
}

function Timeline({ d, editor, onNote }: { d: IncidentDetail; editor: boolean; onNote: (text: string) => void }) {
  const [note, setNote] = useState("");
  const events = d.events;
  function submit(e: FormEvent) {
    e.preventDefault();
    if (!note.trim()) return;
    onNote(note.trim());
    setNote("");
  }
  return (
    <Card className="p-6">
      <h2 className="mb-5 text-[17px]">
        <span className="font-semibold">Timeline</span> <span className="text-muted">· metrics, containers, logs and checks in one place</span>
      </h2>
      {events.length === 0 ? (
        <EmptyState title="Collecting evidence…">Metrics, container events, logs and checks from 15 minutes before the incident appear here.</EmptyState>
      ) : (
        <ol className="relative">
          {events.map((e, i) => (
            <TimelineItem key={e.id} e={e} last={i === events.length - 1} systemId={d.incident.systemId} />
          ))}
        </ol>
      )}
      {editor && (
        <form onSubmit={submit} className="mt-5 flex gap-2 border-t border-divider pt-5">
          <label htmlFor="inc-note" className="sr-only">
            Add a note
          </label>
          <input id="inc-note" className={inputClass} value={note} onChange={(e) => setNote(e.target.value)} placeholder="Add a note to the timeline…" maxLength={2000} />
          <Button type="submit" className="shrink-0 whitespace-nowrap" disabled={!note.trim()}>
            Add note
          </Button>
        </form>
      )}
    </Card>
  );
}

function TimelineItem({ e, last, systemId }: { e: IncidentEvent; last: boolean; systemId: string }) {
  const ref = parseRef(e.ref);
  const bad = eventIsBad(e);
  let link: { to: string; search?: Record<string, string>; params?: Record<string, string>; label: string } | null = null;
  if (e.source === "logs" && ref.containerId) link = { to: "/logs", search: { c: String(ref.containerId) }, label: "View in logs →" };
  else if (e.source === "metrics" && ref.metric && (ref.systemId || systemId))
    link = { to: "/servers/$id", params: { id: String(ref.systemId || systemId) }, label: `Open ${ref.metric} chart →` };
  else if (e.source === "uptime" && ref.monitorId) link = { to: "/monitors/$id", params: { id: String(ref.monitorId) }, label: "Open monitor →" };
  else if (e.source === "alert" && ref.incidentId) link = { to: "/incidents/$id", params: { id: String(ref.incidentId) }, label: "Open incident →" };
  return (
    <li className="relative pb-6 pl-9 last:pb-0">
      {!last && <span aria-hidden="true" className="absolute bottom-0 left-[7px] top-6 w-px bg-divider" />}
      <span aria-hidden="true" className={clsx("absolute left-0 top-1 size-[15px] rounded-full border-2 bg-card", sourceDot(e.source, bad))} />
      <div className="flex flex-wrap items-center gap-2.5">
        <time className="font-mono text-[14px] text-muted" dateTime={new Date(e.ts).toISOString()}>
          {clockSec(e.ts)}
        </time>
        <SourceChip source={e.source} />
      </div>
      <p className={clsx("mt-1 text-[16px]", e.source === "notify" && e.kind === "notify.skip" && "text-muted")}>{e.text}</p>
      {e.detail && (
        <pre className="mt-2 overflow-x-auto whitespace-pre-wrap break-all rounded-lg border border-border bg-bg px-4 py-3 font-mono text-[13px] leading-relaxed text-[#fca5a5]">
          {e.detail}
        </pre>
      )}
      {link && (
        <Link to={link.to} search={link.search} params={link.params} className="mt-1.5 inline-block text-[15px] text-link hover:underline">
          {link.label}
        </Link>
      )}
    </li>
  );
}

function CauseCard({ d, resolved }: { d: IncidentDetail; resolved: boolean }) {
  const inc = d.incident;
  if (!inc.likelyCause) {
    return (
      <Card className="p-6">
        <p className="text-[13px] font-semibold uppercase tracking-wider text-muted">Likely cause</p>
        <p className="mt-2 text-[15px] text-muted">
          {resolved ? "No clear cause in the evidence." : "Nothing conclusive yet. The timeline is rebuilt every 30 seconds as metrics and logs arrive."}
        </p>
      </Card>
    );
  }
  return (
    <section className="rounded-[12px] border border-warn/40 bg-[#1a1608] p-6" aria-labelledby="cause-title">
      <p className="text-[13px] font-semibold uppercase tracking-wider text-warn">Likely cause</p>
      <h2 id="cause-title" className="mt-2 text-[18px] font-semibold">
        {inc.likelyCause}
      </h2>
      {inc.causeDetail && <p className="mt-2 text-[15px] leading-relaxed text-[#e4e4e7]">{inc.causeDetail}</p>}
      {inc.causeEvidence?.length > 0 && <p className="mt-3 text-sm text-muted">Based on: {inc.causeEvidence.join(" · ")}</p>}
    </section>
  );
}

const kindLabel: Record<LinkedItem["kind"], string> = { monitor: "Monitor", container: "Container", host: "Host" };

function LinkedCard({ items }: { items: LinkedItem[] }) {
  if (items.length === 0) return null;
  const href = (it: LinkedItem) =>
    it.kind === "monitor"
      ? ({ to: "/monitors/$id", params: { id: it.id } } as const)
      : it.kind === "host"
        ? ({ to: "/servers/$id", params: { id: it.id } } as const)
        : ({ to: "/logs", search: { c: it.id } } as const);
  return (
    <Card>
      <CardHeader title="Linked automatically" />
      <ul className="space-y-1 px-6 pb-5">
        {items.map((it) => (
          <li key={it.kind + it.id}>
            <Link {...href(it)} className="flex items-center gap-3 rounded-md py-1.5 text-[15px] hover:text-link">
              <StatusDot level={it.status} />
              <span className="min-w-0 flex-1 truncate">
                {kindLabel[it.kind]} · {it.name}
              </span>
              <span className="max-w-[45%] truncate text-right text-muted">{it.detail}</span>
            </Link>
          </li>
        ))}
      </ul>
    </Card>
  );
}

function AlertsCard({ alerts }: { alerts: Alert[] }) {
  if (alerts.length < 2) return null;
  return (
    <Card>
      <CardHeader title={`Alerts grouped (${alerts.length})`} />
      <ul className="space-y-2 px-6 pb-5">
        {alerts.map((a) => (
          <li key={a.id} className="flex items-start gap-3 text-[15px]">
            <StatusDot level={a.state === "resolved" ? "ok" : a.severity} className="mt-2" />
            <span className="min-w-0 flex-1">
              {a.text}
              <span className="block text-sm text-muted">
                {a.ruleName} · {clock(a.startedAt)}
                {a.resolvedAt ? `–${clock(a.resolvedAt)}` : ""}
                {a.flapping && " · flapping"}
                {a.silenced && " · silenced"}
              </span>
            </span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

function NotificationsCard({ d, resolved, silenced }: { d: IncidentDetail; resolved: boolean; silenced: boolean }) {
  const list = d.notifications;
  const inc = d.incident;
  let footer = "";
  if (!resolved) {
    if (silenced) footer = `Silenced until ${clock(inc.silencedUntil)}: nothing more is sent until then.`;
    else if (inc.notifiedSeverity) footer = inc.rootMonitorId ? "Recovery message will be sent when the check passes again." : "Recovery message will be sent when the alerts resolve.";
  }
  return (
    <Card>
      <CardHeader title="Notifications" />
      <div className="px-6 pb-5 text-[15px]">
        {list.length === 0 ? (
          <p className="text-muted">Nothing sent{inc.notifiedSeverity === "" && !resolved ? " (see the timeline for why)" : ""}.</p>
        ) : (
          <ul className="space-y-2">
            {list.map((n) => (
              <li key={n.id} className={clsx(!n.ok && "text-bad")}>
                {n.channel} · {clock(n.ts)} · {n.title}
                {!n.ok && n.error && <span className="block text-sm">{n.error}</span>}
              </li>
            ))}
          </ul>
        )}
        {footer && <p className="mt-3 text-muted">{footer}</p>}
      </div>
    </Card>
  );
}

function PostDialog({ d, onClose }: { d: IncidentDetail; onClose: () => void }) {
  const inc = d.incident;
  const [pages, setPages] = useState<number[]>(d.statusPages.map((p) => p.id));
  const [title, setTitle] = useState(inc.title);
  const [body, setBody] = useState(inc.likelyCause ? `We have identified the issue and are working on a fix.` : `We are investigating reports of problems.`);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const qc = useQueryClient();
  async function post(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api(`/api/incidents/${inc.id}/post`, { method: "POST", body: { pages, title, body } });
      qc.invalidateQueries({ queryKey: keys.incident(inc.id) });
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not post");
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title="Post to status page" description="Visitors see the title and message, never internal details like logs or causes.">
      <form onSubmit={post} className="mt-5 space-y-4">
        <fieldset>
          <legend className="mb-2 text-[15px]">Pages</legend>
          {d.statusPages.map((p) => (
            <label key={p.id} className="flex items-center gap-2 text-[15px]">
              <input type="checkbox" className="size-4 accent-[#60a5fa]" checked={pages.includes(p.id)} onChange={(e) => setPages(e.target.checked ? [...pages, p.id] : pages.filter((x) => x !== p.id))} />
              {p.title}
            </label>
          ))}
        </fieldset>
        <label className="flex flex-col gap-1.5">
          <span className="text-[15px]">Title</span>
          <input className={inputClass} value={title} onChange={(e) => setTitle(e.target.value)} maxLength={200} required />
        </label>
        <label className="flex flex-col gap-1.5">
          <span className="text-[15px]">Message</span>
          <textarea className={clsx(inputClass, "h-28 py-2")} value={body} onChange={(e) => setBody(e.target.value)} maxLength={10000} />
        </label>
        {error && (
          <p role="alert" className="text-sm text-bad">
            {error}
          </p>
        )}
        <p className="text-sm text-muted">
          <Pill tone="neutral">{inc.status === "resolved" ? "resolved" : inc.likelyCause ? "identified" : "investigating"}</Pill> started {dateTime(inc.startedAt)}
        </p>
        <div className="flex justify-end gap-3">
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" disabled={busy || pages.length === 0}>
            {busy ? "Posting…" : "Post"}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
