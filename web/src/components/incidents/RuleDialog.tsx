import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { api } from "../../lib/api";
import { keys, useChannels, useContainers, useMonitors, useSystems } from "../../lib/queries";
import type { AlertRule, RuleMetric } from "../../lib/types";
import { Check, Field, inputClass } from "../form";
import { Modal } from "../Modal";
import { Button } from "../ui";

function forText(sec: number) {
  if (!sec) return "";
  if (sec % 3600 === 0) return ` for ${sec / 3600}h`;
  if (sec % 60 === 0) return ` for ${sec / 60}m`;
  return ` for ${sec}s`;
}

/** "Memory > 90% for 5m". */
export function ruleCondition(r: Pick<AlertRule, "scope" | "metric" | "operator" | "threshold" | "forSec">, metrics: RuleMetric[]) {
  const m = metrics.find((x) => x.scope === r.scope && x.name === r.metric);
  if (!m) return r.metric;
  if (m.binary) return m.label + forText(r.forSec);
  return `${m.label} ${r.operator} ${r.threshold}${m.unit === "%" ? "%" : ` ${m.unit}`}${forText(r.forSec)}`;
}

/** "all servers", "nas-01", "container api on all servers". */
export function ruleTarget(
  r: Pick<AlertRule, "scope" | "systemId" | "containerName" | "monitorId">,
  names: { systems: Map<string, string>; monitors: Map<number, string> },
) {
  const sys = r.systemId ? (names.systems.get(r.systemId) ?? r.systemId) : "";
  switch (r.scope) {
    case "system":
      return sys || "all servers";
    case "container":
      return `${r.containerName ? `container ${r.containerName}` : "all containers"} on ${sys || "all servers"}`;
    default:
      return r.monitorId ? (names.monitors.get(r.monitorId) ?? `monitor ${r.monitorId}`) : "all monitors";
  }
}

const forOptions = [
  [0, "immediately"],
  [30, "30 seconds"],
  [60, "1 minute"],
  [120, "2 minutes"],
  [300, "5 minutes"],
  [600, "10 minutes"],
  [1800, "30 minutes"],
  [3600, "1 hour"],
] as const;

