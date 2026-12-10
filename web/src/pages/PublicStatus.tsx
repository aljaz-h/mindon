import { useQuery } from "@tanstack/react-query";
import { clsx } from "clsx";
import { CircleAlert, CircleCheck, Wrench } from "lucide-react";
import { useEffect, useState } from "react";
import { LogoMark } from "../components/Logo";
import { Pill } from "../components/ui";
import { api, ApiError } from "../lib/api";
import { dateTime } from "../lib/format";
import type { DayBar, PublicStatus } from "../lib/types";
import { incidentLabels, incidentTone } from "./StatusPages";

/** The slug a custom domain serves, from the meta tag the hub injects. */
export function customDomainSlug(): string | null {
  return document.querySelector('meta[name="mindon-status"]')?.getAttribute("content") || null;
}

const overallText = {
  operational: "All systems operational",
  degraded: "Some systems are having problems",
  outage: "Major outage",
  maintenance: "Scheduled maintenance in progress",
};

/** Public status page: no sign-in, no app chrome. slug null = by custom domain. */
export function PublicStatusPage({ slug }: { slug: string | null }) {
  const q = useQuery({
    queryKey: ["public-status", slug ?? ""],
    queryFn: () => api<PublicStatus>(slug ? `/api/public/status/${encodeURIComponent(slug)}` : "/api/public/status"),
    refetchInterval: 60_000,
  });
  const theme = q.data?.theme ?? "auto";
  useEffect(() => {
    if (q.data) document.title = q.data.title;
  }, [q.data]);
  // The body is dark by default; paint it in the page's theme too (overscroll).
  useEffect(() => {
    const cls = `status-${theme}`;
    document.body.classList.add(cls);
    return () => document.body.classList.remove(cls);
  }, [theme]);

  return (
    <div className={clsx("min-h-full bg-bg text-text", `status-${theme}`)}>
      <div className="mx-auto max-w-3xl px-5 py-10 sm:py-16">
        {q.error ? (
          <div className="py-24 text-center">
            <h1 className="text-2xl font-semibold">{q.error instanceof ApiError && q.error.status === 404 ? "Status page not found" : "Could not load the status page"}</h1>
            <p className="mt-2 text-muted">Check the address, or try again in a minute.</p>
          </div>
        ) : !q.data ? (
          <div className="space-y-4" aria-busy="true">
            <div className="h-10 w-1/2 animate-pulse rounded-lg bg-card" />
            <div className="h-20 animate-pulse rounded-xl bg-card" />
            <div className="h-64 animate-pulse rounded-xl bg-card" />
          </div>
        ) : (
          <Body s={q.data} />
        )}
        <footer className="mt-12 flex items-center justify-center gap-2 text-sm text-muted">
          <LogoMark size={16} /> Powered by Mindon
        </footer>
      </div>
    </div>
  );
}

