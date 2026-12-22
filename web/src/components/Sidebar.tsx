import * as Dialog from "@radix-ui/react-dialog";
import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useRouterState } from "@tanstack/react-router";
import { clsx } from "clsx";
import { Activity, ArrowUpCircle, Box, Globe, LayoutGrid, LogOut, Menu, Package, Search, Server, Settings, Terminal, TriangleAlert, UserRound, X } from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";
import { t } from "../i18n";
import { api } from "../lib/api";
import { useImageUpdates, useOverview, useUpdates } from "../lib/queries";
import { canManage, useMe } from "./auth";
import { usePalette } from "./CommandPalette";
import { Logo, LogoMark } from "./Logo";

interface NavItem {
  to: string;
  label: string;
  icon: ReactNode;
  badge?: number;
  /** Red for problems (default), amber for things to do. */
  badgeTone?: "bad" | "warn";
}

interface NavSection {
  /** Heading shown above the links; the first section has none. */
  title?: string;
  items: NavItem[];
}

function navSections(openIncidents: number, imageUpdates: number): NavSection[] {
  return [
    {
      items: [
        { to: "/", label: t("nav.overview"), icon: <LayoutGrid size={19} /> },
      ],
    },
    {
      title: t("nav.section.infra"),
      items: [
        { to: "/servers", label: t("nav.servers"), icon: <Server size={19} /> },
        { to: "/containers", label: t("nav.containers"), icon: <Box size={19} /> },
        { to: "/logs", label: t("nav.logs"), icon: <Terminal size={19} /> },
        { to: "/updates", label: t("nav.updates"), icon: <Package size={19} />, badge: imageUpdates, badgeTone: "warn" },
      ],
    },
    {
      title: t("nav.section.uptime"),
      items: [
        { to: "/monitors", label: t("nav.monitors"), icon: <Activity size={19} /> },
        { to: "/incidents", label: t("nav.incidents"), icon: <TriangleAlert size={19} />, badge: openIncidents },
        { to: "/status-pages", label: t("nav.statusPages"), icon: <Globe size={19} /> },
      ],
    },
  ];
}

/** The navigation sections, split by thin dividers. Headings show wherever
 * labels do; the icon rail keeps only the dividers. */
function NavSections({ sections, mode, onNavigate }: { sections: NavSection[]; mode: Mode; onNavigate?: () => void }) {
  return (
    <nav aria-label={t("nav.main")} className="flex flex-col">
      {sections.map((sec, i) => (
        <div key={sec.title ?? i} role="group" aria-label={sec.title} className={clsx("flex flex-col gap-1", i > 0 && "mt-3 border-t border-divider pt-3")}>
          {sec.title && (
            <p
              aria-hidden
              className={clsx(
                "px-3 pb-1 text-[12px] font-medium uppercase tracking-wider text-muted",
                mode === "icons" ? "hidden" : mode === "rail" ? "hidden lg:block" : "",
              )}
            >
              {sec.title}
            </p>
          )}
          {sec.items.map((it) => (
            <NavLink key={it.to} item={it} mode={mode} onNavigate={onNavigate} />
          ))}
        </div>
      ))}
    </nav>
  );
}

const linkClass =
  "flex items-center gap-3 rounded-lg px-3 py-2.5 text-[16px] text-muted transition-colors hover:bg-card-hover hover:text-text data-[status=active]:bg-[#18181b] data-[status=active]:text-text data-[status=active]:font-medium";

/** How a nav link renders: "rail" (icons; labels from lg up), "icons" (always
 * icons) or "full" (the phone drawer). */
type Mode = "rail" | "icons" | "full";

function NavLink({ item, mode, onNavigate }: { item: NavItem; mode: Mode; onNavigate?: () => void }) {
  const iconOnly = mode === "icons";
  return (
    <Link
      to={item.to}
      onClick={onNavigate}
      className={clsx(linkClass, "relative", iconOnly && "justify-center")}
      activeOptions={{ exact: item.to === "/" }}
      title={item.label}
    >
      {item.icon}
      <span className={clsx("flex-1", iconOnly ? "sr-only" : mode === "rail" ? "sr-only lg:not-sr-only" : "")}>{item.label}</span>
      {!!item.badge && (
        <span
          className={clsx(
            item.badgeTone === "warn" ? "bg-warn" : "bg-bad",
            "min-w-5 rounded-full px-1.5 text-center text-[12px] font-semibold leading-5 text-bg",
            mode === "full" ? "" : iconOnly ? "absolute right-1 top-1" : "absolute right-1 top-1 lg:static",
          )}
        >
          <span aria-hidden>{item.badge}</span>
          <span className="sr-only">{item.badgeTone === "warn" ? t("nav.imageUpdates", { count: item.badge }) : t("nav.ongoing", { count: item.badge })}</span>
        </span>
      )}
    </Link>
  );
}