export function RuleDialog({ initial, metrics, onClose }: { initial: Partial<AlertRule>; metrics: RuleMetric[]; onClose: () => void }) {
  const qc = useQueryClient();
  const systems = useSystems();
  const containers = useContainers();
  const monitors = useMonitors();
  const channels = useChannels();
  const [r, setR] = useState<Partial<AlertRule>>({ channels: [], systemId: "", containerName: "", monitorId: 0, name: "", ...initial });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const metric = metrics.find((m) => m.scope === r.scope && m.name === r.metric);
  const scopeMetrics = metrics.filter((m) => m.scope === r.scope);
  const containerNames = [...new Set((containers.data ?? []).filter((c) => !r.systemId || c.systemId === r.systemId).map((c) => c.name))].sort();
  const set = (patch: Partial<AlertRule>) => setR((x) => ({ ...x, ...patch }));

  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const body = { ...r, threshold: Number(r.threshold ?? 0), forSec: Number(r.forSec ?? 0) };
      delete (body as Partial<AlertRule>).id;
      delete (body as Partial<AlertRule>).createdAt;
      delete (body as Partial<AlertRule>).builtin;
      await api(r.id ? `/api/alert-rules/${r.id}` : "/api/alert-rules", { method: r.id ? "PUT" : "POST", body });
      qc.invalidateQueries({ queryKey: keys.rules });
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title={r.id ? "Edit rule" : "New alert rule"} size="md">
      <form onSubmit={save} className="mt-5 grid gap-4 sm:grid-cols-2">
        <Field label="Watch">
          <select
            className={inputClass}
            value={r.scope}
            disabled={!!r.id}
            onChange={(e) => {
              const scope = e.target.value as AlertRule["scope"];
              set({ scope, metric: metrics.find((m) => m.scope === scope)?.name ?? "" });
            }}
          >
            <option value="system">Servers</option>
            <option value="container">Containers</option>
            <option value="monitor">Monitors</option>
          </select>
        </Field>
        <Field label="Metric">
          <select className={inputClass} value={r.metric} onChange={(e) => set({ metric: e.target.value })}>
            {scopeMetrics.map((m) => (
              <option key={m.name} value={m.name}>
                {m.label}
              </option>
            ))}
          </select>
        </Field>
        {r.scope !== "monitor" && (
          <Field label="Server">
            <select className={inputClass} value={r.systemId} onChange={(e) => set({ systemId: e.target.value })}>
              <option value="">All servers</option>
              {(systems.data ?? []).map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {r.scope === "container" && (
          <Field label="Container" hint="Leave empty for every container">
            <input className={inputClass} list="rule-containers" value={r.containerName} onChange={(e) => set({ containerName: e.target.value })} placeholder="all containers" />
            <datalist id="rule-containers">
              {containerNames.map((n) => (
                <option key={n} value={n} />
              ))}
            </datalist>
          </Field>
        )}
        {r.scope === "monitor" && (
          <Field label="Monitor">
            <select className={inputClass} value={r.monitorId} onChange={(e) => set({ monitorId: Number(e.target.value) })}>
              <option value={0}>All monitors</option>
              {(monitors.data ?? []).map((m) => (
                <option key={m.id} value={m.id}>
                  {m.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {metric && !metric.binary && (
          <div className="grid grid-cols-[110px_1fr] gap-3 sm:col-span-2">
            <Field label="When">
              <select className={inputClass} value={r.operator} onChange={(e) => set({ operator: e.target.value as AlertRule["operator"] })}>
                <option value=">">above</option>
                <option value="<">below</option>
              </select>
            </Field>
            <Field label={`Threshold${metric.unit ? ` (${metric.unit})` : ""}`}>
              <input type="number" step="any" className={inputClass} value={r.threshold ?? 0} onChange={(e) => set({ threshold: Number(e.target.value) })} required />
            </Field>
          </div>
        )}
        <Field label="For" hint="The condition must hold this long before the rule fires">
          <select className={inputClass} value={r.forSec} onChange={(e) => set({ forSec: Number(e.target.value) })}>
            {forOptions.map(([s, l]) => (
              <option key={s} value={s}>
                {l}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Severity" hint="Warnings are held back during quiet hours">
          <select className={inputClass} value={r.severity} onChange={(e) => set({ severity: e.target.value as AlertRule["severity"] })}>
            <option value="warn">Warning</option>
            <option value="bad">Critical</option>
          </select>
        </Field>
        <Field label="Name" className="sm:col-span-2">
          <input className={inputClass} value={r.name} onChange={(e) => set({ name: e.target.value })} placeholder={metric?.label} maxLength={120} />
        </Field>
        <fieldset className="sm:col-span-2">
          <legend className="mb-2 text-[15px]">Notify</legend>
          {(channels.data ?? []).length === 0 ? (
            <p className="text-sm text-muted">No notification channels yet: add one under Monitors → Channels.</p>
          ) : (
            <div className="flex flex-wrap gap-4">
              {(channels.data ?? []).map((c) => (
                <Check
                  key={c.id}
                  checked={(r.channels ?? []).includes(c.id)}
                  onChange={(v) => set({ channels: v ? [...(r.channels ?? []), c.id] : (r.channels ?? []).filter((x) => x !== c.id) })}
                >
                  {c.name}
                </Check>
              ))}
            </div>
          )}
          <p className="mt-1.5 text-xs text-muted">None ticked: the default channels.</p>
        </fieldset>
        <div className="sm:col-span-2">
          <Check checked={!!r.enabled} onChange={(v) => set({ enabled: v })}>
            Enabled
          </Check>
        </div>
        {error && (
          <p role="alert" className="text-sm text-bad sm:col-span-2">
            {error}
          </p>
        )}
        <div className="flex justify-end gap-3 sm:col-span-2">
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" disabled={busy}>
            {busy ? "Saving…" : "Save rule"}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
