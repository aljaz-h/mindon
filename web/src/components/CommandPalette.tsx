import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Command } from "cmdk";
import { Activity, BellOff, Box, Globe, LayoutGrid, LogOut, Plus, ScrollText, Server, Settings, TriangleAlert } from "lucide-react";
import { createContext, type ReactNode, useContext, useEffect, useRef, useState } from "react";
import { api } from "../lib/api";
import { useContainers, useMonitors, useOverview } from "../lib/queries";
import { useAddServer } from "./AddServer";
import { canManage, useMe } from "./auth";

const Ctx = createContext<{ open: () => void }>({ open: () => {} });
export const usePalette = () => useContext(Ctx);

const itemClass =
  "flex cursor-pointer items-center gap-3 rounded-lg px-3 py-2.5 text-[15px] text-muted data-[selected=true]:bg-[#1f1f24] data-[selected=true]:text-text";
const groupClass = "[&_[cmdk-group-heading]]:px-3 [&_[cmdk-group-heading]]:pb-1 [&_[cmdk-group-heading]]:pt-3 [&_[cmdk-group-heading]]:text-xs [&_[cmdk-group-heading]]:uppercase [&_[cmdk-group-heading]]:tracking-wide [&_[cmdk-group-heading]]:text-[#71717a]";

/** ⌘K palette plus the "g o" / "g s" / "g c" / "g l" / "g m" / "g i" go-to shortcuts. */
export function CommandPaletteProvider({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const navigate = useNavigate();
  const lastG = useRef(0);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setOpen((o) => !o);
        return;
      }
      const t = e.target as HTMLElement;
      if (t.closest("input, textarea, [contenteditable=true]") || e.metaKey || e.ctrlKey || e.altKey) return;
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
      {open && <Palette onClose={() => setOpen(false)} />}
    </Ctx.Provider>
  );
}

function Palette({ onClose }: { onClose: () => void }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const overview = useOverview();
  const containers = useContainers();
  const monitors = useMonitors();
  const addServer = useAddServer();
  const me = useMe();
  const go = (to: string, params?: Record<string, string>, search?: Record<string, string>) => {
    onClose();
    navigate({ to, params, search });
  };

  return (
    <Command.Dialog
      open
      onOpenChange={(o) => !o && onClose()}
      label="Command palette"
      overlayClassName="fixed inset-0 z-40 bg-black/60"
      contentClassName="fixed left-1/2 top-[15vh] z-50 w-[min(640px,92vw)] -translate-x-1/2 overflow-hidden rounded-xl border border-border bg-card shadow-2xl"
    >
      <Command.Input
        placeholder="Jump to a server, container or page…"
        className="h-14 w-full border-b border-border bg-transparent px-5 text-[16px] outline-none placeholder:text-[#71717a]"
      />
      <Command.List className="max-h-[50vh] overflow-y-auto p-2">
        <Command.Empty className="px-3 py-6 text-center text-sm text-muted">Nothing found.</Command.Empty>
        <Command.Group heading="Pages" className={groupClass}>
          <Command.Item className={itemClass} onSelect={() => go("/")}>
            <LayoutGrid size={16} /> Overview
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/servers")}>
            <Server size={16} /> Servers
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/containers")}>
            <Box size={16} /> Containers
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/logs")}>
            <ScrollText size={16} /> Logs
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/monitors")}>
            <Activity size={16} /> Monitors
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/incidents")}>
            <TriangleAlert size={16} /> Incidents
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/incidents", undefined, { tab: "rules" })}>
            <TriangleAlert size={16} /> Alert rules
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/incidents", undefined, { tab: "silences" })}>
            <BellOff size={16} /> Silences &amp; quiet hours
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/status-pages")}>
            <Globe size={16} /> Status pages
          </Command.Item>
          <Command.Item className={itemClass} onSelect={() => go("/settings")}>
            <Settings size={16} /> Settings
          </Command.Item>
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
        {overview.data && overview.data.systems.length > 0 && (
          <Command.Group heading="Servers" className={groupClass}>
            {overview.data.systems.map((s) => (
              <Command.Item key={s.id} value={`server ${s.name} ${s.tags}`} className={itemClass} onSelect={() => go("/servers/$id", { id: s.id })}>
                <Server size={16} /> {s.name}
                <span className="ml-auto text-xs">{s.status}</span>
              </Command.Item>
            ))}
          </Command.Group>
        )}
        {monitors.data && monitors.data.length > 0 && (
          <Command.Group heading="Monitors" className={groupClass}>
            {monitors.data.map((m) => (
              <Command.Item key={m.id} value={`monitor ${m.name} ${m.target ?? ""} ${m.group}`} className={itemClass} onSelect={() => go("/monitors/$id", { id: String(m.id) })}>
                <Activity size={16} /> {m.name}
                <span className="ml-auto text-xs">{m.status}</span>
              </Command.Item>
            ))}
          </Command.Group>
        )}
        {containers.data && containers.data.length > 0 && (
          <Command.Group heading="Containers" className={groupClass}>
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
        <Command.Group heading="Actions" className={groupClass}>
          {canManage(me.data) && (
            <Command.Item
              className={itemClass}
              onSelect={() => {
                onClose();
                addServer.open();
              }}
            >
              <Plus size={16} /> Add server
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
            <LogOut size={16} /> Sign out
          </Command.Item>
        </Command.Group>
      </Command.List>
    </Command.Dialog>
  );
}
