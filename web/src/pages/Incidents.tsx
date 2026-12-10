import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { clsx } from "clsx";
import { BellOff, CheckCircle2, Pencil, Plus, Trash2 } from "lucide-react";
import { type FormEvent, useState } from "react";
import { canEdit, canManage, useMe } from "../components/auth";
import { Field, inputClass } from "../components/form";
import { clockDuration, IncidentStatusPill, incidentRef, rowTone } from "../components/incidents/bits";
import { RuleDialog, ruleCondition, ruleTarget } from "../components/incidents/RuleDialog";
import { ConfirmDialog, Switch } from "../components/Modal";
import { PageHeader } from "../components/PageHeader";
import { Button, Card, CardHeader, EmptyState, ErrorBox, Pill, Skeleton, StatusDot } from "../components/ui";
import { api } from "../lib/api";
import { dateTime, timeAgo } from "../lib/format";
import { useNow } from "../lib/hooks";
import { keys, useIncidents, useMonitors, useRules, useSilences, useSystems } from "../lib/queries";
import type { AlertRule, IncidentRow, QuietHours, Silence } from "../lib/types";

export type IncidentsTab = "incidents" | "rules" | "silences";

export function IncidentsPage({ tab }: { tab: IncidentsTab }) {
  const navigate = useNavigate();
  const tabs: { key: IncidentsTab; label: string }[] = [
    { key: "incidents", label: "Incidents" },
    { key: "rules", label: "Alert rules" },
    { key: "silences", label: "Silences & quiet hours" },
  ];
  return (
    <>
      <PageHeader title="Incidents" subtitle="Related alerts grouped into one timeline, with the likely cause." />
      <div role="tablist" aria-label="Incidents sections" className="mb-6 flex gap-1 border-b border-divider">
        {tabs.map((t) => (
          <button
            key={t.key}
            role="tab"
            type="button"
            aria-selected={tab === t.key}
            onClick={() => navigate({ to: "/incidents", search: t.key === "incidents" ? {} : { tab: t.key } })}
            className={clsx(
              "-mb-px border-b-2 px-4 py-2.5 text-[15px]",
              tab === t.key ? "border-accent font-medium text-text" : "border-transparent text-muted hover:text-text",
            )}
          >
            {t.label}
          </button>
        ))}
      </div>
      {tab === "incidents" && <IncidentList />}
      {tab === "rules" && <RulesTab />}
      {tab === "silences" && <SilencesTab />}
    </>
  );
}

function IncidentList() {
  const [filter, setFilter] = useState<"" | "open" | "resolved">("");
  const q = useIncidents(filter);
  const now = useNow(1000);
  if (q.error) return <ErrorBox error={q.error} />;
  const list = q.data;
  return (
    <>
      <div role="group" aria-label="Show" className="mb-4 flex gap-1.5">
        {(
          [
            ["", "All"],
            ["open", "Ongoing"],
            ["resolved", "Resolved"],
          ] as const
        ).map(([k, label]) => (
          <button
            key={k}
            type="button"
            aria-pressed={filter === k}
            onClick={() => setFilter(k)}
            className={clsx("h-10 rounded-lg border px-3 text-[14px]", filter === k ? "border-[#3f3f46] bg-[#27272a] font-medium text-text" : "border-border text-muted hover:text-text")}
          >
            {label}
          </button>
        ))}
      </div>
      <Card>
        {!list ? (
          <div className="space-y-3 p-5" aria-busy="true">
            {[0, 1, 2].map((i) => (
              <Skeleton key={i} className="h-14" />
            ))}
          </div>
        ) : list.length === 0 ? (
          <EmptyState icon={<CheckCircle2 size={28} />} title={filter === "resolved" ? "No resolved incidents yet" : "All quiet"}>
            When a monitor goes down or an alert rule fires, related alerts are grouped here into one incident with a timeline and the likely cause. Tune what fires under
            <Link to="/incidents" search={{ tab: "rules" }} className="text-link hover:underline">
              {" "}
              Alert rules
            </Link>
            .
          </EmptyState>
        ) : (
          <ul className="divide-y divide-divider">
            {list.map((r) => (
              <IncidentItem key={r.id} r={r} now={now} />
            ))}
          </ul>
        )}
      </Card>
    </>
  );
}