function Body({ s }: { s: PublicStatus }) {
  const active = s.incidents.filter((i) => i.status !== "resolved");
  const past = s.incidents.filter((i) => i.status === "resolved");
  const tone = s.overall === "operational" ? "ok" : s.overall === "maintenance" ? "info" : s.overall === "degraded" ? "warn" : "bad";
  return (
    <>
      <header className="mb-8">
        <h1 className="text-3xl font-semibold tracking-tight">{s.title}</h1>
        {s.description && <p className="mt-2 whitespace-pre-wrap text-[16px] text-muted">{s.description}</p>}
      </header>
      <div
        role="status"
        className={clsx(
          "mb-8 flex items-center gap-3 rounded-xl border px-5 py-4 text-[17px] font-medium",
          tone === "ok" && "border-ok/40 bg-ok/10 text-ok",
          tone === "warn" && "border-warn/40 bg-warn/10 text-warn",
          tone === "bad" && "border-bad/40 bg-bad/10 text-bad",
          tone === "info" && "border-accent/40 bg-accent/10 text-link",
        )}
      >
        {tone === "ok" ? <CircleCheck size={22} /> : tone === "info" ? <Wrench size={22} /> : <CircleAlert size={22} />}
        {overallText[s.overall]}
      </div>

      {active.length > 0 && (
        <section aria-label="Current incidents" className="mb-8 space-y-3">
          {active.map((i) => (
            <Incident key={i.id} i={i} />
          ))}
        </section>
      )}

      <div className="space-y-6">
        {s.groups.map((g) => (
          <section key={g.name} className="rounded-xl border border-border bg-card">
            <h2 className="px-5 pb-1 pt-4 text-[13px] font-semibold uppercase tracking-wider text-muted">{g.name}</h2>
            <ul>
              {g.monitors.map((m) => (
                <li key={m.id} className="border-t border-divider px-5 py-4 first:border-t-0">
                  <div className="mb-2 flex items-center gap-3">
                    <span className="flex-1 font-medium">{m.name}</span>
                    <span className="text-sm text-muted tabular">{m.uptime90d == null ? "no data" : `${m.uptime90d >= 99.995 ? "100" : m.uptime90d.toFixed(2)}% uptime`}</span>
                    <span className={clsx("text-sm font-medium", m.status === "up" ? "text-ok" : m.status === "down" ? "text-bad" : m.status === "maintenance" ? "text-link" : "text-muted")}>
                      {m.status === "up" ? "Operational" : m.status === "down" ? "Down" : m.status === "maintenance" ? "Maintenance" : m.status === "paused" ? "Paused" : "Checking"}
                    </span>
                  </div>
                  <Bars bars={m.bars} name={m.name} />
                </li>
              ))}
            </ul>
          </section>
        ))}
      </div>

      {past.length > 0 && (
        <section className="mt-10">
          <h2 className="mb-3 text-lg font-semibold">Past incidents</h2>
          <div className="space-y-3">
            {past.map((i) => (
              <Incident key={i.id} i={i} />
            ))}
          </div>
        </section>
      )}
      <p className="mt-8 text-center text-sm text-muted">Updated {dateTime(s.updatedAt)}</p>
    </>
  );
}

function Incident({ i }: { i: PublicStatus["incidents"][number] }) {
  return (
    <article className="rounded-xl border border-border bg-card px-5 py-4">
      <div className="flex flex-wrap items-center gap-3">
        <Pill tone={incidentTone(i.status)}>{incidentLabels[i.status]}</Pill>
        <h3 className="font-semibold">{i.title}</h3>
      </div>
      {i.body && <p className="mt-2 whitespace-pre-wrap text-[15px]">{i.body}</p>}
      <p className="mt-2 text-sm text-muted">
        {dateTime(i.createdAt)}
        {i.resolvedAt ? ` · resolved ${dateTime(i.resolvedAt)}` : i.updatedAt > i.createdAt + 1000 ? ` · updated ${dateTime(i.updatedAt)}` : ""}
      </p>
    </article>
  );
}

function barClass(b: DayBar) {
  if (b.pct == null) return b.maint > 0 ? "bg-accent/60" : "bg-border";
  if (b.pct >= 99.5) return "bg-ok";
  if (b.pct >= 95) return "bg-warn";
  return "bg-bad";
}

/** 90 day bars; hover or focus one for its numbers. */
function Bars({ bars, name }: { bars: DayBar[]; name: string }) {
  const [sel, setSel] = useState<number | null>(null);
  const b = sel != null ? bars[sel] : null;
  return (
    <div>
      <div className="flex h-8 items-stretch gap-[2px]" role="list" aria-label={`${name}: daily uptime for the last ${bars.length} days`} onMouseLeave={() => setSel(null)}>
        {bars.map((d, i) => (
          <span
            key={d.day}
            role="listitem"
            tabIndex={0}
            aria-label={`${d.day}: ${d.pct == null ? "no data" : `${d.pct.toFixed(2)}% up`}`}
            onMouseEnter={() => setSel(i)}
            onFocus={() => setSel(i)}
            className={clsx("min-w-[2px] flex-1 rounded-[2px] outline-none focus-visible:ring-2 focus-visible:ring-accent", barClass(d), sel === i && "opacity-70")}
          />
        ))}
      </div>
      <div className="mt-1.5 flex justify-between text-xs text-muted">
        {b ? (
          <span className="tabular">
            {new Date(`${b.day}T00:00:00`).toLocaleDateString([], { month: "short", day: "numeric", year: "numeric" })} ·{" "}
            {b.pct == null ? "no data" : `${b.pct.toFixed(2)}% up`}
            {b.down > 0 && ` · ${b.down} failed checks`}
            {b.maint > 0 && " · maintenance"}
          </span>
        ) : (
          <>
            <span>{bars.length} days ago</span>
            <span>Today</span>
          </>
        )}
      </div>
    </div>
  );
}
