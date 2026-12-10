import { useQueryClient } from "@tanstack/react-query";
import { clsx } from "clsx";
import { Activity, Box, Clock, Globe, Lock, Network, Radio, Server } from "lucide-react";
import { type FormEvent, type ReactNode, useMemo, useState } from "react";
import { api } from "../../lib/api";
import { keys, useChannels, useContainers, useOverview } from "../../lib/queries";
import type { Monitor, MonitorConfig, MonitorType } from "../../lib/types";
import { Check, Field, headersToText, inputClass, textareaClass, textToHeaders } from "../form";
import { Modal } from "../Modal";
import { Button } from "../ui";
import { latencyText, typeLabels } from "./bits";

export type MonitorDraft = Partial<Monitor> & { type?: MonitorType };

const typeIcons: Record<MonitorType, ReactNode> = {
  http: <Globe size={18} />,
  tcp: <Network size={18} />,
  ping: <Radio size={18} />,
  dns: <Server size={18} />,
  ssl: <Lock size={18} />,
  domain: <Globe size={18} />,
  push: <Clock size={18} />,
  docker: <Box size={18} />,
};

const typeHints: Record<MonitorType, string> = {
  http: "Website or API: status code, keyword, JSON value",
  tcp: "Any port answers: databases, mail, game servers",
  ping: "Host answers ICMP echo",
  dns: "A name resolves (to the right answer)",
  ssl: "Certificate is valid and not expiring soon",
  domain: "Registration is not about to expire",
  push: "Your cron job or script calls Mindon",
  docker: "Container is running (and healthy)",
};

const intervals = [20, 30, 60, 120, 300, 600, 1800, 3600, 21600, 86400];

function defaultsFor(type: MonitorType): Pick<Monitor, "intervalSec" | "retries" | "retryIntervalSec" | "timeoutSec"> {
  switch (type) {
    case "ssl":
    case "domain":
      return { intervalSec: 21600, retries: 2, retryIntervalSec: 300, timeoutSec: 30 };
    case "push":
      return { intervalSec: 3600, retries: 1, retryIntervalSec: 60, timeoutSec: 10 };
    default:
      return { intervalSec: 60, retries: 3, retryIntervalSec: 20, timeoutSec: 10 };
  }
}

