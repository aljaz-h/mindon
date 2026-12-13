import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { CircleCheck, PackageCheck, RefreshCw } from "lucide-react";
import { type ReactNode, useMemo, useState } from "react";
import { actionsBlocked } from "../components/ContainerActions";
import { canEdit, canManage, useMe } from "../components/auth";
import { ConfirmDialog } from "../components/Modal";
import { PageHeader } from "../components/PageHeader";
import { Button, Card, CardHeader, EmptyState, ErrorBox, Pill, Skeleton } from "../components/ui";
import { t } from "../i18n";
import { api } from "../lib/api";
import { timeAgo } from "../lib/format";
import { useNow } from "../lib/hooks";
import { keys, useContainer, useContainers, useImageUpdates, useOverview } from "../lib/queries";
import { groupStacks } from "../lib/stacks";
import type { ActionResult, ImageUpdate, LiveContainer } from "../lib/types";
import { effectiveStatus, notCheckableReason, shortDigest, versionChange } from "../lib/updates";

/** Image updates for every container, newest first, with one-click update. */
export function UpdatesPage() {
  const q = useImageUpdates();
  const containers = useContainers();
  const overview = useOverview();
  const me = useMe();
  const now = useNow(30_000);
  const qc = useQueryClient();
  const [checkErr, setCheckErr] = useState("");

  const systems = useMemo(() => new Map(overview.data?.systems.map((s) => [s.id, s.name]) ?? []), [overview.data]);
  const live = useMemo(() => new Map(containers.data?.map((c) => [c.id, c]) ?? []), [containers.data]);
  const items = useMemo(() => (q.data?.items ?? []).map((u) => effectiveStatus(u, live.get(u.containerId)) ?? u), [q.data, live]);
  const updates = items.filter((u) => u.status === "update");
  const current = items.filter((u) => u.status === "current");
  const other = items.filter((u) => u.status !== "update" && u.status !== "current");

  async function checkNow() {
    setCheckErr("");
    try {
      await api("/api/image-updates/check", { method: "POST" });
      qc.setQueryData(keys.imageUpdates, (d: typeof q.data) => d && { ...d, running: true });
    } catch (e) {
      setCheckErr(e instanceof Error ? e.message : t("auth.failed"));
    }
  }

  const running = q.data?.running;
  const subtitle = !q.data
    ? " "
    : running
      ? t("updates.checking")
      : q.data.lastRun
        ? t("updates.lastChecked", { when: timeAgo(q.data.lastRun, now) })
        : t("updates.neverChecked");

  return (
    <>
      <PageHeader
        title={t("updates.title")}
        subtitle={subtitle}
        primary={
          canEdit(me.data) ? (
            <Button variant="primary" className="h-12 px-5 text-[16px]" onClick={checkNow} disabled={!!running}>
              <RefreshCw size={18} className={running ? "animate-spin" : ""} aria-hidden /> {running ? t("updates.checkingShort") : t("updates.checkNow")}
            </Button>
          ) : undefined
        }
      />
      {checkErr && <ErrorBox error={new Error(checkErr)} />}
      {q.error && <ErrorBox error={q.error} />}
      {q.data && !q.data.enabled && (
        <p className="mb-6 rounded-lg border border-border bg-card px-4 py-3 text-sm text-muted">
          {t("updates.off")}{" "}
          {canManage(me.data) && (
            <Link to="/settings" search={{ tab: "updates" }} className="text-link hover:underline">
              {t("updates.openSettings")}
            </Link>
          )}
        </p>
      )}
      {!q.data ? (
        <Skeleton className="h-64" />
      ) : items.length === 0 ? (
        <Card>
          <EmptyState icon={<PackageCheck size={28} />} title={t("updates.noContainers")}>
            {t("updates.noContainersBody")}
          </EmptyState>
        </Card>
      ) : (
        <div className="space-y-6">
          <Card>
            <CardHeader title={t("updates.available", { count: updates.length })} />
            {updates.length === 0 ? (
              <EmptyState icon={<CircleCheck size={28} className="text-ok" />} title={t("updates.allCurrent")}>
                {t("updates.allCurrentBody")}
              </EmptyState>
            ) : (
              <Grouped items={updates} systems={systems} live={live} render={(u) => <UpdateRow key={u.containerId} u={u} now={now} />} />
            )}
          </Card>
          {current.length > 0 && (
            <Card>
              <details>
                <summary className="cursor-pointer px-6 py-5 text-[17px] font-semibold">
                  {t("updates.current", { count: current.length })}
                </summary>
                <Grouped
                  items={current}
                  systems={systems}
                  live={live}
                  render={(u) => <SimpleRow key={u.containerId} u={u} detail={u.localVersion || shortDigest(u.localDigest)} />}
                />
              </details>
            </Card>
          )}
          {other.length > 0 && (
            <Card>
              <details open={other.some((u) => u.status === "error")}>
                <summary className="cursor-pointer px-6 py-5 text-[17px] font-semibold">{t("updates.cantCheck", { count: other.length })}</summary>
                <Grouped
                  items={other}
                  systems={systems}
                  live={live}
                  render={(u) => <SimpleRow key={u.containerId} u={u} detail={notCheckableReason(u)} warn={u.status === "error"} />}
                />
              </details>
            </Card>
          )}
          <p className="text-sm text-muted">{t("updates.footnote")}</p>
        </div>
      )}
    </>
  );
}

