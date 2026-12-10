import * as Menu from "@radix-ui/react-dropdown-menu";
import { useQueryClient } from "@tanstack/react-query";
import { MoreHorizontal, RotateCw, SquareTerminal } from "lucide-react";
import { lazy, Suspense, useState } from "react";
import { api } from "../lib/api";
import { keys, useContainer } from "../lib/queries";
import type { ActionResult, ContainerAction, ContainerDetail } from "../lib/types";
import { canManage, useMe } from "./auth";
import { ConfirmDialog, Modal } from "./Modal";
import { Button } from "./ui";

const Terminal = lazy(() => import("./Terminal"));

const labels: Record<ContainerAction, { doing: string; label: string }> = {
  start: { doing: "Starting…", label: "Start" },
  stop: { doing: "Stopping…", label: "Stop" },
  restart: { doing: "Restarting…", label: "Restart" },
  remove: { doing: "Removing…", label: "Remove" },
  pull_recreate: { doing: "Pulling and recreating…", label: "Pull & recreate" },
};

const menuItem = "cursor-pointer rounded-md px-3 py-2 text-sm outline-none data-[highlighted]:bg-[#1f1f24] data-[disabled]:cursor-default data-[disabled]:opacity-50";

/** Why actions are unavailable for a container, or "" when they are. */
export function actionsBlocked(d: ContainerDetail | undefined): string {
  if (!d) return "Loading…";
  if (!d.actionsEnabled) return `Container actions are off for ${d.systemName}. Turn them on in the server's settings.`;
  if (!d.agentOnline) return `${d.systemName} is offline.`;
  if (!d.agentActions) return `The agent on ${d.systemName} does not allow actions (DISABLE_ACTIONS is set, or it needs an update).`;
  return "";
}

/**
 * Restart, shell and a menu with the other actions for one container.
 * Admins only; disabled with an explanation when the server does not allow
 * actions.
 */
export function ContainerActions({ containerId, compact }: { containerId: number; compact?: boolean }) {
  const me = useMe();
  const qc = useQueryClient();
  const detail = useContainer(containerId);
  const [busy, setBusy] = useState<ContainerAction | null>(null);
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null);
  const [confirm, setConfirm] = useState<ContainerAction | null>(null);
  const [shell, setShell] = useState(false);
  if (!canManage(me.data)) return null;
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
      qc.invalidateQueries({ queryKey: keys.container(containerId) });
    } catch (e) {
      setResult({ ok: false, text: e instanceof Error ? e.message : "Failed" });
    } finally {
      setBusy(null);
      setTimeout(() => setResult(null), 6000);
    }
  }

  const size = compact ? "sm" : "md";
  return (
    <div className="flex items-center gap-2">
      {result && (
        <span role="status" className={result.ok ? "text-sm text-ok" : "max-w-[360px] truncate text-sm text-bad"} title={result.text}>
          {result.text}
        </span>
      )}
      {busy && !confirm && (
        <span role="status" className="text-sm text-muted">
          {labels[busy].doing}
        </span>
      )}
      <Button size={size} disabled={!!blocked || !!busy} title={blocked || "Restart the container"} onClick={() => run("restart")}>
        <RotateCw size={15} />
        {!compact && "Restart"}
      </Button>
      <Button size={size} disabled={!!blocked || !running} title={blocked || (running ? "Open a shell in the container" : "Start the container to open a shell")} onClick={() => setShell(true)}>
        <SquareTerminal size={15} />
        {!compact && "Shell"}
      </Button>
      <Menu.Root>
        <Menu.Trigger asChild>
          <Button size={size} aria-label="More container actions" className={compact ? "px-2" : "px-3"}>
            <MoreHorizontal size={16} />
          </Button>
        </Menu.Trigger>
        <Menu.Portal>
          <Menu.Content align="end" sideOffset={6} className="z-50 min-w-52 rounded-lg border border-border bg-card p-1 shadow-xl">
            {blocked && <div className="max-w-64 px-3 py-2 text-xs text-muted">{blocked}</div>}
            <Menu.Item className={menuItem} disabled={!!blocked || running || !!busy} onSelect={() => run("start")}>
              Start
            </Menu.Item>
            <Menu.Item className={menuItem} disabled={!!blocked || !running || !!busy} onSelect={() => run("stop")}>
              Stop
            </Menu.Item>
            <Menu.Item className={menuItem} disabled={!!blocked || !!busy} onSelect={() => setConfirm("pull_recreate")}>
              Pull image & recreate…
            </Menu.Item>
            <Menu.Item className={`${menuItem} text-bad`} disabled={!!blocked || !!busy} onSelect={() => setConfirm("remove")}>
              Remove container…
            </Menu.Item>
          </Menu.Content>
        </Menu.Portal>
      </Menu.Root>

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
    </div>
  );
}