function IncidentItem({ r, now }: { r: IncidentRow; now: number }) {
  const end = r.resolvedAt || now;
  return (
    <li>
      <Link to="/incidents/$id" params={{ id: String(r.id) }} className="flex items-center gap-4 px-5 py-4 hover:bg-card-hover">
        <StatusDot level={rowTone(r)} pulse={r.status === "open"} />
        <div className="min-w-0 flex-1">
          <p className="flex flex-wrap items-center gap-2">
            <span className="font-mono text-[13px] text-muted">{incidentRef(r.id)}</span>
            <span className="truncate text-[16px] font-medium">{r.title}</span>
            <IncidentStatusPill inc={r} now={now} />
          </p>
          <p className="mt-0.5 truncate text-sm text-muted">
            {r.likelyCause ? <span className="text-warn">{r.likelyCause}</span> : r.linked || r.summary || "Collecting evidence…"}
          </p>
        </div>
        <div className="hidden shrink-0 text-right text-sm text-muted sm:block">
          <p className="tabular">{r.status === "resolved" ? `lasted ${clockDuration(end - r.startedAt)}` : `for ${clockDuration(end - r.startedAt)}`}</p>
          <p>
            {dateTime(r.startedAt)} · {r.alerts} alert{r.alerts === 1 ? "" : "s"}
          </p>
        </div>
      </Link>
    </li>
  );
}

function RulesTab() {
  const q = useRules();
  const me = useMe();
  const editor = canEdit(me.data);
  const qc = useQueryClient();
  const systems = useSystems();
  const monitors = useMonitors();
  const [editing, setEditing] = useState<Partial<AlertRule> | null>(null);
  const [deleting, setDeleting] = useState<AlertRule | null>(null);
  const [error, setError] = useState("");
  if (q.error) return <ErrorBox error={q.error} />;
  if (!q.data) return <Skeleton className="h-64" />;
  const { rules, metrics, firing } = q.data;
  const names = { systems: new Map((systems.data ?? []).map((s) => [s.id, s.name])), monitors: new Map((monitors.data ?? []).map((m) => [m.id, m.name])) };

  async function toggle(r: AlertRule, enabled: boolean) {
    setError("");
    try {
      await api(`/api/alert-rules/${r.id}`, { method: "PUT", body: { ...r, enabled } });
      qc.invalidateQueries({ queryKey: keys.rules });
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not save");
    }
  }
  async function remove() {
    if (!deleting) return;
    try {
      await api(`/api/alert-rules/${deleting.id}`, { method: "DELETE" });
      qc.invalidateQueries({ queryKey: keys.rules });
      setDeleting(null);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not delete");
    }
  }
  const scopes: { key: AlertRule["scope"]; title: string }[] = [
    { key: "system", title: "Servers" },
    { key: "container", title: "Containers" },
    { key: "monitor", title: "Monitors" },
  ];
  return (
    <>
      <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-3xl text-[15px] text-muted">
          A rule fires when its condition holds for the whole “for” time. Monitors going down always open an incident; these rules add what metrics and containers show.
        </p>
        {editor && (
          <Button variant="primary" onClick={() => setEditing({ scope: "system", metric: "cpu", operator: ">", threshold: 90, forSec: 300, severity: "warn", enabled: true })}>
            <Plus size={16} /> New rule
          </Button>
        )}
      </div>
      {error && (
        <p role="alert" className="mb-4 text-sm text-bad">
          {error}
        </p>
      )}
      <div className="space-y-6">
        {scopes.map((s) => {
          const list = rules.filter((r) => r.scope === s.key);
          return (
            <Card key={s.key}>
              <h2 className="px-5 pb-2 pt-4 text-[13px] font-semibold uppercase tracking-wider text-muted">{s.title}</h2>
              {list.length === 0 ? (
                <p className="px-5 pb-5 text-sm text-muted">No {s.title.toLowerCase()} rules.</p>
              ) : (
                <ul className="divide-y divide-divider">
                  {list.map((r) => {
                    const n = firing.filter((a) => a.ruleId === r.id).length;
                    return (
                      <li key={r.id} className="flex flex-wrap items-center gap-4 px-5 py-3.5">
                        <div className="min-w-0 flex-1">
                          <p className="flex flex-wrap items-center gap-2 font-medium">
                            {r.name}
                            <Pill tone={r.severity === "bad" ? "bad" : "warn"}>{r.severity === "bad" ? "critical" : "warning"}</Pill>
                            {n > 0 && <Pill tone="bad">{n} firing</Pill>}
                          </p>
                          <p className="text-sm text-muted">
                            {ruleCondition(r, metrics)} · {ruleTarget(r, names)}
                          </p>
                        </div>
                        {editor && (
                          <div className="flex items-center gap-2">
                            <Switch checked={r.enabled} onChange={(v) => toggle(r, v)} label={<span className="sr-only">Enable {r.name}</span>} />
                            <Button size="sm" aria-label={`Edit ${r.name}`} onClick={() => setEditing(r)}>
                              <Pencil size={14} />
                            </Button>
                            <Button size="sm" variant="ghost" aria-label={`Delete ${r.name}`} onClick={() => setDeleting(r)}>
                              <Trash2 size={14} />
                            </Button>
                          </div>
                        )}
                      </li>
                    );
                  })}
                </ul>
              )}
            </Card>
          );
        })}
      </div>
      {editing && <RuleDialog initial={editing} metrics={metrics} onClose={() => setEditing(null)} />}
      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => !o && setDeleting(null)}
        title="Delete rule?"
        description={`“${deleting?.name}” stops firing and its open alerts are resolved.`}
        confirm="Delete rule"
        onConfirm={remove}
      />
    </>
  );
}

