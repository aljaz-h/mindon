import { Link } from "@tanstack/react-router";
import { clsx } from "clsx";
import { Activity, Box, Globe, LayoutGrid, Server, Settings, Terminal, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { useOverview } from "../lib/queries";
import { Logo, LogoMark } from "./Logo";

interface NavItem {
  to: string;
  label: string;
  icon: ReactNode;
  soon?: boolean;
  badge?: number;
}

const items: NavItem[] = [
  { to: "/", label: "Overview", icon: <LayoutGrid size={19} /> },
  { to: "/servers", label: "Servers", icon: <Server size={19} /> },
  { to: "/containers", label: "Containers", icon: <Box size={19} /> },
  { to: "/logs", label: "Logs", icon: <Terminal size={19} /> },
  { to: "/monitors", label: "Monitors", icon: <Activity size={19} /> },
  { to: "/incidents", label: "Incidents", icon: <TriangleAlert size={19} /> },
  { to: "/status-pages", label: "Status pages", icon: <Globe size={19} /> },
];

const linkClass =
  "flex items-center gap-3 rounded-lg px-3 py-2.5 text-[16px] text-muted transition-colors hover:bg-card-hover hover:text-text data-[status=active]:bg-[#18181b] data-[status=active]:text-text data-[status=active]:font-medium";

function NavLink({ item, compact }: { item: NavItem; compact: boolean }) {
  return (
    <Link to={item.to} className={clsx(linkClass, "relative", compact && "justify-center")} activeOptions={{ exact: item.to === "/" }} title={item.label} aria-label={compact ? item.label : undefined}>
      {item.icon}
      <span className={clsx("flex-1", compact ? "sr-only" : "hidden lg:inline")}>{item.label}</span>
      {item.soon && !compact && <span className="hidden text-[11px] uppercase tracking-wide text-[#71717a] lg:inline">soon</span>}
      {!!item.badge && (
        <span
          aria-label={`${item.badge} ongoing`}
          className={clsx(
            "min-w-5 rounded-full bg-bad px-1.5 text-center text-[12px] font-semibold leading-5 text-bg",
            compact ? "absolute right-1 top-1" : "absolute right-1 top-1 lg:static",
          )}
        >
          {item.badge}
        </span>
      )}
    </Link>
  );
}

/** Main navigation. compact shows icons only (the log viewer needs the room). */
export function Sidebar({ compact = false }: { compact?: boolean }) {
  const overview = useOverview();
  const open = overview.data?.incidents?.length ?? 0;
  return (
    <aside className={clsx("sticky top-0 flex h-screen w-[72px] shrink-0 flex-col border-r border-border bg-sidebar px-3 py-6", !compact && "lg:w-[290px] lg:px-5")}>
      <Link to="/" className={clsx("mb-8", compact ? "flex justify-center" : "px-2 lg:px-3")} aria-label="Mindon overview">
        <span className={clsx("hidden", !compact && "lg:inline")}>
          <Logo />
        </span>
        <span className={clsx(!compact && "lg:hidden")}>
          <LogoMark size={30} />
        </span>
      </Link>
      <nav aria-label="Main" className="flex flex-col gap-1">
        {items.map((it) => (
          <NavLink key={it.to} item={it.to === "/incidents" ? { ...it, badge: open } : it} compact={compact} />
        ))}
      </nav>
      <div className="mt-auto">
        <NavLink item={{ to: "/settings", label: "Settings", icon: <Settings size={19} /> }} compact={compact} />
      </div>
    </aside>
  );
}
