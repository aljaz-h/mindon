import { Link } from "@tanstack/react-router";
import { Activity, Server } from "lucide-react";
import { clsx } from "clsx";
import type { ReactNode } from "react";
import { useAddServer } from "../components/AddServer";
import { canManage, useMe } from "../components/auth";
import { clockDuration } from "../components/incidents/bits";
import { CheckStrip, MonitorStatusDot } from "../components/monitors/bits";
import { PageHeader } from "../components/PageHeader";
import { StartPage } from "./Start";
import { SystemsTable, SystemsTableSkeleton } from "../components/SystemsTable";
import { Button, Card, CardHeader, EmptyState, ErrorBox, Skeleton, StatusDot } from "../components/ui";
import { clock, dateTime, timeAgo } from "../lib/format";
import { useLiveStatus, useNow } from "../lib/hooks";
import { useMonitors, useOverview } from "../lib/queries";
import type { IncidentRow, MindonEvent, Overview } from "../lib/types";

function SummaryCard({ label, value, unit, foot, footClass }: { label: string; value: ReactNode; unit?: string; foot: ReactNode; footClass?: string }) {
  return (
    <Card className="min-w-0 px-4 py-4 sm:px-6 sm:py-5">
      <p className="text-[14px] text-muted sm:text-[16px]">{label}</p>
      <p className="mt-2 flex items-baseline gap-1.5">
        <span className="tabular text-[28px] font-semibold sm:text-[36px] leading-none tracking-tight">{value}</span>
        {unit && <span className="text-[15px] font-medium text-muted sm:text-[20px]">{unit}</span>}
      </p>
      <p className={clsx("mt-2 text-[13px] sm:mt-3 sm:text-[15px]", footClass ?? "text-muted")}>{foot}</p>
    </Card>
  );
}

function MonitorsSummary() {
  const monitors = useMonitors();
  const list = (monitors.data ?? []).filter((m) => m.enabled);
  const up = list.filter((m) => m.status === "up").length;
  const down = list.filter((m) => m.status === "down");
  return (
    <SummaryCard
      label="Monitors"
      value={monitors.data ? up : "—"}
      unit={`/ ${list.length} up`}
      foot={!monitors.data ? "Loading…" : list.length === 0 ? "No monitors yet" : down.length ? `${down.map((m) => m.name).join(", ")} down` : "All checks passing"}
      footClass={down.length ? "text-bad" : list.length ? "text-ok" : undefined}
    />
  );
}

/** The red banner for ongoing incidents, with what was linked to them. */
function IncidentBanner({ incidents, now }: { incidents: IncidentRow[]; now: number }) {
  if (!incidents?.length) return null;
  return (
    <div className="mb-8 space-y-3">
      {incidents.slice(0, 3).map((i) => (
        <div key={i.id} role="alert">
          <Link
            to="/incidents/$id"
            params={{ id: String(i.id) }}
            className={clsx(
              "flex flex-wrap items-center gap-x-4 gap-y-1 rounded-[12px] border px-5 py-4 hover:brightness-110",
              i.severity === "bad" ? "border-bad/40 bg-[#1f0d0e]" : "border-warn/40 bg-[#1a1608]",
            )}
          >
            <StatusDot level={i.severity} pulse={i.status === "open"} />
            <span className="text-[16px] font-semibold">
              {i.title} <span className="font-normal text-muted">· {clockDuration(now - i.startedAt)}</span>
            </span>
            {i.linked && (
              <span className="min-w-0 basis-full truncate text-[15px] text-muted md:flex-1 md:basis-auto">
                <span className="text-text">Linked:</span> {i.linked}
              </span>
            )}
            <span className="ml-auto whitespace-nowrap text-[15px] text-link">Open timeline →</span>
          </Link>
        </div>
      ))}
      {incidents.length > 3 && (
        <Link to="/incidents" className="block text-sm text-link hover:underline">
          {incidents.length - 3} more ongoing →
        </Link>
      )}
    </div>
  );
}