const durations = [
  [30, "30 minutes"],
  [60, "1 hour"],
  [240, "4 hours"],
  [1440, "1 day"],
  [10080, "1 week"],
] as const;

function SilencesTab() {
  const q = useSilences();
  const me = useMe();
  const editor = canEdit(me.data);
  const qc = useQueryClient();
  const systems = useSystems();
  const monitors = useMonitors();
  const rules = useRules();
  const now = useNow(30_000);
  const [form, setForm] = useState({ target: "", containerName: "", minutes: 60, reason: "" });
  const [error, setError] = useState("");
  if (q.error) return <ErrorBox error={q.error} />;
  if (!q.data) return <Skeleton className="h-64" />;

  async function add(e: FormEvent) {
    e.preventDefault();
    setError("");
    const [kind, id] = form.target.split(":");
    const body: Record<string, unknown> = { minutes: form.minutes, reason: form.reason };
    if (kind === "system") Object.assign(body, { systemId: id, containerName: form.containerName });
    if (kind === "monitor") body.monitorId = Number(id);
    if (kind === "rule") body.ruleId = Number(id);
    try {
      await api("/api/silences", { method: "POST", body });
      qc.invalidateQueries({ queryKey: keys.silences });
      setForm({ ...form, reason: "", containerName: "" });
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    }
  }
  async function end(s: Silence) {
    await api(`/api/silences/${s.id}`, { method: "DELETE" });
    qc.invalidateQueries({ queryKey: keys.silences });
  }
  const describe = (s: Silence) => {
    const parts: string[] = [];
    if (s.systemId) parts.push(systems.data?.find((x) => x.id === s.systemId)?.name ?? s.systemId);
    if (s.containerName) parts.push(`container ${s.containerName}`);
    if (s.monitorId) parts.push(`monitor ${monitors.data?.find((m) => m.id === s.monitorId)?.name ?? s.monitorId}`);
    if (s.ruleId) parts.push(`rule ${rules.data?.rules.find((r) => r.id === s.ruleId)?.name ?? s.ruleId}`);
    return parts.join(" · ");
  };
  return (
    <div className="grid gap-6 xl:grid-cols-[1fr_420px]">
      <Card>
        <CardHeader title="Active silences" right="Silenced alerts still open incidents, they just don't notify" />
        {q.data.silences.length === 0 ? (
          <EmptyState icon={<BellOff size={26} />} title="Nothing silenced">
            Silence a server, container, monitor or rule before planned work. Monitors also have maintenance windows.
          </EmptyState>
        ) : (
          <ul className="divide-y divide-divider">
            {q.data.silences.map((s) => (
              <li key={s.id} className="flex items-center gap-4 px-5 py-3.5">
                <div className="min-w-0 flex-1">
                  <p className="font-medium">{describe(s)}</p>
                  <p className="text-sm text-muted">
                    until {dateTime(s.endsAt)} ({timeAgo(s.startsAt, now)} by {s.createdBy || "someone"}){s.reason && ` · ${s.reason}`}
                  </p>
                </div>
                {editor && (
                  <Button size="sm" onClick={() => end(s)}>
                    End now
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
        {editor && (
          <form onSubmit={add} className="grid gap-4 border-t border-divider p-5 sm:grid-cols-2">
            <Field label="Silence">
              <select className={inputClass} value={form.target} onChange={(e) => setForm({ ...form, target: e.target.value })} required>
                <option value="">Choose…</option>
                <optgroup label="Servers">
                  {(systems.data ?? []).map((s) => (
                    <option key={s.id} value={`system:${s.id}`}>
                      {s.name}
                    </option>
                  ))}
                </optgroup>
                <optgroup label="Monitors">
                  {(monitors.data ?? []).map((m) => (
                    <option key={m.id} value={`monitor:${m.id}`}>
                      {m.name}
                    </option>
                  ))}
                </optgroup>
                <optgroup label="Rules">
                  {(rules.data?.rules ?? []).map((r) => (
                    <option key={r.id} value={`rule:${r.id}`}>
                      {r.name}
                    </option>
                  ))}
                </optgroup>
              </select>
            </Field>
            {form.target.startsWith("system:") ? (
              <Field label="Only container (optional)">
                <input className={inputClass} value={form.containerName} onChange={(e) => setForm({ ...form, containerName: e.target.value })} placeholder="all containers" />
              </Field>
            ) : (
              <div />
            )}
            <Field label="For">
              <select className={inputClass} value={form.minutes} onChange={(e) => setForm({ ...form, minutes: Number(e.target.value) })}>
                {durations.map(([m, l]) => (
                  <option key={m} value={m}>
                    {l}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Reason">
              <input className={inputClass} value={form.reason} onChange={(e) => setForm({ ...form, reason: e.target.value })} placeholder="Upgrading the NAS" />
            </Field>
            {error && (
              <p role="alert" className="text-sm text-bad sm:col-span-2">
                {error}
              </p>
            )}
            <div className="sm:col-span-2">
              <Button type="submit" variant="primary">
                <BellOff size={16} /> Silence
              </Button>
            </div>
          </form>
        )}
      </Card>
      <QuietHoursCard initial={q.data.quietHours} />
    </div>
  );
}

function QuietHoursCard({ initial }: { initial: QuietHours }) {
  const me = useMe();
  const admin = canManage(me.data);
  const qc = useQueryClient();
  const [q, setQ] = useState<QuietHours>({ ...initial, tz: initial.tz || Intl.DateTimeFormat().resolvedOptions().timeZone });
  const [state, setState] = useState<"" | "saving" | "saved">("");
  const [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    setError("");
    setState("saving");
    try {
      await api("/api/settings/quiet-hours", { method: "PUT", body: q });
      qc.invalidateQueries({ queryKey: keys.silences });
      setState("saved");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
      setState("");
    }
  }
  return (
    <Card>
      <CardHeader title="Quiet hours" />
      <form onSubmit={save} className="space-y-4 px-5 pb-5">
        <Switch
          checked={q.enabled}
          disabled={!admin}
          onChange={(v) => setQ({ ...q, enabled: v })}
          label="Hold back warnings at night"
          hint="Critical alerts (server offline, monitor down, crashes) are always sent. Held warnings still show on the incident."
        />
        <div className="grid grid-cols-2 gap-3">
          <Field label="From">
            <input type="time" className={inputClass} value={q.from} disabled={!admin} onChange={(e) => setQ({ ...q, from: e.target.value })} />
          </Field>
          <Field label="To">
            <input type="time" className={inputClass} value={q.to} disabled={!admin} onChange={(e) => setQ({ ...q, to: e.target.value })} />
          </Field>
        </div>
        <Field label="Time zone">
          <input className={inputClass} value={q.tz} disabled={!admin} onChange={(e) => setQ({ ...q, tz: e.target.value })} placeholder="Europe/Ljubljana" />
        </Field>
        {error && (
          <p role="alert" className="text-sm text-bad">
            {error}
          </p>
        )}
        {admin ? (
          <Button type="submit" disabled={state === "saving"}>
            {state === "saving" ? "Saving…" : state === "saved" ? "Saved" : "Save quiet hours"}
          </Button>
        ) : (
          <p className="text-sm text-muted">Only admins can change quiet hours.</p>
        )}
      </form>
    </Card>
  );
}
