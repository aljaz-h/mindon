import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Command, useCommandState } from "cmdk";
import {
  Activity,
  BellOff,
  Box,
  CheckCheck,
  DatabaseBackup,
  Download,
  Globe,
  KeyRound,
  House,
  LayoutGrid,
  LogOut,
  Package,
  Pause,
  Play,
  Plus,
  RefreshCw,
  RotateCw,
  ScrollText,
  Server,
  Settings,
  TriangleAlert,
  UserPlus,
} from "lucide-react";
import { createContext, type ReactNode, useCallback, useContext, useEffect, useRef, useState } from "react";
import { t } from "../i18n";
import { api } from "../lib/api";
import { useContainers, useMonitors, useOverview, useStart } from "../lib/queries";
import { useAddServer } from "./AddServer";
import { canEdit, canManage, useMe, useSetupStatus } from "./auth";
import { NewApiKeyDialog } from "./settings/Account";
import { AddUserDialog } from "./settings/Users";

const Ctx = createContext<{ open: () => void }>({ open: () => {} });
export const usePalette = () => useContext(Ctx);

const itemClass =
  "flex cursor-pointer items-center gap-3 rounded-lg px-3 py-2.5 text-[15px] text-muted data-[selected=true]:bg-[#1f1f24] data-[selected=true]:text-text";
const groupClass = "[&_[cmdk-group-heading]]:px-3 [&_[cmdk-group-heading]]:pb-1 [&_[cmdk-group-heading]]:pt-3 [&_[cmdk-group-heading]]:text-xs [&_[cmdk-group-heading]]:uppercase [&_[cmdk-group-heading]]:tracking-wide [&_[cmdk-group-heading]]:text-[#71717a]";

type Dialogs = "apiKey" | "user" | null;

/** ⌘K palette plus the "g o" / "g s" / "g c" / "g l" / "g m" / "g i" go-to shortcuts. */
export function CommandPaletteProvider({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const [dialog, setDialog] = useState<Dialogs>(null);
  const [toast, setToast] = useState<{ ok: boolean; text: string } | null>(null);
  const navigate = useNavigate();
  const setup = useSetupStatus();
  const lastG = useRef(0);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);

  const notify = useCallback((ok: boolean, text: string) => {
    setToast({ ok, text });
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setToast(null), 5000);
  }, []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setOpen((o) => !o);
        return;
      }
      const el = e.target as HTMLElement;
      if (el.closest("input, textarea, select, [contenteditable=true]") || e.metaKey || e.ctrlKey || e.altKey) return;
      if (e.key === "g") {
        lastG.current = Date.now();
        return;
      }
      if (Date.now() - lastG.current < 1000) {
        const to = { o: "/", s: "/servers", c: "/containers", l: "/logs", m: "/monitors", i: "/incidents" }[e.key];
        if (to) {
          e.preventDefault();
          navigate({ to });
        }
        lastG.current = 0;
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [navigate]);

  return (
    <Ctx.Provider value={{ open: () => setOpen(true) }}>
      {children}
      {open && <Palette onClose={() => setOpen(false)} openDialog={setDialog} notify={notify} />}
      <NewApiKeyDialog open={dialog === "apiKey"} onOpenChange={(o) => !o && setDialog(null)} />
      <AddUserDialog open={dialog === "user"} onOpenChange={(o) => !o && setDialog(null)} sso={!!setup.data?.sso} />
      <div aria-live="polite" className="pointer-events-none fixed inset-x-0 bottom-4 z-50 flex justify-center px-4">
        {toast && (
          <p role="status" className={`pointer-events-auto max-w-lg rounded-lg border bg-card px-4 py-3 text-[15px] shadow-xl ${toast.ok ? "border-ok/40" : "border-bad/50 text-bad"}`}>
            {toast.text}
          </p>
        )}
      </div>
    </Ctx.Provider>
  );
}