/** Create or edit a monitor, with a "Test" button that runs one check. */
export function MonitorDialog({ initial, onClose, onSaved }: { initial: MonitorDraft; onClose: () => void; onSaved: (m: Monitor) => void }) {
  const qc = useQueryClient();
  const overview = useOverview();
  const containers = useContainers();
  const channels = useChannels();
  const editing = !!initial.id;
  const [type, setType] = useState<MonitorType | null>(initial.type ?? null);
  const [name, setName] = useState(initial.name ?? "");
  const [cfg, setCfg] = useState<MonitorConfig>(initial.config ?? {});
  const [timing, setTiming] = useState(() => ({ ...defaultsFor(initial.type ?? "http"), ...pick(initial) }));
  const [group, setGroup] = useState(initial.group ?? "");
  const [tags, setTags] = useState((initial.tags ?? []).join(", "));
  const [systemId, setSystemId] = useState(initial.systemId ?? "");
  const [containerName, setContainerName] = useState(initial.containerName ?? "");
  const [chosen, setChosen] = useState<number[] | null>(initial.channels ?? null);
  const [headers, setHeaders] = useState(headersToText(initial.config?.headers));
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [test, setTest] = useState<{ ok: boolean; msg: string; latencyMs: number | null } | "running" | null>(null);

  const systems = (overview.data?.systems ?? []).filter((s) => s.status !== "pending");
  const serverContainers = useMemo(() => (containers.data ?? []).filter((c) => c.systemId === systemId), [containers.data, systemId]);
  // New monitors notify the default channels unless changed.
  const selected = chosen ?? (channels.data ?? []).filter((c) => c.isDefault && c.enabled).map((c) => c.id);
  const set = (patch: Partial<MonitorConfig>) => setCfg((c) => ({ ...c, ...patch }));

  function chooseType(t: MonitorType) {
    setType(t);
    if (!editing) setTiming((cur) => ({ ...cur, ...defaultsFor(t) }));
  }

  function body() {
    const config: MonitorConfig = { ...cfg, headers: type === "http" ? textToHeaders(headers) : undefined };
    return {
      name: name.trim() || autoName(type!, config),
      type,
      config,
      ...timing,
      retryIntervalSec: Math.min(timing.retryIntervalSec, timing.intervalSec),
      enabled: initial.enabled ?? true,
      group: group.trim(),
      tags: tags
        .split(",")
        .map((t) => t.trim())
        .filter(Boolean),
      systemId,
      containerName: systemId ? containerName : "",
      channels: selected,
    };
  }

  async function runTest() {
    setTest("running");
    try {
      const r = await api<{ ok: boolean; msg: string; latencyMs: number | null }>(editing ? `/api/monitors/${initial.id}/test` : "/api/monitors/test", {
        method: "POST",
        body: body(),
      });
      setTest(r);
    } catch (e) {
      setTest({ ok: false, msg: e instanceof Error ? e.message : "Test failed", latencyMs: null });
    }
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError("");
    setBusy(true);
    try {
      const saved = await api<Monitor>(editing ? `/api/monitors/${initial.id}` : "/api/monitors", { method: editing ? "PUT" : "POST", body: body() });
      qc.invalidateQueries({ queryKey: keys.monitors });
      qc.invalidateQueries({ queryKey: keys.monitor(saved.id) });
      qc.invalidateQueries({ queryKey: keys.suggestions });
      onSaved(saved);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    } finally {
      setBusy(false);
    }
  }

  if (!type) {
    return (
      <Modal open onOpenChange={(o) => !o && onClose()} title="New monitor" description="What should Mindon check?" size="md">
        <div className="mt-5 grid gap-3 sm:grid-cols-2">
          {(Object.keys(typeLabels) as MonitorType[]).map((t) => (
            <button
              key={t}
              type="button"
              onClick={() => chooseType(t)}
              className="flex items-start gap-3 rounded-lg border border-border bg-[#0f0f11] p-4 text-left hover:border-accent/60 hover:bg-card-hover focus-visible:border-accent"
            >
              <span className="mt-0.5 text-link">{typeIcons[t]}</span>
              <span>
                <span className="block font-medium">{typeLabels[t]}</span>
                <span className="block text-sm text-muted">{typeHints[t]}</span>
              </span>
            </button>
          ))}
        </div>
      </Modal>
    );
  }

  return (
    <Modal
      open
      onOpenChange={(o) => !o && onClose()}
      size="md"
      title={editing ? `Edit ${initial.name}` : `New ${typeLabels[type]} monitor`}
      description={!editing && <button type="button" className="text-link hover:underline" onClick={() => setType(null)}>Choose another type</button>}
    >
      <form onSubmit={submit} className="mt-5 grid gap-5">
        <TypeFields type={type} cfg={cfg} set={set} headers={headers} setHeaders={setHeaders} />

        {type === "docker" || type === "push" ? null : (
          <Field label="Name" hint="Leave empty to use the address.">
            <input value={name} onChange={(e) => setName(e.target.value)} maxLength={100} placeholder={autoName(type, cfg) || "My website"} className={inputClass} />
          </Field>
        )}
        {(type === "docker" || type === "push") && (
          <Field label="Name">
            <input required value={name} onChange={(e) => setName(e.target.value)} maxLength={100} placeholder={type === "push" ? "Nightly backup" : "Database container"} className={inputClass} />
          </Field>
        )}

        <fieldset className="grid gap-4 rounded-lg border border-border p-4">
          <legend className="px-1 text-sm text-muted">{type === "docker" ? "Container" : "Linked container (optional)"}</legend>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Server">
              <select value={systemId} onChange={(e) => (setSystemId(e.target.value), setContainerName(""))} required={type === "docker"} className={inputClass}>
                <option value="">{type === "docker" ? "Choose a server" : "None"}</option>
                {systems.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Container" hint={type === "docker" ? undefined : "Shown with the monitor and used to explain outages later."}>
              <select value={containerName} onChange={(e) => setContainerName(e.target.value)} disabled={!systemId} required={type === "docker"} className={inputClass}>
                <option value="">{systemId ? "Choose a container" : "Pick a server first"}</option>
                {serverContainers.map((c) => (
                  <option key={c.name} value={c.name}>
                    {c.name}
                  </option>
                ))}
                {containerName && !serverContainers.some((c) => c.name === containerName) && <option value={containerName}>{containerName}</option>}
              </select>
            </Field>
          </div>
          {type === "docker" && (
            <Check checked={!!cfg.requireHealthy} onChange={(v) => set({ requireHealthy: v })}>
              Down when its health check fails (not only when it stops)
            </Check>
          )}
        </fieldset>

        <fieldset className="grid gap-4 rounded-lg border border-border p-4">
          <legend className="px-1 text-sm text-muted">Checking</legend>
          <div className="grid gap-4 sm:grid-cols-4">
            <Field label={type === "push" ? "Expect a push every" : "Check every"}>
              <select value={timing.intervalSec} onChange={(e) => setTiming((t) => ({ ...t, intervalSec: Number(e.target.value) }))} className={inputClass}>
                {(intervals.includes(timing.intervalSec) ? intervals : [...intervals, timing.intervalSec].sort((a, b) => a - b)).map((s) => (
                  <option key={s} value={s}>
                    {humanInterval(s)}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Down after" hint="failed checks in a row">
              <input type="number" min={1} max={20} required value={timing.retries} onChange={(e) => setTiming((t) => ({ ...t, retries: Number(e.target.value) }))} className={inputClass} />
            </Field>
            <Field label="Retry every (s)" hint="while confirming">
              <input type="number" min={5} max={timing.intervalSec} required value={timing.retryIntervalSec} onChange={(e) => setTiming((t) => ({ ...t, retryIntervalSec: Number(e.target.value) }))} className={inputClass} />
            </Field>
            <Field label="Timeout (s)">
              <input type="number" min={1} max={120} required value={timing.timeoutSec} onChange={(e) => setTiming((t) => ({ ...t, timeoutSec: Number(e.target.value) }))} className={inputClass} />
            </Field>
          </div>
          <p className="text-xs text-muted">
            An outage is confirmed within about {humanInterval(timing.intervalSec + (timing.retries - 1) * Math.min(timing.retryIntervalSec, timing.intervalSec))}, and you get one
            message when it goes down and one when it's back.
          </p>
        </fieldset>

        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Group" hint="Monitors are listed by group.">
            <input value={group} onChange={(e) => setGroup(e.target.value)} maxLength={60} placeholder="Websites" className={inputClass} />
          </Field>
          <Field label="Tags" hint="Comma separated.">
            <input value={tags} onChange={(e) => setTags(e.target.value)} placeholder="prod, customer-facing" className={inputClass} />
          </Field>
        </div>

        <fieldset className="grid gap-2">
          <legend className="mb-1 text-[15px]">Notify</legend>
          {(channels.data ?? []).length === 0 ? (
            <p className="text-sm text-muted">No notification channels yet. Add Discord, Telegram, ntfy, email and more in Settings → Notifications.</p>
          ) : (
            <div className="flex flex-wrap gap-x-6 gap-y-2">
              {channels.data!.map((c) => (
                <Check key={c.id} checked={selected.includes(c.id)} onChange={(v) => setChosen(v ? [...selected, c.id] : selected.filter((x) => x !== c.id))}>
                  {c.name} <span className="text-muted">({c.type}{c.enabled ? "" : ", off"})</span>
                </Check>
              ))}
            </div>
          )}
        </fieldset>

        {test && (
          <div role="status" className={clsx("rounded-lg border px-4 py-3 text-sm", test === "running" ? "border-border text-muted" : test.ok ? "border-ok/30 bg-ok/10 text-ok" : "border-bad/30 bg-bad/10 text-bad")}>
            {test === "running" ? "Checking…" : `${test.ok ? "Up" : "Down"}: ${test.msg}${test.latencyMs != null ? ` · ${latencyText(test.latencyMs)}` : ""}`}
          </div>
        )}
        <div className="flex flex-wrap items-center justify-between gap-3">
          <p role="alert" className="text-sm text-bad">
            {error}
          </p>
          <div className="flex gap-2">
            {type !== "push" && (
              <Button type="button" onClick={runTest} disabled={test === "running"}>
                <Activity size={15} /> Test
              </Button>
            )}
            <Button type="button" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" disabled={busy}>
              {busy ? "Saving…" : editing ? "Save" : "Create monitor"}
            </Button>
          </div>
        </div>
      </form>
    </Modal>
  );
}

function pick(m: MonitorDraft) {
  const out: Partial<Pick<Monitor, "intervalSec" | "retries" | "retryIntervalSec" | "timeoutSec">> = {};
  if (m.intervalSec) out.intervalSec = m.intervalSec;
  if (m.retries) out.retries = m.retries;
  if (m.retryIntervalSec) out.retryIntervalSec = m.retryIntervalSec;
  if (m.timeoutSec) out.timeoutSec = m.timeoutSec;
  return out;
}

export function humanInterval(s: number) {
  if (s >= 86400 && s % 86400 === 0) return s === 86400 ? "day" : `${s / 86400} days`;
  if (s >= 3600 && s % 3600 === 0) return s === 3600 ? "hour" : `${s / 3600} hours`;
  if (s >= 60 && s % 60 === 0) return s === 60 ? "minute" : `${s / 60} minutes`;
  if (s >= 60) return `${Math.floor(s / 60)}m ${s % 60}s`;
  return `${s} seconds`;
}

function autoName(type: MonitorType, c: MonitorConfig): string {
  switch (type) {
    case "http":
      try {
        const u = new URL(c.url ?? "");
        return u.host + (u.pathname !== "/" ? u.pathname : "");
      } catch {
        return "";
      }
    case "tcp":
      return c.host && c.port ? `${c.host}:${c.port}` : "";
    case "dns":
      return c.host ? `${c.host} DNS` : "";
    case "ssl":
      return c.host ? `${c.host} certificate` : "";
    case "domain":
      return c.host ? `${c.host} domain` : "";
    default:
      return c.host ?? "";
  }
}

function TypeFields({
  type,
  cfg,
  set,
  headers,
  setHeaders,
}: {
  type: MonitorType;
  cfg: MonitorConfig;
  set: (p: Partial<MonitorConfig>) => void;
  headers: string;
  setHeaders: (s: string) => void;
}) {
  switch (type) {
    case "http":
      return (
        <>
          <Field label="URL">
            <input autoFocus required type="url" value={cfg.url ?? ""} onChange={(e) => set({ url: e.target.value })} placeholder="https://example.com/health" className={`${inputClass} font-mono`} />
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Must contain (optional)" hint="Down when this text is missing from the response.">
              <input value={cfg.keyword ?? ""} onChange={(e) => set({ keyword: e.target.value })} placeholder="Welcome" className={inputClass} />
            </Field>
            <Field label="Accepted status codes" hint="Ranges and codes, e.g. 200-299, 301.">
              <input value={cfg.acceptedCodes ?? ""} onChange={(e) => set({ acceptedCodes: e.target.value })} placeholder="200-399" className={`${inputClass} font-mono`} />
            </Field>
          </div>
          <details className="rounded-lg border border-border p-4 [&[open]>summary]:mb-4">
            <summary className="cursor-pointer text-[15px]">Request, authentication and JSON</summary>
            <div className="grid gap-4">
              <div className="grid gap-4 sm:grid-cols-[140px_1fr]">
                <Field label="Method">
                  <select value={cfg.method || "GET"} onChange={(e) => set({ method: e.target.value })} className={inputClass}>
                    {["GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"].map((m) => (
                      <option key={m}>{m}</option>
                    ))}
                  </select>
                </Field>
                <Field label="Authentication">
                  <select value={cfg.authType || "none"} onChange={(e) => set({ authType: e.target.value as MonitorConfig["authType"] })} className={inputClass}>
                    <option value="none">None</option>
                    <option value="basic">Basic (user and password)</option>
                    <option value="bearer">Bearer token</option>
                  </select>
                </Field>
              </div>
              {cfg.authType === "basic" && (
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field label="User">
                    <input value={cfg.authUser ?? ""} onChange={(e) => set({ authUser: e.target.value })} autoComplete="off" className={inputClass} />
                  </Field>
                  <Field label="Password">
                    <input type="password" value={cfg.authPass ?? ""} onChange={(e) => set({ authPass: e.target.value })} autoComplete="new-password" className={inputClass} />
                  </Field>
                </div>
              )}
              {cfg.authType === "bearer" && (
                <Field label="Token">
                  <input type="password" value={cfg.authToken ?? ""} onChange={(e) => set({ authToken: e.target.value })} autoComplete="off" className={inputClass} />
                </Field>
              )}
              <Field label="Headers" hint="One per line: Name: value">
                <textarea rows={2} value={headers} onChange={(e) => setHeaders(e.target.value)} placeholder="X-Api-Key: …" className={textareaClass} />
              </Field>
              {cfg.method && !["GET", "HEAD"].includes(cfg.method) && (
                <Field label="Body">
                  <textarea rows={3} value={cfg.body ?? ""} onChange={(e) => set({ body: e.target.value })} className={textareaClass} />
                </Field>
              )}
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="JSON path (optional)" hint="e.g. status or data.items[0].state">
                  <input value={cfg.jsonPath ?? ""} onChange={(e) => set({ jsonPath: e.target.value })} placeholder="status" className={`${inputClass} font-mono`} />
                </Field>
                <Field label="Expected value" hint="Empty: the path only has to exist.">
                  <input value={cfg.jsonExpected ?? ""} onChange={(e) => set({ jsonExpected: e.target.value })} placeholder="ok" className={`${inputClass} font-mono`} />
                </Field>
              </div>
              <div className="flex flex-wrap gap-x-6 gap-y-2">
                <Check checked={!!cfg.keywordInvert} onChange={(v) => set({ keywordInvert: v })}>
                  Down when the text <em>is</em> present
                </Check>
                <Check checked={!!cfg.ignoreTls} onChange={(v) => set({ ignoreTls: v })}>
                  Accept invalid certificates
                </Check>
                <Check checked={!!cfg.noRedirects} onChange={(v) => set({ noRedirects: v })}>
                  Don't follow redirects
                </Check>
              </div>
            </div>
          </details>
        </>
      );
    case "tcp":
      return (
        <div className="grid gap-4 sm:grid-cols-[1fr_140px]">
          <Field label="Host">
            <input autoFocus required value={cfg.host ?? ""} onChange={(e) => set({ host: e.target.value })} placeholder="db.internal or 10.0.0.5" className={`${inputClass} font-mono`} />
          </Field>
          <Field label="Port">
            <input required type="number" min={1} max={65535} value={cfg.port ?? ""} onChange={(e) => set({ port: Number(e.target.value) })} placeholder="5432" className={inputClass} />
          </Field>
        </div>
      );
    case "ping":
      return (
        <Field label="Host" hint="Host name or IP address.">
          <input autoFocus required value={cfg.host ?? ""} onChange={(e) => set({ host: e.target.value })} placeholder="192.168.1.1" className={`${inputClass} font-mono`} />
        </Field>
      );
    case "dns":
      return (
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Name">
            <input autoFocus required value={cfg.host ?? ""} onChange={(e) => set({ host: e.target.value })} placeholder="example.com" className={`${inputClass} font-mono`} />
          </Field>
          <Field label="Record type">
            <select value={cfg.recordType || "A"} onChange={(e) => set({ recordType: e.target.value })} className={inputClass}>
              {["A", "AAAA", "CNAME", "MX", "NS", "TXT"].map((t) => (
                <option key={t}>{t}</option>
              ))}
            </select>
          </Field>
          <Field label="Expected answer (optional)" hint="Down unless an answer contains this.">
            <input value={cfg.expected ?? ""} onChange={(e) => set({ expected: e.target.value })} placeholder="203.0.113.10" className={`${inputClass} font-mono`} />
          </Field>
          <Field label="Resolver (optional)" hint="IP of a DNS server; empty uses the hub's.">
            <input value={cfg.resolver ?? ""} onChange={(e) => set({ resolver: e.target.value })} placeholder="1.1.1.1" className={`${inputClass} font-mono`} />
          </Field>
        </div>
      );
    case "ssl":
      return (
        <div className="grid gap-4 sm:grid-cols-[1fr_110px_150px]">
          <Field label="Host">
            <input autoFocus required value={cfg.host ?? ""} onChange={(e) => set({ host: e.target.value })} placeholder="example.com" className={`${inputClass} font-mono`} />
          </Field>
          <Field label="Port">
            <input type="number" min={1} max={65535} value={cfg.port || 443} onChange={(e) => set({ port: Number(e.target.value) })} className={inputClass} />
          </Field>
          <Field label="Warn (days left)">
            <input type="number" min={1} max={365} value={cfg.expiryDays || 14} onChange={(e) => set({ expiryDays: Number(e.target.value) })} className={inputClass} />
          </Field>
        </div>
      );
    case "domain":
      return (
        <div className="grid gap-4 sm:grid-cols-[1fr_150px]">
          <Field label="Domain" hint="Looked up over RDAP at most twice a day; needs internet access.">
            <input autoFocus required value={cfg.host ?? ""} onChange={(e) => set({ host: e.target.value })} placeholder="example.com" className={`${inputClass} font-mono`} />
          </Field>
          <Field label="Warn (days left)">
            <input type="number" min={1} max={365} value={cfg.expiryDays || 14} onChange={(e) => set({ expiryDays: Number(e.target.value) })} className={inputClass} />
          </Field>
        </div>
      );
    case "push":
      return (
        <p className="rounded-lg border border-border bg-[#0f0f11] px-4 py-3 text-sm text-muted">
          After saving you get a URL. Have your job call it (<code className="font-mono text-text">curl -fsS URL</code>) each time it finishes; if no call arrives within the interval, the monitor goes down.
          Add <code className="font-mono text-text">?status=down&amp;msg=…</code> to report a failure.
        </p>
      );
    case "docker":
      return null;
  }
}
