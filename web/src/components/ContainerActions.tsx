import * as Menu from "@radix-ui/react-dropdown-menu";
import { useQueryClient } from "@tanstack/react-query";
import { CloudDownload, Play, RotateCw, Square, SquareTerminal, Trash2 } from "lucide-react";
import { lazy, type ReactNode, Suspense, useState } from "react";
import { api } from "../lib/api";
import { keys, useContainer } from "../lib/queries";
import type { ActionResult, ContainerAction, ContainerDetail } from "../lib/types";
import { canManage, useMe } from "./auth";
import { ConfirmDialog, Modal } from "./Modal";

const Terminal = lazy(() => import("./Terminal"));

const labels: Record<ContainerAction, { doing: string; label: string }> = {
  start: { doing: "Starting…", label: "Start" },
  stop: { doing: "Stopping…", label: "Stop" },
  restart: { doing: "Restarting…", label: "Restart" },
  remove: { doing: "Removing…", label: "Remove" },
  pull_recreate: { doing: "Pulling and recreating…", label: "Pull & recreate" },
};

const menuItem = "flex cursor-pointer items-center gap-2.5 rounded-md px-3 py-2 text-sm outline-none data-[highlighted]:bg-[#1f1f24] data-[disabled]:cursor-default data-[disabled]:opacity-50";

/** Why actions are unavailable for a container, or "" when they are. */
export function actionsBlocked(d: ContainerDetail | undefined): string {
  if (!d) return "Loading…";
  if (!d.actionsEnabled) return `Container actions are off for ${d.systemName}. Turn them on in the server's settings.`;
  if (!d.agentOnline) return `${d.systemName} is offline.`;
  if (!d.agentActions) return `The agent on ${d.systemName} does not allow actions (DISABLE_ACTIONS is set, or it needs an update).`;
  return "";
}

/**
 * Everything an admin can do to one container, for the log pane's menu:
 * `items` go inside the menu, `status` next to its button and `dialogs`
 * anywhere outside it. Items are disabled with an explanation when the
 * server does not allow actions; nothing is shown to non-admins.
 */
export function useContainerActions(containerId: number | null): { items: ReactNode; status: ReactNode; dialogs: ReactNode } {
  const me = useMe();
  const qc = useQueryClient();
  const detail = useContainer(containerId);
  const [busy, setBusy] = useState<ContainerAction | null>(null);
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null);
  const [confirm, setConfirm] = useState<ContainerAction | null>(null);
  const [shell, setShell] = useState(false);
  if (!containerId || !canManage(me.data)) return { items: null, status: null, dialogs: null };
  const d = detail.data;
  const blocked = actionsBlocked(d);
  const running = d?.state === "running";

  async function run(action: ContainerAction) {
    setBusy(action);
    setResult(null);
    try {
      const r = await api<ActionResult>(`/api/containers/${containerId}/actions`, { method: "POST", body: { action } });
      setResult({ ok: true, text: r.message ?? "Done" });
      setConfirm(null);
      qc.invalidateQueries({ queryKey: keys.container(containerId!) });
    } catch (e) {
      setResult({ ok: false, text: e instanceof Error ? e.message : "Failed" });
    } finally {
      setBusy(null);
      setTimeout(() => setResult(null), 6000);
    }
  }

  const off = !!blocked || !!busy;
  const items = (
    <>
      <Menu.Item className={menuItem} disabled={off} onSelect={() => run("restart")}>
        <RotateCw size={15} /> Restart
      </Menu.Item>
      {running ? (
        <Menu.Item className={menuItem} disabled={off} onSelect={() => run("stop")}>
          <Square size={15} /> Stop
        </Menu.Item>
      ) : (
        <Menu.Item className={menuItem} disabled={off} onSelect={() => run("start")}>
          <Play size={15} /> Start
        </Menu.Item>
      )}
      <Menu.Item className={menuItem} disabled={!!blocked || !running} onSelect={() => setShell(true)}>
        <SquareTerminal size={15} /> Open a shell
      </Menu.Item>
      <Menu.Item className={menuItem} disabled={off} onSelect={() => setConfirm("pull_recreate")}>
        <CloudDownload size={15} /> Pull image &amp; recreate…
      </Menu.Item>
      <Menu.Item className={`${menuItem} text-bad`} disabled={off} onSelect={() => setConfirm("remove")}>
        <Trash2 size={15} /> Remove container…
      </Menu.Item>
      {blocked && <p className="max-w-64 px-3 pb-2 pt-1 text-xs text-muted">{blocked}</p>}
    </>
  );
  const status = result ? (
    <span role="status" className={result.ok ? "text-sm text-ok" : "max-w-[360px] truncate text-sm text-bad"} title={result.text}>
      {result.text}
    </span>
  ) : busy && !confirm ? (
    <span role="status" className="text-sm text-muted">
      {labels[busy].doing}
    </span>
  ) : null;
  const dialogs = (
    <>
      {confirm === "remove" && d && (
        <ConfirmDialog
          open
          onOpenChange={(o) => !o && setConfirm(null)}
          title={`Remove ${d.name}?`}
          description={
            <>
              The container is stopped and deleted from {d.systemName}. Its volumes stay, but anything written inside the container is lost. If it is part of a
              Compose project, <code className="font-mono">docker compose up</code> creates it again.
            </>
          }
          confirm="Remove container"
          busy={busy === "remove"}
          error={result && !result.ok ? result.text : ""}
          onConfirm={() => run("remove")}
        />
      )}
      {confirm === "pull_recreate" && d && (
        <ConfirmDialog
          open
          onOpenChange={(o) => !o && setConfirm(null)}
          title={`Update ${d.name}?`}
          description={
            <>
              Pulls <code className="font-mono">{d.image}</code>. If a newer image arrives, the container is replaced by an identical one running it (same settings,
              volumes and networks), with a short downtime. If anything fails, the old container is put back.
            </>
          }
          confirm="Pull & recreate"
          busy={busy === "pull_recreate"}
          error={result && !result.ok ? result.text : ""}
          onConfirm={() => run("pull_recreate")}
        />
      )}
      {shell && d && (
        <Modal open onOpenChange={setShell} title={`Shell in ${d.name}`} description={`on ${d.systemName} · this session is recorded in the audit log`} wide>
          <Suspense fallback={<div className="mt-4 h-[60vh] rounded-lg bg-[#0a0a0b]" />}>
            <Terminal containerId={containerId} onClose={() => setShell(false)} />
          </Suspense>
        </Modal>
      )}
    </>
  );
  return { items, status, dialogs };
}