/** Lists items under one heading per host and stack (compose project, or
 * shared name), the same grouping as the Containers page. */
function Grouped({
  items,
  systems,
  live,
  render,
}: {
  items: ImageUpdate[];
  systems: Map<string, string>;
  live: Map<number, LiveContainer>;
  render: (u: ImageUpdate) => ReactNode;
}) {
  const groups = useMemo(() => {
    const byHost = new Map<string, ImageUpdate[]>();
    for (const u of items) byHost.set(u.systemId, [...(byHost.get(u.systemId) ?? []), u]);
    const hosts = [...byHost.entries()]
      .map(([id, list]) => ({ host: systems.get(id) ?? id, list }))
      .sort((a, b) => a.host.localeCompare(b.host));
    return hosts.flatMap(({ host, list }) =>
      groupStacks(list, (u) => u.name, (u) => live.get(u.containerId)?.labels).map((st) => ({ key: `${host}/${st.key}`, host, stack: st.key ? st.name : "", items: st.items })),
    );
  }, [items, systems, live]);
  return (
    <div className="border-t border-divider">
      {groups.map((g) => (
        <section key={g.key} aria-label={g.stack ? `${g.host} · ${g.stack}` : g.host}>
          <h3 className="flex items-baseline gap-2 border-b border-divider bg-[#0f0f11] px-6 py-2 text-sm">
            <span className="text-muted">{g.host}</span>
            {g.stack && (
              <>
                <span className="text-muted" aria-hidden>
                  /
                </span>
                <span className="font-medium">{g.stack}</span>
              </>
            )}
            <span className="text-muted">· {g.items.length}</span>
          </h3>
          <ul className="divide-y divide-divider">{g.items.map(render)}</ul>
        </section>
      ))}
    </div>
  );
}

function ContainerName({ u }: { u: ImageUpdate }) {
  return (
    <Link to="/logs" search={{ c: String(u.containerId) }} className="font-mono text-[15px] font-semibold hover:underline" title={t("updates.logsOf", { name: u.name })}>
      {u.name}
    </Link>
  );
}

function SimpleRow({ u, detail, warn }: { u: ImageUpdate; detail: string; warn?: boolean }) {
  return (
    <li className="flex flex-wrap items-center gap-x-6 gap-y-1 px-6 py-3">
      <span className="min-w-[200px]">
        <ContainerName u={u} />
      </span>
      <span className="min-w-0 flex-1 truncate font-mono text-[14px] text-muted" title={u.image}>
        {u.image}
      </span>
      <span className={warn ? "text-sm text-warn" : "text-sm text-muted"}>{detail}</span>
    </li>
  );
}

function UpdateRow({ u, now }: { u: ImageUpdate; now: number }) {
  const me = useMe();
  const admin = canManage(me.data);
  const detail = useContainer(admin ? u.containerId : null);
  const qc = useQueryClient();
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [done, setDone] = useState("");
  const blocked = admin ? actionsBlocked(detail.data) : "";
  const change = versionChange(u);

  async function update() {
    setBusy(true);
    setErr("");
    try {
      const r = await api<ActionResult>(`/api/containers/${u.containerId}/actions`, { method: "POST", body: { action: "pull_recreate" } });
      setDone(r.message || t("updates.updated"));
      setConfirm(false);
      qc.invalidateQueries({ queryKey: keys.imageUpdates });
      qc.invalidateQueries({ queryKey: keys.containers });
    } catch (e) {
      setErr(e instanceof Error ? e.message : t("auth.failed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <li className="flex flex-wrap items-center gap-x-6 gap-y-2 px-6 py-4">
      <div className="min-w-[200px]">
        <ContainerName u={u} />
      </div>
      <div className="min-w-0 flex-1">
        <div className="truncate font-mono text-[14px]" title={u.ref}>
          {u.image}
        </div>
        <div className="mt-0.5 flex flex-wrap items-center gap-2 text-sm text-muted">
          {change && <Pill tone="info">{change}</Pill>}
          {u.publishedAt ? <span>{t("updates.seen", { when: timeAgo(u.publishedAt, now) })}</span> : null}
          {u.error && <span className="text-warn">{t("updates.lastCheckFailed", { error: u.error })}</span>}
        </div>
      </div>
      {done ? (
        <span role="status" className="text-sm text-ok">
          {done}
        </span>
      ) : (
        admin && (
          <Button onClick={() => setConfirm(true)} disabled={!!blocked} title={blocked || t("updates.updateHint")}>
            {t("updates.update")}
          </Button>
        )
      )}
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title={t("updates.confirmTitle", { name: u.name })}
        description={t("updates.confirmBody", { image: u.image, name: u.name })}
        confirm={t("updates.update")}
        busy={busy}
        error={err}
        onConfirm={update}
      />
    </li>
  );
}

/** A small badge for container lists: links to the Updates page. */
export function UpdateBadge({ u }: { u: ImageUpdate | undefined }) {
  if (u?.status !== "update") return null;
  const change = versionChange(u);
  return (
    <Link to="/updates" className="ml-2 inline-flex align-middle" title={change ? t("updates.badgeTitle", { change }) : t("updates.badge")}>
      <Pill tone="info" className="!px-2 !py-0 !text-[12px]">
        {t("updates.badge")}
      </Pill>
    </Link>
  );
}
