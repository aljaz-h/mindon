import { useQueryClient } from "@tanstack/react-query";
import { KeyRound, Trash2 } from "lucide-react";
import { type FormEvent, useEffect, useState } from "react";
import { t } from "../../i18n";
import { api } from "../../lib/api";
import { keys, useChannels, useImageUpdateSettings, useRegistries } from "../../lib/queries";
import type { ImageUpdateSettings, Registry } from "../../lib/types";
import { Check, Field, inputClass } from "../form";
import { ConfirmDialog, Modal, Switch } from "../Modal";
import { Button, Card, CardHeader, EmptyState, ErrorBox, Skeleton } from "../ui";

/** Schedule and notifications for image update checks (admins). */
export function ImageUpdateSettingsCard() {
  const q = useImageUpdateSettings();
  const channels = useChannels();
  const qc = useQueryClient();
  const [form, setForm] = useState<ImageUpdateSettings | null>(null);
  const [state, setState] = useState<"idle" | "saving" | "saved">("idle");
  const [err, setErr] = useState("");
  useEffect(() => {
    if (q.data && !form) setForm(q.data);
  }, [q.data, form]);

  async function save(e: FormEvent) {
    e.preventDefault();
    if (!form) return;
    setState("saving");
    setErr("");
    try {
      const saved = await api<ImageUpdateSettings>("/api/image-updates/settings", { method: "PUT", body: form });
      qc.setQueryData(keys.imageUpdateSettings, saved);
      qc.invalidateQueries({ queryKey: keys.imageUpdates });
      setState("saved");
      setTimeout(() => setState("idle"), 2500);
    } catch (e) {
      setErr(e instanceof Error ? e.message : t("auth.failed"));
      setState("idle");
    }
  }

  const toggleChannel = (id: number, on: boolean) =>
    form && setForm({ ...form, channels: on ? [...form.channels, id] : form.channels.filter((c) => c !== id) });

  return (
    <Card>
      <CardHeader title={t("updates.settingsTitle")} />
      <p className="-mt-1 px-6 text-[15px] text-muted">{t("updates.settingsExplain")}</p>
      {!form ? (
        <Skeleton className="m-6 h-40" />
      ) : (
        <form onSubmit={save} className="grid gap-5 px-6 pb-6 pt-5">
          <Switch checked={form.enabled} onChange={(v) => setForm({ ...form, enabled: v })} label={t("updates.enabled")} />
          <Field label={t("updates.every")} className="max-w-[220px]">
            <span className="flex items-center gap-2">
              <input
                type="number"
                min={1}
                max={168}
                value={form.everyHours}
                onChange={(e) => setForm({ ...form, everyHours: Number(e.target.value) })}
                className={inputClass}
                disabled={!form.enabled}
              />
              <span className="text-muted">{t("updates.hours")}</span>
            </span>
          </Field>
          <Switch checked={form.notify} onChange={(v) => setForm({ ...form, notify: v })} label={t("updates.notify")} hint={t("updates.notifyHint")} />
          {form.notify && (channels.data?.length ?? 0) > 0 && (
            <fieldset className="grid gap-2">
              <legend className="mb-2 text-[15px]">{t("updates.channels")}</legend>
              <Check checked={form.channels.length === 0} onChange={(v) => v && setForm({ ...form, channels: [] })}>
                {t("updates.defaultChannels")}
              </Check>
              {channels.data?.map((c) => (
                <Check key={c.id} checked={form.channels.includes(c.id)} onChange={(v) => toggleChannel(c.id, v)}>
                  {c.name}
                </Check>
              ))}
            </fieldset>
          )}
          {err && <ErrorBox error={new Error(err)} />}
          <div className="flex items-center gap-3">
            <Button type="submit" variant="primary" disabled={state === "saving"}>
              {state === "saving" ? t("common.saving") : t("common.save")}
            </Button>
            {state === "saved" && (
              <span role="status" className="text-sm text-ok">
                {t("account.saved")}
              </span>
            )}
          </div>
        </form>
      )}
    </Card>
  );
}

