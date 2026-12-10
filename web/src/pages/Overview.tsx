import { Activity, Server } from "lucide-react";
import { clsx } from "clsx";
import type { ReactNode } from "react";
import { useAddServer } from "../components/AddServer";
import { canManage, useMe } from "../components/auth";
import { PageHeader } from "../components/PageHeader";
import { SystemsTable, SystemsTableSkeleton } from "../components/SystemsTable";
import { Button, Card, CardHeader, EmptyState, ErrorBox, Skeleton, StatusDot } from "../components/ui";
import { clock, dateTime, timeAgo } from "../lib/format";
import { useLiveStatus, useNow } from "../lib/hooks";
import { useOverview } from "../lib/queries";
import type { MindonEvent, Overview } from "../lib/types";

function SummaryCard({ label, value, unit, foot, footClass }: { label: string; value: ReactNode; unit?: string; foot: ReactNode; footClass?: string }) {
  return (
    <Card className="px-6 py-5">
      <p className="text-[16px] text-muted">{label}</p>
      <p className="mt-2 flex items-baseline gap-1.5">
        <span className="tabular text-[36px] font-semibold leading-none tracking-tight">{value}</span>
        {unit && <span className="text-[20px] font-medium text-muted">{unit}</span>}
      </p>
      <p className={clsx("mt-3 text-[15px]", footClass ?? "text-muted")}>{foot}</p>
    </Card>
  );
}

function Summary({ data }: { data: Overview }) {
  const t = data.totals;
  const offline = data.systems.filter((s) => s.status === "offline");
  const c = t.containers;
  const stopped = [c.stopped ? `${c.stopped} stopped` : "", c.restarting ? `${c.restarting} restarting` : "", c.unhealthy ? `${c.unhealthy} unhealthy` : ""].filter(Boolean);
  return (
    <div className="mb-8 grid grid-cols-1 gap-6 sm:grid-cols-2 xl:grid-cols-4">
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
      <SummaryCard label="Monitors" value="—" foot="Uptime checks are coming in a later release" />
      <SummaryCard label="Log errors (1h)" value="—" foot="Log search is coming in a later release" />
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
        title="Overview"
        subtitle={
          data ? (
            <span className="flex items-center gap-1.5">
              {data.totals.servers} {data.totals.servers === 1 ? "server" : "servers"} · {data.totals.containers.total} containers ·{" "}
              <span className={status === "open" ? "text-muted" : "text-warn"}>{status === "open" ? "live" : "reconnecting…"}</span>
            </span>
          ) : (
            <Skeleton className="h-5 w-64" />
          )
        }
      />
      {q.error ? (
        <ErrorBox error={q.error} />
      ) : !data ? (
        <div className="mb-8 grid grid-cols-1 gap-6 sm:grid-cols-2 xl:grid-cols-4">
          {[0, 1, 2, 3].map((i) => (
            <Skeleton key={i} className="h-[150px]" />
          ))}
        </div>
      ) : (
        <Summary data={data} />
      )}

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
        <Card>
          <CardHeader title="Monitors" right="Last 40 checks" />
          <EmptyState icon={<Activity size={28} />} title="Uptime monitors are on the way">
            HTTP, TCP, ping, DNS, certificate and heartbeat checks, linked to the container and host behind them, arrive in a later release.
          </EmptyState>
        </Card>
        <Card>
          <CardHeader title="Recent events" />
          {data ? <EventFeed events={data.events} now={now} /> : <div className="space-y-3 px-6 pb-6">{[0, 1, 2, 3].map((i) => <Skeleton key={i} className="h-5" />)}</div>}
        </Card>
      </div>
    </>
  );
}
