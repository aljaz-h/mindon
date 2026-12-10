import { Link } from "@tanstack/react-router";
import { Activity, Box, Globe, LayoutGrid, Server, Settings, Terminal, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { Logo, LogoMark } from "./Logo";

interface NavItem {
  to: string;
  label: string;
  icon: ReactNode;
  soon?: boolean;
}

const items: NavItem[] = [
  { to: "/", label: "Overview", icon: <LayoutGrid size={19} /> },
  { to: "/servers", label: "Servers", icon: <Server size={19} /> },
  { to: "/containers", label: "Containers", icon: <Box size={19} /> },
  { to: "/logs", label: "Logs", icon: <Terminal size={19} />, soon: true },
  { to: "/monitors", label: "Monitors", icon: <Activity size={19} />, soon: true },
  { to: "/incidents", label: "Incidents", icon: <TriangleAlert size={19} />, soon: true },
  { to: "/status-pages", label: "Status pages", icon: <Globe size={19} />, soon: true },
];

const linkClass =
  "flex items-center gap-3 rounded-lg px-3 py-2.5 text-[16px] text-muted transition-colors hover:bg-card-hover hover:text-text data-[status=active]:bg-[#18181b] data-[status=active]:text-text data-[status=active]:font-medium";

function NavLink({ item }: { item: NavItem }) {
  return (
    <Link to={item.to} className={linkClass} activeOptions={{ exact: item.to === "/" }} title={item.label}>
      {item.icon}
      <span className="hidden flex-1 lg:inline">{item.label}</span>
      {item.soon && <span className="hidden text-[11px] uppercase tracking-wide text-[#71717a] lg:inline">soon</span>}
    </Link>
  );
}

export function Sidebar() {
  return (
    <aside className="sticky top-0 flex h-screen w-[72px] shrink-0 flex-col border-r border-border bg-sidebar px-3 py-6 lg:w-[290px] lg:px-5">
      <Link to="/" className="mb-8 px-2 lg:px-3" aria-label="Mindon overview">
        <span className="hidden lg:inline">
          <Logo />
        </span>
        <span className="lg:hidden">
          <LogoMark size={30} />
        </span>
      </Link>
      <nav aria-label="Main" className="flex flex-col gap-1">
        {items.map((it) => (
          <NavLink key={it.to} item={it} />
        ))}
      </nav>
      <div className="mt-auto">
        <NavLink item={{ to: "/settings", label: "Settings", icon: <Settings size={19} /> }} />
      </div>
    </aside>
  );
}
