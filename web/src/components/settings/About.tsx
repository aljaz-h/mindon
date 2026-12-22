import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { t } from "../../i18n";
import { api } from "../../lib/api";
import { dateTime, timeAgo, version } from "../../lib/format";
import { useNow } from "../../lib/hooks";
import { useOverview, useUpdates } from "../../lib/queries";
import type { SystemView } from "../../lib/types";
import { newer } from "../../lib/version";
import { canManage, useMe } from "../auth";
import { Button, Card, CardHeader, Pill, StatusDot } from "../ui";

export function AboutCard() {
  const me = useMe();
  const u = useUpdates();
  const info = u.data;
  const current = info?.current ?? me.data?.version ?? "";
  return (
    <Card>
      <CardHeader title={t("about.title")} />
      <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-3 px-6 pb-4 text-[15px]">
        <dt className="text-muted">{t("about.version")}</dt>
        <dd className="font-mono">{current}</dd>
        {info?.latest && (
          <>
            <dt className="text-muted">{t("about.latest")}</dt>
            <dd>
              <span className="font-mono">{info.latest.version}</span>{" "}
              <a className="text-link underline" href={info.latest.url} target="_blank" rel="noreferrer">
                {t("about.releaseNotes")}
              </a>
            </dd>
          </>
        )}
      </dl>
      <p className="px-6 pb-6 text-[15px] text-muted" role="status">
        {!info?.enabled
          ? t("about.checksOff")
          : !info.latest
            ? t("about.notChecked")
            : info.newer
              ? `${t("about.newer", { version: info.latest.version })} ${t("about.howToUpdate")}`
              : t("about.upToDate")}
      </p>
    </Card>
  );
}

function AgentRow({ s, latest, admin, now }: { s: SystemView; latest?: string; admin: boolean; now: number }) {
  const [state, setState] = useState<{ busy: boolean; msg?: string; ok?: boolean }>({ busy: false });
  const canUpdate = (s.agentFeatures ?? []).includes("update");
  const behind = !!latest && !s.isLocal && !!s.agentVersion && newer(latest, s.agentVersion);
  return (
    <li className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-divider py-3 first:border-t-0">
      <StatusDot level={s.status === "online" ? "ok" : s.status === "pending" ? "warn" : "idle"} />
      <Link to="/servers/$id" params={{ id: s.id }} className="font-medium hover:underline">
        {s.name}
      </Link>
      <span className="text-sm text-muted">{s.isLocal ? "built-in agent" : s.agentVersion ? `agent ${version(s.agentVersion)}` : "not enrolled yet"}</span>
      {behind && <Pill tone="warn">{latest}</Pill>}
      <span className="ml-auto text-sm text-muted">{s.status === "online" ? "connected" : s.lastSeenAt ? `seen ${timeAgo(s.lastSeenAt, now)}` : s.status}</span>
      {admin && behind && s.status === "online" && (
        canUpdate ? (
          <Button
            size="sm"
            disabled={state.busy}
            onClick={async () => {
              setState({ busy: true });
              try {
                const res = await api<{ ok: boolean; error?: string }>(`/api/systems/${s.id}/update`, { method: "POST" });
                setState({ busy: false, ok: res.ok, msg: res.ok ? t("agents.updated", { version: latest! }) : res.error });
              } catch (e) {
                setState({ busy: false, ok: false, msg: e instanceof Error ? e.message : String(e) });
              }
            }}
          >
            {state.busy ? t("agents.updating") : t("agents.update")}
          </Button>
        ) : (
          <span className="text-sm text-muted">{t("agents.dockerHint")}</span>
        )
      )}
      {state.msg && (
        <p className={`basis-full text-sm ${state.ok ? "text-ok" : "text-bad"}`} role={state.ok ? "status" : "alert"}>
          {state.msg}
        </p>
      )}
    </li>
  );
}

export function AgentsCard() {
  const me = useMe();
  const overview = useOverview();
  const updates = useUpdates();
  const now = useNow(5000);
  const latest = updates.data?.latest?.version;
  return (
    <Card>
      <CardHeader title="Agents" right="Remove a server to revoke its key" />
      <ul className="px-6 pb-4">
        {overview.data?.systems.map((s) => (
          <AgentRow key={s.id} s={s} latest={latest} admin={canManage(me.data)} now={now} />
        ))}
      </ul>
      {updates.data?.checkedAt ? <p className="px-6 pb-5 text-sm text-muted">Release checked {dateTime(updates.data.checkedAt)}.</p> : null}
    </Card>
  );
}
