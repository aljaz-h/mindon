import { useQuery } from "@tanstack/react-query";
import { LayoutGrid } from "lucide-react";
import { useEffect } from "react";
import { TileIcon } from "../components/start/TileIcon";
import { EmptyState, ErrorBox, Skeleton, StatusDot } from "../components/ui";
import { t } from "../i18n";
import { api } from "../lib/api";
import { hostOf, layout } from "../lib/start";
import type { PublicStart } from "../lib/types";

/** True when the hub serves the start page on this host name. */
export function isStartDomain(): boolean {
  return !!document.querySelector('meta[name="mindon-start"]');
}

/** The read-only start page anyone can open, when made public. */
export function PublicStartPage() {
  const q = useQuery({ queryKey: ["publicStart"], queryFn: () => api<PublicStart>("/api/public/start"), refetchInterval: 30_000, retry: false });
  const title = q.data?.title || t("start.title");
  useEffect(() => {
    document.title = title;
  }, [title]);
  const sections = q.data ? layout(q.data.groups, q.data.tiles.map((x, i) => ({ ...x, position: i }))) : [];

  return (
    <main className="mx-auto max-w-[1400px] px-4 py-10 sm:px-8">
      <h1 className="mb-8 text-[32px] font-semibold tracking-tight">{title}</h1>
      {q.error ? (
        <ErrorBox error={q.error} />
      ) : !q.data ? (
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
          {Array.from({ length: 8 }, (_, i) => (
            <Skeleton key={i} className="h-20 rounded-[12px]" />
          ))}
        </div>
      ) : q.data.tiles.length === 0 ? (
        <EmptyState icon={<LayoutGrid size={28} />} title={t("start.publicEmpty")} />
      ) : (
        <div className="grid gap-8">
          {sections.map((s) =>
            s.tiles.length === 0 ? null : (
              <section key={s.group?.id ?? 0} aria-label={s.group?.name ?? t("start.ungrouped")}>
                {s.group && <h2 className="mb-3 text-[13px] font-semibold uppercase tracking-wider text-muted">{s.group.name}</h2>}
                <ul className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
                  {s.tiles.map((x) => (
                    <li key={x.url + x.name}>
                      <a
                        href={x.url}
                        rel="noreferrer"
                        className={
                          "flex h-full items-center gap-3 rounded-[12px] border bg-card p-4 hover:bg-card-hover focus-visible:outline-2 focus-visible:outline-accent " +
                          (x.status === "down" ? "border-bad/60" : "border-border")
                        }
                      >
                        <TileIcon icon={x.icon} name={x.name} />
                        <span className="min-w-0 flex-1">
                          <span className="flex items-center gap-2">
                            <span className="truncate font-medium">{x.name}</span>
                            {x.status && <StatusDot level={x.status === "up" ? "ok" : "bad"} />}
                            {x.status && <span className="sr-only">{x.status === "up" ? t("start.monitor.up") : t("start.monitor.down")}</span>}
                          </span>
                          <span className="block truncate text-sm text-muted">{x.description || hostOf(x.url)}</span>
                        </span>
                      </a>
                    </li>
                  ))}
                </ul>
              </section>
            ),
          )}
        </div>
      )}
    </main>
  );
}