/** A quiet note for admins when a newer release exists. */
function UpdateNotice({ mode }: { mode: Mode }) {
  const me = useMe();
  const updates = useUpdates();
  if (!canManage(me.data) || !updates.data?.newer || !updates.data.latest) return null;
  const label = t("nav.update", { version: updates.data.latest.version });
  return (
    <Link
      to="/settings"
      search={{ tab: "about" }}
      title={label}
      className={clsx("mb-2 flex items-center gap-3 rounded-lg px-3 py-2 text-[14px] text-link hover:bg-card-hover", mode === "icons" && "justify-center")}
    >
      <ArrowUpCircle size={18} aria-hidden />
      <span className={clsx(mode === "icons" ? "sr-only" : mode === "rail" ? "sr-only lg:not-sr-only" : "")}>{label}</span>
    </Link>
  );
}

function useUpdateCount() {
  const q = useImageUpdates();
  return q.data?.items.filter((u) => u.status === "update").length ?? 0;
}

function useOpenIncidents() {
  const overview = useOverview();
  return overview.data?.incidents?.length ?? 0;
}

/** Main navigation. compact shows icons only (the log viewer needs the room).
 * Below md it is replaced by MobileBar. */
export function Sidebar({ compact = false }: { compact?: boolean }) {
  const open = useOpenIncidents();
  const updates = useUpdateCount();
  const mode: Mode = compact ? "icons" : "rail";
  return (
    <aside className={clsx("sticky top-0 hidden h-screen w-[72px] shrink-0 flex-col border-r border-border bg-sidebar px-3 py-6 md:flex", !compact && "lg:w-[290px] lg:px-5")}>
      <Link to="/" className={clsx("mb-6", compact ? "flex justify-center" : "px-2 lg:px-3")} aria-label="Mindon overview">
        <span className={clsx("hidden", !compact && "lg:inline")}>
          <Logo />
        </span>
        <span className={clsx(!compact && "lg:hidden")}>
          <LogoMark size={30} />
        </span>
      </Link>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <NavSections sections={navSections(open, updates)} mode={mode} />
      </div>
      <div className="mt-3 border-t border-divider pt-3">
        <UpdateNotice mode={mode} />
        <AccountRow mode={mode} />
      </div>
    </aside>
  );
}

/** Phone header: logo, search and a menu button that opens the navigation
 * as a drawer. */
export function MobileBar() {
  const [open, setOpen] = useState(false);
  const incidents = useOpenIncidents();
  const updates = useUpdateCount();
  const palette = usePalette();
  const path = useRouterState({ select: (s) => s.location.pathname });
  useEffect(() => setOpen(false), [path]);
  const close = () => setOpen(false);
  return (
    <header className="sticky top-0 z-30 flex h-14 items-center gap-2 border-b border-border bg-sidebar/95 px-3 backdrop-blur md:hidden">
      <Dialog.Root open={open} onOpenChange={setOpen}>
        <Dialog.Trigger asChild>
          <button type="button" className="relative flex size-11 items-center justify-center rounded-lg text-muted hover:bg-card-hover hover:text-text" aria-label={t("nav.openMenu")}>
            <Menu size={22} />
            {incidents > 0 && <span className="absolute right-2 top-2 size-2.5 rounded-full bg-bad" aria-hidden />}
          </button>
        </Dialog.Trigger>
        <Dialog.Portal>
          <Dialog.Overlay className="fixed inset-0 z-40 bg-black/60" />
          <Dialog.Content className="fixed inset-y-0 left-0 z-50 flex w-[min(300px,85vw)] flex-col overflow-y-auto border-r border-border bg-sidebar px-4 py-5">
            <Dialog.Title className="sr-only">{t("nav.main")}</Dialog.Title>
            <Dialog.Description className="sr-only">{t("nav.main")}</Dialog.Description>
            <div className="mb-6 flex items-center justify-between px-2">
              <Logo />
              <Dialog.Close className="flex size-11 items-center justify-center rounded-lg text-muted hover:bg-card-hover hover:text-text" aria-label={t("nav.closeMenu")}>
                <X size={20} />
              </Dialog.Close>
            </div>
            <NavSections sections={navSections(incidents, updates)} mode="full" onNavigate={close} />
            <div className="mt-auto border-t border-divider pt-3">
              <UpdateNotice mode="full" />
              <AccountRow mode="full" onNavigate={close} />
            </div>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
      <Link to="/" aria-label="Mindon overview" className="flex items-center">
        <LogoMark size={28} />
      </Link>
      <button
        type="button"
        onClick={palette.open}
        className="ml-auto flex h-10 min-w-0 flex-1 items-center gap-2 rounded-lg border border-border bg-input px-3 text-[15px] text-muted"
        aria-label={t("nav.search")}
      >
        <Search size={16} aria-hidden /> <span className="truncate">{t("nav.search")}</span>
      </button>
    </header>
  );
}

