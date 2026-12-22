import { bytes, timeAgo } from "../../lib/format";
import type { DiskHealth } from "../../lib/types";
import { Card, CardHeader, Pill } from "../ui";

const verdict = { ok: ["ok", "Healthy"], warn: ["warn", "Wearing out"], failing: ["bad", "Failing"], unknown: ["neutral", "Not readable"] } as const;

function age(hours: number) {
  const days = hours / 24;
  return days < 60 ? `${Math.round(days)} days` : days < 730 ? `${Math.round(days / 30.4)} months` : `${(days / 365.25).toFixed(1)} years`;
}

/** What each drive says about its own health (SMART). */
export function DiskHealthCard({ disks, now }: { disks: DiskHealth[]; now: number }) {
  return (
    <Card className="mt-8">
      <CardHeader title="Disk health" subtitle="What the drives report about themselves (SMART), read every 30 minutes" />
      <ul className="px-6 pb-3">
        {disks.map((d) => {
          const [tone, label] = verdict[d.status];
          const facts = [
            d.temp != null && `${Math.round(d.temp)}°C`,
            d.wear != null && `${Math.round(d.wear)}% of rated life used`,
            !!d.powerOnHours && `powered on for ${age(d.powerOnHours)}`,
            !!d.written && `${bytes(d.written)} written`,
          ].filter(Boolean);
          return (
            <li key={d.name} className="flex flex-col gap-1.5 border-t border-divider py-3.5 first:border-t-0 md:flex-row md:items-start md:gap-5">
              <div className="flex shrink-0 items-center gap-2 md:w-36">
                <Pill tone={tone}>{label}</Pill>
              </div>
              <div className="min-w-0 flex-1">
                <p className="font-medium">
                  {d.model || d.name}
                  {d.model && <span className="ml-2 font-mono text-[13px] font-normal text-muted">{d.name}</span>}
                </p>
                {d.reasons && d.reasons.length > 0 && <p className={d.status === "failing" ? "text-sm text-bad" : "text-sm text-warn"}>{d.reasons.join(" · ")}</p>}
                {d.error && <p className="text-sm text-muted">{d.error}</p>}
                {facts.length > 0 && <p className="text-sm text-muted">{facts.join(" · ")}</p>}
              </div>
              <p className="shrink-0 text-sm text-muted" title={d.serial ? `Serial ${d.serial}` : undefined}>
                {d.asleep ? `asleep${d.at ? `, read ${timeAgo(d.at, now)}` : ""}` : d.at ? `read ${timeAgo(d.at, now)}` : ""}
              </p>
            </li>
          );
        })}
      </ul>
    </Card>
  );
}
