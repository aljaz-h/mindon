import { useQueryClient } from "@tanstack/react-query";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { type FormEvent, type ReactNode, useEffect, useState } from "react";
import { api } from "../lib/api";
import { bytes, dateTime, timeAgo } from "../lib/format";
import { useNow } from "../lib/hooks";
import { keys, useAudit, useLogAlerts, useLogSettings, useOverview } from "../lib/queries";
import type { LogAlert } from "../lib/types";
import { canEdit, canManage, useMe } from "./auth";
import { ConfirmDialog, Modal } from "./Modal";
import { Button, Card, CardHeader, EmptyState, Pill, Skeleton } from "./ui";

const inputClass =
  "h-11 rounded-lg border border-border bg-input px-3 text-[15px] outline-none placeholder:text-[#71717a] focus:border-accent disabled:text-muted";

function Field({ label, hint, children }: { label: string; hint?: ReactNode; children: ReactNode }) {
  return (
    <label className="flex flex-col gap-1.5">
      <span className="text-[15px]">{label}</span>
      {children}
      {hint && <span className="text-xs text-muted">{hint}</span>}
    </label>
  );
}

/** Retention and size cap for stored logs, plus what is on disk. */
export function LogStorageCard() {
  const me = useMe();
  const qc = useQueryClient();
  const s = useLogSettings();
  const [days, setDays] = useState("");
  const [cap, setCap] = useState("");
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const admin = canManage(me.data);

  useEffect(() => {
    if (s.data) {
      setDays(String(s.data.retentionDays));
      setCap(String(s.data.dailyCapMB));
    }
  }, [s.data]);

  async function save(e: FormEvent) {
    e.preventDefault();
    setMsg(null);
    try {
      const next = await api("/api/logs/settings", { method: "PUT", body: { retentionDays: Number(days), dailyCapMB: Number(cap) } });
      qc.setQueryData(keys.logSettings, next);
      setMsg({ ok: true, text: "Saved" });
    } catch (err) {
      setMsg({ ok: false, text: err instanceof Error ? err.message : "Could not save" });
    }
  }

  const list = s.data?.days ?? [];
  const total = list.reduce((a, d) => a + d.bytes, 0);
  return (
    <Card>
      <CardHeader
        title="Log storage"
        right={s.data && `${bytes(total)} on disk · following ${s.data.following} container${s.data.following === 1 ? "" : "s"}`}
      />
      <div className="px-6 pb-6">
        <p className="mb-4 text-sm text-muted">
          Turn storage on per server (its Settings card) or per container (its menu). Stored lines can be searched, downloaded and alerted on.
        </p>
        {s.isPending ? (
          <Skeleton className="h-11 w-full" />
        ) : (
          <form onSubmit={save} className="grid gap-4 sm:grid-cols-[1fr_1fr_auto] sm:items-start">
            <Field label="Keep logs for (days)" hint="Whole days are deleted when they get older.">
              <input type="number" min={1} max={365} required value={days} disabled={!admin} onChange={(e) => setDays(e.target.value)} className={inputClass} />
            </Field>
            <Field label="Daily size cap (MB)" hint="0 means no cap. Lines past the cap are dropped until midnight UTC.">
              <input type="number" min={0} max={1048576} required value={cap} disabled={!admin} onChange={(e) => setCap(e.target.value)} className={inputClass} />
            </Field>
            {admin && (
              <Button type="submit" variant="primary" className="sm:mt-[30px]">
                Save
              </Button>
            )}
          </form>
        )}
        {msg && (
          <p role="status" className={`mt-3 text-sm ${msg.ok ? "text-ok" : "text-bad"}`}>
            {msg.text}
          </p>
        )}
        {list.length > 0 && (
          <ul className="mt-5 flex flex-wrap gap-2 text-sm">
            {list.map((d) => (
              <li key={d.day} className="rounded-md border border-border px-2.5 py-1 font-mono text-muted" title={d.capped ? "Hit the daily cap" : undefined}>
                {d.day} · {bytes(d.bytes)}
                {d.capped && <span className="ml-1 text-warn">capped</span>}
              </li>
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}

const blank: Omit<LogAlert, "id" | "lastFiredAt" | "createdAt"> = {
  name: "",
  systemId: "",
  containerName: "",
  pattern: "",
  threshold: 5,
  windowSec: 300,
  cooldownSec: 1800,
  enabled: true,
};

/** Regex + count-in-window rules over followed container logs. */
export function LogAlertsCard() {
  const me = useMe();
  const qc = useQueryClient();
  const alerts = useLogAlerts();
  const overview = useOverview();
  const now = useNow(10000);
  const [editing, setEditing] = useState<Partial<LogAlert> | null>(null);
  const [removing, setRemoving] = useState<LogAlert | null>(null);
  const editor = canEdit(me.data);
  const systemName = (id: string) => overview.data?.systems.find((s) => s.id === id)?.name ?? "deleted server";
  const list = alerts.data ?? [];

  return (
    <Card>
      <CardHeader
        title="Log alerts"
        right={
          editor && (
            <Button size="sm" onClick={() => setEditing({ ...blank })}>
              <Plus size={15} /> New alert
            </Button>
          )
        }
      />
      {alerts.isPending ? (
        <div className="px-6 pb-6">
          <Skeleton className="h-12 w-full" />
        </div>
      ) : list.length === 0 ? (
        <EmptyState title="No log alerts yet">
          Fire an event when a pattern such as <code className="font-mono">OOM|panic</code> shows up a few times in a window. Notifications arrive with uptime monitoring.
        </EmptyState>
      ) : (
        <ul className="px-6 pb-4">
          {list.map((a) => (
            <li key={a.id} className="flex flex-wrap items-center gap-3 border-t border-divider py-3 first:border-t-0">
              <div className="min-w-0 flex-1">
                <p className="font-medium">
                  {a.name} {!a.enabled && <Pill tone="neutral">off</Pill>}
                </p>
                <p className="truncate text-sm text-muted">
                  <code className="font-mono text-text">/{a.pattern}/</code> ≥ {a.threshold}× in {Math.round(a.windowSec / 60) || 1} min on {a.containerName || "any container"} · {systemName(a.systemId)}
                  {a.lastFiredAt > 0 && ` · fired ${timeAgo(a.lastFiredAt, now)}`}
                </p>
              </div>
              {editor && (
                <div className="flex gap-2">
                  <Button size="sm" aria-label={`Edit ${a.name}`} onClick={() => setEditing(a)}>
                    <Pencil size={15} />
                  </Button>
                  <Button size="sm" aria-label={`Delete ${a.name}`} onClick={() => setRemoving(a)}>
                    <Trash2 size={15} />
                  </Button>
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
      {editing && (
        <AlertDialog
          initial={editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            qc.invalidateQueries({ queryKey: keys.logAlerts });
          }}
        />
      )}
      <ConfirmDialog
        open={!!removing}
        onOpenChange={(o) => !o && setRemoving(null)}
        title={`Delete “${removing?.name}”?`}
        description="The rule stops matching right away. Events it already fired stay in the feed."
        confirm="Delete alert"
        onConfirm={async () => {
          if (!removing) return;
          await api(`/api/log-alerts/${removing.id}`, { method: "DELETE" }).catch(() => {});
          setRemoving(null);
          qc.invalidateQueries({ queryKey: keys.logAlerts });
        }}
      />
    </Card>
  );
}

function AlertDialog({ initial, onClose, onSaved }: { initial: Partial<LogAlert>; onClose: () => void; onSaved: () => void }) {
  const overview = useOverview();
  const systems = overview.data?.systems ?? [];
  const [f, setF] = useState({ ...blank, ...initial, systemId: initial.systemId || systems[0]?.id || "" });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const set = <K extends keyof typeof f>(k: K, v: (typeof f)[K]) => setF((o) => ({ ...o, [k]: v }));

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError("");
    try {
      new RegExp(f.pattern);
    } catch {
      setError("That pattern is not a valid regular expression.");
      return;
    }
    setBusy(true);
    try {
      const body = {
        name: f.name,
        systemId: f.systemId,
        containerName: f.containerName,
        pattern: f.pattern,
        threshold: Number(f.threshold),
        windowSec: Number(f.windowSec),
        cooldownSec: Number(f.cooldownSec),
        enabled: f.enabled,
      };
      await api(initial.id ? `/api/log-alerts/${initial.id}` : "/api/log-alerts", { method: initial.id ? "PUT" : "POST", body });
      onSaved();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title={initial.id ? "Edit log alert" : "New log alert"} description="Matched against new lines from followed containers (Go regular expression syntax, case-sensitive unless you add (?i)).">
      <form onSubmit={submit} className="grid gap-4">
        <Field label="Name">
          <input autoFocus required maxLength={80} value={f.name} onChange={(e) => set("name", e.target.value)} placeholder="API out of memory" className={inputClass} />
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Server">
            <select required value={f.systemId} onChange={(e) => set("systemId", e.target.value)} className={inputClass}>
              {systems.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Container" hint="Leave empty for every container.">
            <input value={f.containerName} onChange={(e) => set("containerName", e.target.value)} placeholder="api" className={`${inputClass} font-mono`} />
          </Field>
        </div>
        <Field label="Pattern">
          <input required value={f.pattern} onChange={(e) => set("pattern", e.target.value)} placeholder="OOM|panic|killed" className={`${inputClass} font-mono`} />
        </Field>
        <div className="grid gap-4 sm:grid-cols-3">
          <Field label="At least (lines)">
            <input type="number" min={1} max={100000} required value={f.threshold} onChange={(e) => set("threshold", Number(e.target.value))} className={inputClass} />
          </Field>
          <Field label="Within (seconds)">
            <input type="number" min={10} max={86400} required value={f.windowSec} onChange={(e) => set("windowSec", Number(e.target.value))} className={inputClass} />
          </Field>
          <Field label="Quiet after firing (s)">
            <input type="number" min={0} max={604800} required value={f.cooldownSec} onChange={(e) => set("cooldownSec", Number(e.target.value))} className={inputClass} />
          </Field>
        </div>
        <label className="flex items-center gap-2 text-[15px]">
          <input type="checkbox" checked={f.enabled} onChange={(e) => set("enabled", e.target.checked)} className="size-4 accent-[#60a5fa]" /> Enabled
        </label>
        <div className="flex items-center justify-between gap-4">
          <p role="alert" className="text-sm text-bad">
            {error}
          </p>
          <div className="flex gap-2">
            <Button type="button" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" disabled={busy}>
              {busy ? "Saving…" : "Save alert"}
            </Button>
          </div>
        </div>
      </form>
    </Modal>
  );
}

/** Who did what: container actions, shells and settings changes. */
export function AuditCard() {
  const me = useMe();
  const admin = canManage(me.data);
  const audit = useAudit(admin);
  if (!admin) return null;
  const list = audit.data ?? [];
  return (
    <Card>
      <CardHeader title="Audit log" right="Last 100 entries" />
      {audit.isPending ? (
        <div className="px-6 pb-6">
          <Skeleton className="h-12 w-full" />
        </div>
      ) : list.length === 0 ? (
        <EmptyState title="Nothing audited yet">Container actions, shells and settings changes are recorded here.</EmptyState>
      ) : (
        <div className="overflow-x-auto px-2 pb-4">
          <table className="w-full text-left text-sm">
            <thead className="text-muted">
              <tr>
                <th className="px-4 py-2 font-normal">When</th>
                <th className="px-4 py-2 font-normal">Who</th>
                <th className="px-4 py-2 font-normal">Action</th>
                <th className="px-4 py-2 font-normal">Target</th>
                <th className="px-4 py-2 font-normal">Result</th>
              </tr>
            </thead>
            <tbody>
              {list.map((a) => (
                <tr key={a.id} className="border-t border-divider align-top">
                  <td className="whitespace-nowrap px-4 py-2 text-muted">{dateTime(a.ts)}</td>
                  <td className="px-4 py-2">{a.userEmail}</td>
                  <td className="px-4 py-2 font-mono">{a.action}</td>
                  <td className="px-4 py-2 font-mono">{a.target || "—"}</td>
                  <td className="px-4 py-2">
                    <span className={a.ok ? "text-ok" : "text-bad"}>{a.ok ? "ok" : "failed"}</span>
                    {a.detail && <span className="block text-muted">{a.detail}</span>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}