function Palette({ onClose, openDialog, notify }: { onClose: () => void; openDialog: (d: Dialogs) => void; notify: (ok: boolean, text: string) => void }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const overview = useOverview();
  const containers = useContainers();
  const monitors = useMonitors();
  const start = useStart();
  const addServer = useAddServer();
  const me = useMe();
  const admin = canManage(me.data);
  const editor = canEdit(me.data);
  const go = (to: string, params?: Record<string, string>, search?: Record<string, unknown>) => {
    onClose();
    navigate({ to, params, search });
  };
  /** Runs an API call from the palette and reports the outcome. */
  const run = (label: string, fn: () => Promise<unknown>, refresh: readonly unknown[][] = []) => {
    onClose();
    fn()
      .then(() => {
        notify(true, t("palette.done", { what: label }));
        refresh.forEach((k) => qc.invalidateQueries({ queryKey: k }));
      })
      .catch((e) => notify(false, `${label}: ${e instanceof Error ? e.message : String(e)}`));
  };

  return (
    <Command.Dialog
      open
      onOpenChange={(o) => !o && onClose()}
      label={t("palette.label")}
      overlayClassName="fixed inset-0 z-40 bg-black/60"
      contentClassName="fixed left-1/2 top-[10vh] z-50 w-[min(640px,94vw)] -translate-x-1/2 overflow-hidden rounded-xl border border-border bg-card shadow-2xl sm:top-[15vh]"
    >
      <Command.Input placeholder={t("palette.placeholder")} className="h-14 w-full border-b border-border bg-transparent px-5 text-[16px] outline-none placeholder:text-[#8b8b94]" />
      <Command.List className="max-h-[60vh] overflow-y-auto p-2 sm:max-h-[50vh]">
        <Command.Empty className="px-3 py-6 text-center text-sm text-muted">{t("palette.empty")}</Command.Empty>

        <Command.Group heading={t("palette.actions")} className={groupClass}>
          {editor && (
            <Command.Item className={itemClass} onSelect={() => go("/monitors", undefined, { new: true })}>
              <Plus size={16} /> {t("palette.addMonitor")}
            </Command.Item>
          )}
          {admin && (
            <Command.Item
              className={itemClass}
              onSelect={() => {
                onClose();
                addServer.open();
              }}
            >
              <Plus size={16} /> {t("palette.addServer")}
            </Command.Item>
          )}
          {admin && (
            <Command.Item
              className={itemClass}
              onSelect={() => {
                onClose();
                openDialog("user");
              }}
            >
              <UserPlus size={16} /> {t("palette.addUser")}
            </Command.Item>
          )}
          <Command.Item
            className={itemClass}
            onSelect={() => {
              onClose();
              openDialog("apiKey");
            }}
          >
            <KeyRound size={16} /> {t("palette.newApiKey")}
          </Command.Item>
          {editor && (
            <Command.Item
              className={itemClass}
              onSelect={() => run(t("palette.checkImages"), () => api("/api/image-updates/check", { method: "POST" }), [["imageUpdates"]])}
            >
              <Package size={16} /> {t("palette.checkImages")}
            </Command.Item>
          )}
          {admin && (
            <Command.Item className={itemClass} onSelect={() => run(t("palette.backupNow"), () => api("/api/backups/run", { method: "POST" }), [["backups"]])}>
              <DatabaseBackup size={16} /> {t("palette.backupNow")}
            </Command.Item>
          )}
          {admin && (
            <Command.Item
              className={itemClass}
              onSelect={() => {
                onClose();
                location.href = "/api/backups/download";
              }}
            >
              <Download size={16} /> {t("palette.downloadBackup")}
            </Command.Item>
          )}
          <Command.Item
            className={itemClass}
            onSelect={async () => {
              onClose();
              await api("/api/auth/logout", { method: "POST" }).catch(() => {});
              qc.clear();
              location.href = "/";
            }}
          >
            <LogOut size={16} /> {t("palette.signOut")}
          </Command.Item>
        </Command.Group>

        {editor && <EntityActions run={run} />}

        <Command.Group heading={t("palette.pages")} className={groupClass}>
          <Command.Item className={itemClass} onSelect={() => go("/")}>
            <LayoutGrid size={16} /> {t("nav.overview")}
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/servers")}>
            <Server size={16} /> {t("nav.servers")}
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/containers")}>
            <Box size={16} /> {t("nav.containers")}
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/logs")}>
            <ScrollText size={16} /> {t("nav.logs")}
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/monitors")}>
            <Activity size={16} /> {t("nav.monitors")}
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/incidents")}>
            <TriangleAlert size={16} /> {t("nav.incidents")}
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/incidents", undefined, { tab: "rules" })}>
            <TriangleAlert size={16} /> Alert rules
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/incidents", undefined, { tab: "silences" })}>
            <BellOff size={16} /> Silences &amp; quiet hours
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/status-pages")}>
            <Globe size={16} /> {t("nav.statusPages")}
          </Command.Item>
          <Command.Item value="services start page homepage" className={itemClass} onSelect={() => go("/")}>
            <House size={16} /> {t("start.services")}
          </Command.Item>
          <Command.Item value="updates image updates" className={itemClass} onSelect={() => go("/updates")}>
            <Package size={16} /> {t("nav.updates")}
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/settings")}>
            <Settings size={16} /> {t("nav.settings")}
          </Command.Item>
          {(["users", "notifications", "updates", "backups", "api", "about"] as const)
            .filter((x) => admin || (x !== "users" && x !== "backups" && x !== "updates"))
            .map((x) => (
              <Command.Item key={x} value={`settings ${x} ${t(`settings.tab.${x}`)}`} className={itemClass} onSelect={() => go("/settings", undefined, { tab: x })}>
                <Settings size={16} /> {t("nav.settings")} · {t(`settings.tab.${x}`)}
              </Command.Item>
            ))}
        </Command.Group>
        {overview.data && overview.data.incidents?.length > 0 && (
          <Command.Group heading="Ongoing incidents" className={groupClass}>
            {overview.data.incidents.map((i) => (
              <Command.Item key={i.id} value={`incident ${i.id} ${i.title} ${i.likelyCause}`} className={itemClass} onSelect={() => go("/incidents/$id", { id: String(i.id) })}>
                <TriangleAlert size={16} className="text-bad" /> {i.title}
                <span className="ml-auto text-xs">{i.status}</span>
              </Command.Item>
            ))}
          </Command.Group>
        )}
        {start.data && start.data.tiles.length > 0 && (
          <Command.Group heading={t("palette.services")} className={groupClass}>
            {start.data.tiles.map((x) => (
              <Command.Item
                key={`tile-${x.id}`}
                value={`service ${x.name} ${x.url} ${x.description}`}
                className={itemClass}
                onSelect={() => {
                  onClose();
                  window.open(x.url, "_blank", "noopener,noreferrer");
                }}
              >
                <House size={16} /> {x.name}
                <span className="ml-auto max-w-[50%] truncate text-xs">{x.url}</span>
              </Command.Item>
            ))}
          </Command.Group>
        )}
        {overview.data && overview.data.systems.length > 0 && (
          <Command.Group heading={t("nav.servers")} className={groupClass}>
            {overview.data.systems.map((s) => (
              <Command.Item key={s.id} value={`server ${s.name} ${s.tags}`} className={itemClass} onSelect={() => go("/servers/$id", { id: s.id })}>
                <Server size={16} /> {s.name}
                <span className="ml-auto text-xs">{s.status}</span>
              </Command.Item>
            ))}
          </Command.Group>
        )}
        {monitors.data && monitors.data.length > 0 && (
          <Command.Group heading={t("nav.monitors")} className={groupClass}>
            {monitors.data.map((m) => (
              <Command.Item key={m.id} value={`monitor ${m.name} ${m.target ?? ""} ${m.group}`} className={itemClass} onSelect={() => go("/monitors/$id", { id: String(m.id) })}>
                <Activity size={16} /> {m.name}
                <span className="ml-auto text-xs">{m.status}</span>
              </Command.Item>
            ))}
          </Command.Group>
        )}
        {containers.data && containers.data.length > 0 && (
          <Command.Group heading={t("nav.containers")} className={groupClass}>
            {containers.data.map((c) => (
              <Command.Item
                key={`${c.systemId}/${c.id}`}
                value={`container ${c.name} ${c.systemName} ${c.image}`}
                className={itemClass}
                onSelect={() => (c.id ? go("/logs", undefined, { c: String(c.id) }) : go("/servers/$id", { id: c.systemId }))}
              >
                <ScrollText size={16} /> <span className="font-mono">{c.name}</span>
                <span className="ml-auto text-xs">logs · on {c.systemName}</span>
              </Command.Item>
            ))}
          </Command.Group>
        )}
      </Command.List>
    </Command.Dialog>
  );
}