/** Credentials for private registries (admins). */
export function RegistriesCard() {
  const q = useRegistries();
  const qc = useQueryClient();
  const [edit, setEdit] = useState<Registry | "new" | null>(null);
  const [remove, setRemove] = useState<Registry | null>(null);
  const [err, setErr] = useState("");

  async function doRemove() {
    if (!remove) return;
    try {
      await api(`/api/registries/${remove.id}`, { method: "DELETE" });
      qc.invalidateQueries({ queryKey: keys.registries });
      setRemove(null);
    } catch (e) {
      setErr(e instanceof Error ? e.message : t("auth.failed"));
    }
  }

  return (
    <Card>
      <CardHeader
        title={t("updates.registries")}
        right={
          <Button size="sm" onClick={() => setEdit("new")}>
            {t("updates.addRegistry")}
          </Button>
        }
      />
      <p className="-mt-1 px-6 pb-4 text-[15px] text-muted">{t("updates.registriesExplain")}</p>
      {!q.data ? (
        <Skeleton className="m-6 h-20" />
      ) : q.data.length === 0 ? (
        <EmptyState icon={<KeyRound size={24} />} title={t("updates.noRegistries")} />
      ) : (
        <ul className="divide-y divide-divider border-t border-divider">
          {q.data.map((r) => (
            <li key={r.id} className="flex items-center gap-4 px-6 py-3">
              <span className="font-mono text-[15px]">{r.host}</span>
              <span className="flex-1 text-sm text-muted">
                {[r.username, r.insecure && t("updates.insecure")].filter(Boolean).join(" · ")}
              </span>
              <Button size="sm" variant="ghost" onClick={() => setEdit(r)}>
                {t("common.edit")}
              </Button>
              <Button size="sm" variant="ghost" onClick={() => setRemove(r)} aria-label={t("updates.removeRegistry", { host: r.host })}>
                <Trash2 size={16} />
              </Button>
            </li>
          ))}
        </ul>
      )}
      {edit && <RegistryDialog reg={edit === "new" ? null : edit} onClose={() => setEdit(null)} />}
      <ConfirmDialog
        open={!!remove}
        onOpenChange={(o) => !o && setRemove(null)}
        title={t("updates.removeRegistry", { host: remove?.host ?? "" })}
        description={t("updates.registriesExplain")}
        confirm={t("common.delete")}
        error={err}
        onConfirm={doRemove}
      />
    </Card>
  );
}

function RegistryDialog({ reg, onClose }: { reg: Registry | null; onClose: () => void }) {
  const qc = useQueryClient();
  const [host, setHost] = useState(reg?.host ?? "");
  const [username, setUsername] = useState(reg?.username ?? "");
  const [password, setPassword] = useState("");
  const [insecure, setInsecure] = useState(reg?.insecure ?? false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");

  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setErr("");
    try {
      await api(reg ? `/api/registries/${reg.id}` : "/api/registries", { method: reg ? "PUT" : "POST", body: { host, username, password, insecure } });
      qc.invalidateQueries({ queryKey: keys.registries });
      onClose();
    } catch (e) {
      setErr(e instanceof Error ? e.message : t("auth.failed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title={reg ? reg.host : t("updates.addRegistry")}>
      <form onSubmit={save} className="mt-5 grid gap-4">
        <Field label={t("updates.registryHost")} hint={t("updates.registryHostHint")}>
          <input className={inputClass} value={host} onChange={(e) => setHost(e.target.value)} required autoFocus={!reg} />
        </Field>
        <Field label={t("updates.username")}>
          <input className={inputClass} value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="off" />
        </Field>
        <Field label={t("updates.password")} hint={reg?.hasSecret ? t("updates.passwordKeep") : undefined}>
          <input className={inputClass} type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" />
        </Field>
        <Check checked={insecure} onChange={setInsecure}>
          {t("updates.insecure")}
        </Check>
        {err && <ErrorBox error={new Error(err)} />}
        <div className="mt-2 flex justify-end gap-3">
          <Button variant="ghost" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" variant="primary" disabled={busy}>
            {busy ? t("common.saving") : t("common.save")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
