import { Plus, Search } from "lucide-react";
import type { ReactNode } from "react";
import { useAddServer } from "./AddServer";
import { canManage, useMe } from "./auth";
import { usePalette } from "./CommandPalette";
import { Button } from "./ui";

const isMac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);

export function PageHeader({
  title,
  subtitle,
  actions = true,
  breadcrumb,
  primary,
}: {
  title: ReactNode;
  subtitle?: ReactNode;
  actions?: boolean;
  breadcrumb?: ReactNode;
  /** Replaces the "Add server" button with page-specific actions. */
  primary?: ReactNode;
}) {
  const palette = usePalette();
  const addServer = useAddServer();
  const me = useMe();
  return (
    <header className="mb-8 flex flex-wrap items-start justify-between gap-4">
      <div className="min-w-0 flex-1 basis-64">
        {breadcrumb && <div className="mb-3 text-[15px] text-muted">{breadcrumb}</div>}
        <h1 className="text-[32px] font-semibold leading-tight tracking-tight">{title}</h1>
        {subtitle && <div className="mt-1 text-[16px] text-muted">{subtitle}</div>}
      </div>
      {actions && (
        <div className="ml-auto flex shrink-0 flex-wrap items-center gap-3 md:gap-4">
          <button
            type="button"
            onClick={palette.open}
            aria-label="Search anything"
            className="hidden h-12 w-[360px] max-w-[34vw] items-center md:flex gap-3 rounded-lg border border-border bg-card px-4 text-left text-[16px] text-[#71717a] hover:border-[#2a2a30]"
          >
            <Search size={18} className="text-muted" />
            <span className="flex-1 truncate">Search anything…</span>
            <kbd className="rounded border border-border px-1.5 py-0.5 font-mono text-xs text-muted">{isMac ? "⌘K" : "Ctrl K"}</kbd>
          </button>
          {primary}
          {!primary && canManage(me.data) && (
            <Button variant="primary" className="h-12 px-5 text-[16px]" onClick={addServer.open}>
              <Plus size={18} /> Add server
            </Button>
          )}
        </div>
      )}
    </header>
  );
}