/** Actions on one incident, monitor, server or container. They appear once
 * something is typed, so the empty palette stays short. */
function EntityActions({ run }: { run: (label: string, fn: () => Promise<unknown>, refresh?: readonly unknown[][]) => void }) {
  const search = useCommandState((s) => s.search);
  const overview = useOverview();
  const monitors = useMonitors();
  const containers = useContainers();
  const me = useMe();
  if (search.trim().length < 2) return null;
  const admin = canManage(me.data);
  const systems = overview.data?.systems ?? [];
  const actionable = new Set(systems.filter((s) => s.actionsEnabled && (s.agentFeatures ?? []).includes("actions") && s.status === "online").map((s) => s.id));
  const post = (path: string, body: unknown = {}) => () => api(path, { method: "POST", body });
  return (
    <Command.Group heading={`${t("palette.actions")} · ${search.trim()}`} className={groupClass}>
      {(overview.data?.incidents ?? [])
        .filter((i) => i.status === "open")
        .map((i) => {
          const label = t("palette.ackIncident", { title: i.title });
          return (
            <Command.Item key={`ack-${i.id}`} value={`acknowledge ack incident ${i.title}`} className={itemClass} onSelect={() => run(label, post(`/api/incidents/${i.id}/ack`), [["overview"], ["incidents"]])}>
              <CheckCheck size={16} /> {label}
            </Command.Item>
          );
        })}
      {(monitors.data ?? []).map((m) => {
        const paused = m.status === "paused";
        const label = paused ? t("palette.resumeMonitor", { name: m.name }) : t("palette.pauseMonitor", { name: m.name });
        const check = t("palette.checkMonitor", { name: m.name });
        return [
          <Command.Item
            key={`pause-${m.id}`}
            value={`${paused ? "resume" : "pause"} monitor ${m.name}`}
            className={itemClass}
            onSelect={() => run(label, post(`/api/monitors/${m.id}/pause`, { paused: !paused }), [["monitors"]])}
          >
            {paused ? <Play size={16} /> : <Pause size={16} />} {label}
          </Command.Item>,
          !paused && (
            <Command.Item key={`check-${m.id}`} value={`check test monitor now ${m.name}`} className={itemClass} onSelect={() => run(check, post(`/api/monitors/${m.id}/test`), [["monitors"]])}>
              <RefreshCw size={16} /> {check}
            </Command.Item>
          ),
        ];
      })}
      {systems.map((s) => {
        const label = `Silence ${s.name} for 1 hour`;
        return (
          <Command.Item
            key={`silence-${s.id}`}
            value={`silence mute server ${s.name}`}
            className={itemClass}
            onSelect={() => run(label, () => api("/api/silences", { method: "POST", body: { systemId: s.id, minutes: 60, reason: "from ⌘K" } }), [["silences"]])}
          >
            <BellOff size={16} /> {label}
          </Command.Item>
        );
      })}
      {admin &&
        (containers.data ?? [])
          .filter((c) => c.id && actionable.has(c.systemId))
          .map((c) => {
            const label = t("palette.restartContainer", { name: c.name });
            return (
              <Command.Item
                key={`restart-${c.systemId}-${c.id}`}
                value={`restart container ${c.name} ${c.systemName}`}
                className={itemClass}
                onSelect={() => run(label, post(`/api/containers/${c.id}/actions`, { action: "restart" }), [["containers"]])}
              >
                <RotateCw size={16} /> {label}
                <span className="ml-auto text-xs">on {c.systemName}</span>
              </Command.Item>
            );
          })}
    </Command.Group>
  );
}