/** The foot of the navigation: who is signed in (a menu with Sign out) and
 * a settings cog, side by side; stacked in the narrow icon rail. */
function AccountRow({ mode, onNavigate }: { mode: Mode; onNavigate?: () => void }) {
  const active = useRouterState({ select: (s) => s.location.pathname.startsWith("/settings") });
  return (
    <div className={clsx("flex gap-1", mode === "icons" ? "flex-col items-stretch" : mode === "rail" ? "flex-col items-stretch lg:flex-row lg:items-center" : "items-center")}>
      <UserMenu mode={mode} />
      <Link
        to="/settings"
        onClick={onNavigate}
        title={t("nav.settings")}
        aria-label={t("nav.settings")}
        aria-current={active ? "page" : undefined}
        className={clsx(
          "flex h-10 shrink-0 items-center justify-center rounded-lg text-muted hover:bg-card-hover hover:text-text",
          mode === "icons" ? "w-full" : mode === "rail" ? "w-full lg:w-10" : "w-10",
          active && "bg-[#18181b] text-text",
        )}
      >
        <Settings size={19} />
      </Link>
    </div>
  );
}

/** Who is signed in, with their settings and Sign out. */
function UserMenu({ mode }: { mode: Mode }) {
  const me = useMe();
  const qc = useQueryClient();
  const u = me.data?.user;
  if (!u) return null;
  const name = u.name || u.username;
  const initial = (name.trim()[0] ?? "?").toUpperCase();
  const iconOnly = mode === "icons";
  const signOut = async () => {
    await api("/api/auth/logout", { method: "POST" }).catch(() => {});
    qc.clear();
    location.href = "/";
  };
  const item = "flex cursor-pointer items-center gap-2.5 rounded-md px-3 py-2 text-[15px] outline-none data-[highlighted]:bg-[#1f1f24]";
  return (
    <DropdownMenu.Root>
      <DropdownMenu.Trigger
        className={clsx(
          "flex min-w-0 flex-1 items-center gap-3 rounded-lg px-2 py-2 text-left text-muted outline-none hover:bg-card-hover hover:text-text focus-visible:ring-2 focus-visible:ring-accent",
          iconOnly && "justify-center",
        )}
        aria-label={t("nav.accountMenu", { name, role: t(`users.roleName.${u.role}` as const) })}
        title={name}
      >
        <span
          className="flex size-8 shrink-0 items-center justify-center rounded-full bg-[#27272a] text-[14px] font-semibold text-text before:content-[attr(data-initial)]"
          data-initial={initial}
          aria-hidden
        />
        <span className={clsx("min-w-0 flex-1", iconOnly ? "sr-only" : mode === "rail" ? "hidden lg:block" : "")}>
          <span className="block truncate text-[15px] text-text">{name}</span>{" "}
          <span className="block truncate text-[13px]">{t(`users.roleName.${u.role}` as const)}</span>
        </span>

      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content side={mode === "full" ? "top" : "right"} align="end" sideOffset={8} className="z-50 min-w-56 rounded-lg border border-border bg-card p-1 shadow-xl">
          <DropdownMenu.Label className="px-3 pb-1 pt-2 text-[13px] text-muted">
            {t("nav.signedInAs")} <span className="text-text">{u.username}</span>
          </DropdownMenu.Label>
          <DropdownMenu.Separator className="my-1 h-px bg-divider" />
          <DropdownMenu.Item asChild className={item}>
            <Link to="/settings">
              <UserRound size={16} aria-hidden /> {t("nav.yourAccount")}
            </Link>
          </DropdownMenu.Item>
          <DropdownMenu.Item className={clsx(item, "text-bad")} onSelect={signOut}>
            <LogOut size={16} aria-hidden /> {t("nav.signOut")}
          </DropdownMenu.Item>
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}
