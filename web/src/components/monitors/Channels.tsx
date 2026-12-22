import { useQueryClient } from "@tanstack/react-query";
import { clsx } from "clsx";
import { Bell, Plus } from "lucide-react";
import { type ReactNode, useState } from "react";
import { api } from "../../lib/api";
import { dateTime, timeAgo } from "../../lib/format";
import { useNow } from "../../lib/hooks";
import { keys, useChannels, useNotifications } from "../../lib/queries";
import type { Channel, ChannelConfig, ChannelType } from "../../lib/types";
import { canManage, useMe } from "../auth";
import { Check, Field, headersToText, inputClass, textareaClass, textToHeaders } from "../form";
import { ServiceField } from "./ServiceField";
import { ConfirmDialog, Modal } from "../Modal";
import { Button, Card, CardHeader, EmptyState, Pill, Skeleton } from "../ui";

const MASKED = "••••••";

export const channelLabels: Record<ChannelType, string> = {
  discord: "Discord",
  slack: "Slack",
  telegram: "Telegram",
  ntfy: "ntfy",
  gotify: "Gotify",
  email: "Email (SMTP)",
  webhook: "Webhook",
  push: "Phones & browsers",
  shoutrrr: "More services",
};

const DEFAULT_TEMPLATE = `{
  "kind": {{json .Kind}},
  "title": {{json .Title}},
  "message": {{json .Body}},
  "monitor": {{json .Monitor}},
  "status": {{json .Status}},
  "link": {{json .Link}}
}`;