function MonitorsCard({ now }: { now: number }) {
  const q = useMonitors();
  const list = (q.data ?? []).filter((m) => m.enabled);
  list.sort((a, b) => Number(b.status === "down") - Number(a.status === "down") || a.name.localeCompare(b.name));
  return (
    <Card>
      <CardHeader title="Monitors" right="Last 40 checks" />
      {!q.data ? (
        <div className="space-y-3 px-6 pb-6">
          {[0, 1, 2].map((i) => (
            <Skeleton key={i} className="h-6" />
          ))}
        </div>
      ) : list.length === 0 ? (
        <EmptyState
          icon={<Activity size={28} />}
          title="No monitors yet"
          action={
            <Link to="/monitors" className="text-link underline">
              Add a monitor →
            </Link>
          }
        >
          HTTP, TCP, ping, DNS, certificate and heartbeat checks, linked to the container and host behind them.
        </EmptyState>
      ) : (
        <ul className="px-6 pb-4">
          {list.slice(0, 10).map((m) => (
            <li key={m.id} className="border-t border-divider first:border-t-0">
              <Link to="/monitors/$id" params={{ id: String(m.id) }} className="flex items-center gap-4 py-3 hover:text-link">
                <MonitorStatusDot status={m.status} />
                <span className="w-40 shrink-0 truncate text-[16px]">{m.name}</span>
                <CheckStrip checks={m.recent} slots={40} className="h-6 min-w-0 flex-1" />
                <span className="w-20 shrink-0 text-right text-sm tabular text-muted">{m.lastCheckAt ? timeAgo(m.lastCheckAt, now) : "—"}</span>
              </Link>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

function Summary({ data }: { data: Overview }) {
  const t = data.totals;
  const offline = data.systems.filter((s) => s.status === "offline");
  const c = t.containers;
  const stopped = [c.stopped ? `${c.stopped} stopped` : "", c.restarting ? `${c.restarting} restarting` : "", c.unhealthy ? `${c.unhealthy} unhealthy` : ""].filter(Boolean);
  return (
    <div className="mb-8 grid grid-cols-2 gap-3 sm:gap-6 xl:grid-cols-4">
      <SummaryCard
        label="Servers"
        value={t.online}
        unit={`/ ${t.servers} online`}
        foot={offline.length === 0 ? (t.servers ? "All agents connected" : "No servers yet") : `${offline.map((s) => s.name).join(", ")} offline`}
        footClass={offline.length === 0 ? (t.servers ? "text-ok" : undefined) : "text-warn"}
      />
      <SummaryCard
        label="Containers"
        value={c.running}
        unit="running"
        foot={stopped.length ? stopped.join(" · ") : c.total ? "All running" : "No containers found"}
        footClass={c.restarting || c.unhealthy ? "text-warn" : undefined}
      />
      <MonitorsSummary />
      <SummaryCard
        label="Incidents"
        value={data.incidents?.length ?? 0}
        unit="ongoing"
        foot={data.incidents?.length ? data.incidents.map((i) => i.title).join(", ") : "Nothing needs attention"}
        footClass={data.incidents?.length ? "text-bad" : "text-ok"}
      />
    </div>
  );
}

const sevLevel = { ok: "ok", warn: "warn", bad: "bad", info: "info" } as const;

export function EventFeed({ events, now }: { events: MindonEvent[]; now: number }) {
  if (events.length === 0) {
    return <EmptyState title="Nothing has happened yet">Container starts, restarts and agent connections show up here.</EmptyState>;
  }
  const today = new Date(now).toDateString();
  return (
    <ul className="px-6 pb-4">
      {events.map((e) => (
        <li key={e.id} className="flex items-baseline gap-4 border-t border-divider py-3.5 first:border-t-0">
          <time dateTime={new Date(e.ts).toISOString()} title={timeAgo(e.ts, now)} className="w-14 shrink-0 font-mono text-[14px] text-muted">
            {new Date(e.ts).toDateString() === today ? clock(e.ts) : dateTime(e.ts).split(",")[0]}
          </time>
          <StatusDot level={sevLevel[e.severity]} className="relative -top-0.5" />
          <span className="text-[16px]">{e.text}</span>
        </li>
      ))}
    </ul>
  );
}

export function OverviewPage() {
  const q = useOverview();
  const now = useNow();
  const status = useLiveStatus();
  const addServer = useAddServer();
  const me = useMe();
  const data = q.data;
  const lastUpdate = data ? Math.max(0, ...data.systems.map((s) => s.hostTs || 0)) : 0;

  return (
    <>
      <PageHeader
        title="Dashboard"
        subtitle={
          data ? (
            <span>
              {data.totals.servers} {data.totals.servers === 1 ? "server" : "servers"} · {data.totals.containers.total} containers ·{" "}
              <span className={status === "open" ? "text-muted" : "text-warn"}>{status === "open" ? "live" : "reconnecting…"}</span>
            </span>
          ) : (
            <Skeleton className="h-5 w-64" />
          )
        }
      />
      {data && <IncidentBanner incidents={data.incidents} now={now} />}
      {q.error ? (
        <ErrorBox error={q.error} />
      ) : !data ? (
        <div className="mb-8 grid grid-cols-2 gap-3 sm:gap-6 xl:grid-cols-4">
          {[0, 1, 2, 3].map((i) => (
            <Skeleton key={i} className="h-[150px]" />
          ))}
        </div>
      ) : (
        <Summary data={data} />
      )}

      <section className="mb-10" aria-label="Services">
        <StartPage embedded />
      </section>

      <Card className="mb-8">
        <CardHeader title="Systems" right={lastUpdate ? `Updated ${timeAgo(lastUpdate, now)}` : null} />
        {!data ? (
          <SystemsTableSkeleton />
        ) : data.systems.length === 0 ? (
          <EmptyState
            icon={<Server size={28} />}
            title="No servers yet"
            action={canManage(me.data) && <Button variant="primary" onClick={addServer.open}>Add server</Button>}
          >
            The hub monitors its own machine automatically when it can see /proc and the Docker socket. Add other machines with a one-line command.
          </EmptyState>
        ) : (
          <SystemsTable systems={data.systems} now={now} />
        )}
      </Card>

      <div className="grid grid-cols-1 gap-8 xl:grid-cols-[3fr_2fr]">
        <MonitorsCard now={now} />
        <Card>
          <CardHeader title="Recent events" />
          {data ? <EventFeed events={data.events} now={now} /> : <div className="space-y-3 px-6 pb-6">{[0, 1, 2, 3].map((i) => <Skeleton key={i} className="h-5" />)}</div>}
        </Card>
      </div>
    </>
  );
}
