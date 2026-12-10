import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useMe } from "../components/auth";
import { AuditCard, LogAlertsCard, LogStorageCard } from "../components/LogSettings";
import { ChannelsCard } from "../components/monitors/Channels";
import { PageHeader } from "../components/PageHeader";
import { Button, Card, CardHeader, Kbd, StatusDot } from "../components/ui";
import { api } from "../lib/api";
import { timeAgo } from "../lib/format";
import { useNow } from "../lib/hooks";
import { useOverview } from "../lib/queries";

export function SettingsPage() {
  const me = useMe();
  const qc = useQueryClient();
  const overview = useOverview();
  const now = useNow(5000);
  const u = me.data?.user;
  return (
    <>
      <PageHeader title="Settings" actions={false} />
      <div className="grid max-w-4xl gap-6">
        <Card>
          <CardHeader title="Account" />
          <div className="flex items-center justify-between gap-4 px-6 pb-6">
            <div>
              <p className="font-medium">{u?.name || u?.email}</p>
              <p className="text-sm text-muted">
                {u?.email} · {u?.role}
              </p>
            </div>
            <Button
              onClick={async () => {
                await api("/api/auth/logout", { method: "POST" }).catch(() => {});
                qc.clear();
                location.href = "/";
              }}
            >
              Sign out
            </Button>
          </div>
        </Card>
        <Card>
          <CardHeader title="Agents" right="Remove a server to revoke its key" />
          <ul className="px-6 pb-4">
            {overview.data?.systems.map((s) => (
              <li key={s.id} className="flex items-center gap-3 border-t border-divider py-3 first:border-t-0">
                <StatusDot level={s.status === "online" ? "ok" : s.status === "pending" ? "warn" : "idle"} />
                <Link to="/servers/$id" params={{ id: s.id }} className="font-medium hover:underline">
                  {s.name}
                </Link>
                <span className="text-sm text-muted">{s.isLocal ? "built-in agent" : s.agentVersion ? `agent v${s.agentVersion}` : "not enrolled yet"}</span>
                <span className="ml-auto text-sm text-muted">{s.status === "online" ? "connected" : s.lastSeenAt ? `seen ${timeAgo(s.lastSeenAt, now)}` : s.status}</span>
              </li>
            ))}
          </ul>
        </Card>
        <ChannelsCard />
        <LogStorageCard />
        <LogAlertsCard />
        <AuditCard />
        <Card>
          <CardHeader title="Keyboard shortcuts" />
          <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-3 px-6 pb-6 text-[15px]">
            <dt><Kbd>⌘K</Kbd> / <Kbd>Ctrl K</Kbd></dt>
            <dd className="text-muted">Search and jump anywhere</dd>
            <dt><Kbd>g</Kbd> <Kbd>o</Kbd></dt>
            <dd className="text-muted">Go to overview</dd>
            <dt><Kbd>g</Kbd> <Kbd>s</Kbd></dt>
            <dd className="text-muted">Go to servers</dd>
            <dt><Kbd>g</Kbd> <Kbd>c</Kbd></dt>
            <dd className="text-muted">Go to containers</dd>
            <dt><Kbd>g</Kbd> <Kbd>l</Kbd></dt>
            <dd className="text-muted">Go to logs</dd>
            <dt><Kbd>g</Kbd> <Kbd>m</Kbd></dt>
            <dd className="text-muted">Go to monitors</dd>
            <dt><Kbd>/</Kbd></dt>
            <dd className="text-muted">Search the focused log pane</dd>
          </dl>
        </Card>
      </div>
    </>
  );
}