export function ChannelsCard() {
  const me = useMe();
  const admin = canManage(me.data);
  const channels = useChannels();
  const log = useNotifications();
  const now = useNow(10_000);
  const [editing, setEditing] = useState<Partial<Channel> | null>(null);
  const list = channels.data ?? [];
  return (
    <Card>
      <CardHeader
        title="Notifications"
        right={
          admin && (
            <Button size="sm" onClick={() => setEditing({ type: "discord", enabled: true, isDefault: list.length === 0, config: {} })}>
              <Plus size={15} /> Add channel
            </Button>
          )
        }
      />
      {!channels.data ? (
        <div className="space-y-2 px-6 pb-6">
          <Skeleton className="h-10" />
          <Skeleton className="h-10" />
        </div>
      ) : list.length === 0 ? (
        <EmptyState icon={<Bell size={26} />} title="No channels yet">
          Add Discord, Slack, Telegram, ntfy, Gotify, email, a webhook or push to your phone. Monitors send one message when they go down and one when they're back.
        </EmptyState>
      ) : (
        <ul className="px-6 pb-2">
          {list.map((c) => (
            <li key={c.id} className="flex items-center gap-3 border-t border-divider py-3 first:border-t-0">
              <Pill tone="neutral">{channelLabels[c.type]}</Pill>
              <span className={clsx("font-medium", !c.enabled && "text-muted line-through")}>{c.name}</span>
              {c.isDefault && <Pill tone="info">default</Pill>}
              {c.error && <span className="text-sm text-bad">{c.error}</span>}
              {admin && (
                <Button size="sm" variant="ghost" className="ml-auto" onClick={() => setEditing(c)}>
                  Edit
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {(log.data?.length ?? 0) > 0 && (
        <details className="border-t border-divider px-6 py-4">
          <summary className="cursor-pointer text-[15px] text-muted hover:text-text">Recently sent ({log.data!.length})</summary>
          <ul className="mt-3 space-y-2 text-[14px]">
            {log.data!.slice(0, 30).map((n) => (
              <li key={n.id} className="flex gap-3">
                <span className={clsx("w-16 shrink-0", n.ok ? "text-ok" : "text-bad")}>{n.ok ? n.kind : "failed"}</span>
                <span className="min-w-0 flex-1 truncate">
                  {n.title} <span className="text-muted">via {n.channel}</span>
                  {n.error && <span className="text-bad"> · {n.error}</span>}
                </span>
                <span className="shrink-0 text-muted" title={dateTime(n.ts)}>
                  {timeAgo(n.ts, now)}
                </span>
              </li>
            ))}
          </ul>
        </details>
      )}
      {editing && <ChannelDialog initial={editing} onClose={() => setEditing(null)} />}
    </Card>
  );
}

function ChannelDialog({ initial, onClose }: { initial: Partial<Channel>; onClose: () => void }) {
  const qc = useQueryClient();
  const [name, setName] = useState(initial.name ?? "");
  const [type, setType] = useState<ChannelType>(initial.type ?? "discord");
  const [cfg, setCfg] = useState<ChannelConfig>(initial.config ?? {});
  const [headers, setHeaders] = useState(typeof initial.config?.headers === "string" ? MASKED : headersToText(initial.config?.headers));
  const [enabled, setEnabled] = useState(initial.enabled ?? true);
  const [isDefault, setIsDefault] = useState(initial.isDefault ?? false);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [tested, setTested] = useState("");
  const [confirmDelete, setConfirmDelete] = useState(false);
  const set = (p: Partial<ChannelConfig>) => setCfg((c) => ({ ...c, ...p }));

  function body() {
    const config: Omit<ChannelConfig, "headers"> & { headers?: unknown } = { ...cfg };
    if (type === "webhook") config.headers = headers === MASKED ? MASKED : textToHeaders(headers);
    return { name: name.trim() || channelLabels[type], type, config, enabled, isDefault };
  }
  async function run(label: string, fn: () => Promise<void>) {
    setBusy(label);
    setError("");
    setTested("");
    try {
      await fn();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Something went wrong");
    } finally {
      setBusy("");
    }
  }
  const done = () => {
    qc.invalidateQueries({ queryKey: keys.channels });
    qc.invalidateQueries({ queryKey: keys.notifications });
  };

  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title={initial.id ? `Edit ${initial.name}` : "Add notification channel"} size="md">
      <form
        className="mt-5 space-y-5"
        onSubmit={(e) => {
          e.preventDefault();
          run("save", async () => {
            await api(initial.id ? `/api/channels/${initial.id}` : "/api/channels", { method: initial.id ? "PUT" : "POST", body: body() });
            done();
            onClose();
          });
        }}
      >
        {!initial.id && (
          <div role="radiogroup" aria-label="Channel type" className="flex flex-wrap gap-2">
            {(Object.keys(channelLabels) as ChannelType[]).map((t) => (
              <button
                key={t}
                type="button"
                role="radio"
                aria-checked={type === t}
                onClick={() => {
                  setType(t);
                  setCfg({});
                  setHeaders("");
                }}
                className={clsx("h-10 rounded-lg border px-3 text-[14px]", type === t ? "border-accent/60 bg-accent/15 text-link" : "border-border text-muted hover:text-text")}
              >
                {channelLabels[t]}
              </button>
            ))}
          </div>
        )}
        <Field label="Name">
          <input className={inputClass} value={name} onChange={(e) => setName(e.target.value)} placeholder={channelLabels[type]} maxLength={100} />
        </Field>
        <TypeFields type={type} cfg={cfg} set={set} headers={headers} setHeaders={setHeaders} />
        <div className="flex flex-wrap gap-6">
          <Check checked={enabled} onChange={setEnabled}>
            Enabled
          </Check>
          <Check checked={isDefault} onChange={setIsDefault}>
            Use for new monitors and log alerts
          </Check>
        </div>
        {error && (
          <p role="alert" className="text-sm text-bad">
            {error}
          </p>
        )}
        {tested && (
          <p role="status" className="text-sm text-ok">
            {tested}
          </p>
        )}
        <div className="flex flex-wrap items-center gap-3 border-t border-divider pt-5">
          {initial.id && (
            <Button type="button" variant="ghost" className="text-bad" onClick={() => setConfirmDelete(true)}>
              Delete
            </Button>
          )}
          <Button
            type="button"
            className="ml-auto"
            disabled={!!busy}
            onClick={() =>
              run("test", async () => {
                await api(initial.id ? `/api/channels/${initial.id}/test` : "/api/channels/test", { method: "POST", body: body() });
                setTested("Test sent. Check that it arrived.");
                qc.invalidateQueries({ queryKey: keys.notifications });
              })
            }
          >
            {busy === "test" ? "Sending…" : "Send test"}
          </Button>
          <Button type="submit" variant="primary" disabled={!!busy}>
            {busy === "save" ? "Saving…" : "Save"}
          </Button>
        </div>
      </form>
      <ConfirmDialog
        open={confirmDelete}
        onOpenChange={setConfirmDelete}
        title={`Delete ${initial.name}?`}
        description="Monitors using it stop sending there."
        confirm="Delete channel"
        busy={busy === "delete"}
        onConfirm={() =>
          run("delete", async () => {
            await api(`/api/channels/${initial.id}`, { method: "DELETE" });
            done();
            onClose();
          })
        }
      />
    </Modal>
  );
}

function Secret({ label, value, onChange, hint, placeholder }: { label: string; value?: string; onChange: (v: string) => void; hint?: ReactNode; placeholder?: string }) {
  return (
    <Field label={label} hint={hint ?? (value === MASKED ? "Saved and encrypted. Type to replace it." : "Stored encrypted.")}>
      <input
        className={clsx(inputClass, "font-mono text-[14px]")}
        type={value === MASKED ? "text" : "password"}
        autoComplete="off"
        value={value ?? ""}
        onFocus={(e) => value === MASKED && e.target.select()}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
      />
    </Field>
  );
}

function Text({ label, value, onChange, placeholder, hint, type = "text" }: { label: string; value?: string | number; onChange: (v: string) => void; placeholder?: string; hint?: ReactNode; type?: string }) {
  return (
    <Field label={label} hint={hint}>
      <input className={inputClass} type={type} value={value ?? ""} onChange={(e) => onChange(e.target.value)} placeholder={placeholder} />
    </Field>
  );
}

function TypeFields({
  type,
  cfg,
  set,
  headers,
  setHeaders,
}: {
  type: ChannelType;
  cfg: ChannelConfig;
  set: (p: Partial<ChannelConfig>) => void;
  headers: string;
  setHeaders: (v: string) => void;
}) {
  switch (type) {
    case "push":
      return <p className="text-[15px] text-muted">Sends to every phone and browser where someone turned on push, under “Push on this device”.</p>;
    case "shoutrrr":
      return <ServiceField value={cfg.url} onChange={(v) => set({ url: v })} />;
    case "discord":
      return (
        <>
          <Secret label="Webhook URL" value={cfg.webhookUrl} onChange={(v) => set({ webhookUrl: v })} placeholder="https://discord.com/api/webhooks/…" />
          <Text label="Bot name (optional)" value={cfg.username} onChange={(v) => set({ username: v })} placeholder="Mindon" />
        </>
      );
    case "slack":
      return <Secret label="Incoming webhook URL" value={cfg.webhookUrl} onChange={(v) => set({ webhookUrl: v })} placeholder="https://hooks.slack.com/services/…" />;
    case "telegram":
      return (
        <div className="grid gap-4 sm:grid-cols-2">
          <Secret label="Bot token" value={cfg.botToken} onChange={(v) => set({ botToken: v })} hint="From @BotFather" />
          <Text label="Chat ID" value={cfg.chatId} onChange={(v) => set({ chatId: v })} placeholder="-1001234567890" />
        </div>
      );
    case "ntfy":
      return (
        <div className="grid gap-4 sm:grid-cols-2">
          <Text label="Server" value={cfg.serverUrl} onChange={(v) => set({ serverUrl: v })} placeholder="https://ntfy.sh" />
          <Text label="Topic" value={cfg.topic} onChange={(v) => set({ topic: v })} placeholder="mindon-alerts" />
          <Secret label="Access token (optional)" value={cfg.token} onChange={(v) => set({ token: v })} />
        </div>
      );
    case "gotify":
      return (
        <div className="grid gap-4 sm:grid-cols-2">
          <Text label="Server" value={cfg.serverUrl} onChange={(v) => set({ serverUrl: v })} placeholder="https://gotify.example.com" />
          <Secret label="App token" value={cfg.token} onChange={(v) => set({ token: v })} />
        </div>
      );
    case "email":
      return (
        <div className="grid gap-4 sm:grid-cols-2">
          <Text label="SMTP host" value={cfg.host} onChange={(v) => set({ host: v })} placeholder="smtp.example.com" />
          <Text label="Port" type="number" value={cfg.port} onChange={(v) => set({ port: v ? Number(v) : undefined })} placeholder="587" />
          <Field label="Security">
            <select className={inputClass} value={cfg.security ?? "starttls"} onChange={(e) => set({ security: e.target.value })}>
              <option value="starttls">STARTTLS</option>
              <option value="tls">TLS</option>
              <option value="none">None</option>
            </select>
          </Field>
          <Text label="Username" value={cfg.username} onChange={(v) => set({ username: v })} />
          <Secret label="Password" value={cfg.password} onChange={(v) => set({ password: v })} />
          <Text label="From" value={cfg.from} onChange={(v) => set({ from: v })} placeholder="mindon@example.com" />
          <Text label="To" value={cfg.to} onChange={(v) => set({ to: v })} placeholder="you@example.com, team@example.com" hint="Separate several with commas" />
        </div>
      );
    case "webhook":
      return (
        <>
          <div className="grid gap-4 sm:grid-cols-[1fr_140px]">
            <Secret label="URL" value={cfg.url} onChange={(v) => set({ url: v })} placeholder="https://example.com/hook" />
            <Field label="Method">
              <select className={inputClass} value={cfg.method ?? "POST"} onChange={(e) => set({ method: e.target.value })}>
                <option>POST</option>
                <option>PUT</option>
                <option>PATCH</option>
              </select>
            </Field>
          </div>
          <Field label="Headers (optional)" hint={headers === MASKED ? "Saved and encrypted. Edit to replace." : "One per line, Name: value"}>
            <textarea className={textareaClass} rows={2} value={headers} onChange={(e) => setHeaders(e.target.value)} placeholder="Authorization: Bearer …" />
          </Field>
          <Field
            label="Body template (optional)"
            hint={
              <>
                Go template. Fields: .Kind (down, up, test, log_alert), .Title, .Body, .Monitor, .Target, .Status, .Link, .Time. <code>json</code> quotes a value.
              </>
            }
          >
            <textarea className={textareaClass} rows={7} value={cfg.bodyTemplate ?? ""} onChange={(e) => set({ bodyTemplate: e.target.value })} placeholder={DEFAULT_TEMPLATE} />
          </Field>
          <Text label="Content type (optional)" value={cfg.contentType} onChange={(v) => set({ contentType: v })} placeholder="application/json" />
        </>
      );
  }
}
