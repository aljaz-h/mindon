import { useQueryClient } from "@tanstack/react-query";
import { Download, Upload } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import { api, upload } from "../../lib/api";
import { bytes, dateTime } from "../../lib/format";
import { keys, useBackups } from "../../lib/queries";
import type { BackupRun, BackupSettings } from "../../lib/types";
import { Check, Field, inputClass } from "../form";
import { Modal, Switch } from "../Modal";
import { Button, Card, CardHeader, ErrorBox, Skeleton } from "../ui";

function errText(e: unknown) {
  return e instanceof Error ? e.message : t("auth.failed");
}

/** Waits for the hub to come back after a restart, then reloads. */
async function waitForHub() {
  await new Promise((r) => setTimeout(r, 1500));
  for (let i = 0; i < 60; i++) {
    try {
      const res = await fetch("/api/health", { cache: "no-store" });
      if (res.ok) break;
    } catch {
      /* still down */
    }
    await new Promise((r) => setTimeout(r, 1000));
  }
  location.href = "/";
}

export function RestoreDialog({ open, onOpenChange, restartAvailable }: { open: boolean; onOpenChange: (o: boolean) => void; restartAvailable: boolean }) {
  const [file, setFile] = useState<File | null>(null);
  const [staged, setStaged] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [restarting, setRestarting] = useState(false);
  return (
    <Modal open={open} onOpenChange={onOpenChange} title={t("backups.restoreTitle")} description={staged ? t("backups.restoreStaged") : t("backups.restoreBody")}>
      {staged ? (
        <div className="mt-6 flex justify-end gap-3">
          <Button variant="ghost" onClick={() => onOpenChange(false)}>
            {t("common.close")}
          </Button>
          {restartAvailable && (
            <Button
              variant="danger"
              disabled={restarting}
              onClick={async () => {
                setRestarting(true);
                try {
                  await api("/api/hub/restart", { method: "POST" });
                  await waitForHub();
                } catch (e) {
                  setError(errText(e));
                  setRestarting(false);
                }
              }}
            >
              {restarting ? t("backups.restarting") : t("backups.restartNow")}
            </Button>
          )}
        </div>
      ) : (
        <form
          className="mt-4 space-y-4"
          onSubmit={async (e) => {
            e.preventDefault();
            if (!file) return;
            setBusy(true);
            setError("");
            try {
              await upload("/api/backups/restore", file);
              setStaged(true);
            } catch (err) {
              setError(errText(err));
            } finally {
              setBusy(false);
            }
          }}
        >
          <Field label="Backup file">
            <input
              className="block w-full text-[15px] text-muted file:mr-4 file:rounded-lg file:border-0 file:bg-[#27272a] file:px-4 file:py-2 file:text-text"
              type="file"
              accept=".gz,.db,application/gzip"
              required
              onChange={(e) => setFile(e.target.files?.[0] ?? null)}
            />
          </Field>
          {error && (
            <p role="alert" className="text-sm text-bad">
              {error}
            </p>
          )}
          <div className="flex justify-end gap-3">
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
              {t("common.cancel")}
            </Button>
            <Button type="submit" variant="danger" disabled={busy || !file}>
              <Upload size={15} aria-hidden /> {t("backups.restore").replace("…", "")}
            </Button>
          </div>
        </form>
      )}
      {staged && error && (
        <p role="alert" className="mt-3 text-sm text-bad">
          {error}
        </p>
      )}
    </Modal>
  );
}

function RunRow({ r }: { r: BackupRun }) {
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-divider py-2.5 text-sm">
      <span className={r.ok ? "text-ok" : r.finishedAt ? "text-bad" : "text-warn"}>{r.ok ? "ok" : r.finishedAt ? "failed" : "running"}</span>
      <span className="font-mono">{r.name}</span>
      <span className="text-muted">{r.target === "s3" ? "S3" : "folder"}</span>
      {r.ok && <span className="text-muted">{bytes(r.size)}</span>}
      <span className="ml-auto text-muted">{dateTime(r.startedAt)}</span>
      {r.error && <span className="basis-full text-bad">{r.error}</span>}
    </li>
  );
}

export function BackupsCard() {
  const q = useBackups();
  const qc = useQueryClient();
  const [form, setForm] = useState<BackupSettings | null>(null);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [busy, setBusy] = useState<"" | "save" | "run">("");
  const [restore, setRestore] = useState(false);
  const loaded = useRef(false);
  useEffect(() => {
    if (q.data && !loaded.current) {
      loaded.current = true;
      setForm({ ...q.data.settings, s3: { ...q.data.settings.s3, secretKey: "" } });
    }
  }, [q.data]);

  if (q.error) return <ErrorBox error={q.error} />;
  if (!q.data || !form) {
    return (
      <Card>
        <CardHeader title={t("backups.title")} />
        <div className="px-6 pb-6">
          <Skeleton className="h-40 w-full" />
        </div>
      </Card>
    );
  }
  const data = q.data;
  const set = (patch: Partial<BackupSettings>) => setForm({ ...form, ...patch });
  const setS3 = (patch: Partial<BackupSettings["s3"]>) => setForm({ ...form, s3: { ...form.s3, ...patch } });

  return (
    <>
      <Card>
        <CardHeader
          title={t("backups.title")}
          right={
            <div className="flex flex-wrap gap-2">
              <a
                href="/api/backups/download"
                className="inline-flex h-9 items-center gap-2 rounded-lg border border-border px-3 text-sm font-medium hover:bg-card-hover focus-visible:outline-2 focus-visible:outline-accent"
              >
                <Download size={15} aria-hidden /> {t("backups.download")}
              </a>
              <Button size="sm" variant="secondary" onClick={() => setRestore(true)}>
                <Upload size={15} aria-hidden /> {t("backups.restore")}
              </Button>
            </div>
          }
        />
        <p className="max-w-3xl px-6 pb-6 text-[15px] text-muted">{t("backups.explain")}</p>
      </Card>
      <Card>
        <CardHeader title={t("backups.schedule")} />
        <form
          className="space-y-5 px-6 pb-6"
          onSubmit={async (e) => {
            e.preventDefault();
            setBusy("save");
            setMsg(null);
            try {
              const saved = await api<BackupSettings>("/api/backups/settings", { method: "PUT", body: form });
              setForm({ ...saved, s3: { ...saved.s3, secretKey: "" } });
              qc.invalidateQueries({ queryKey: keys.backups });
              setMsg({ ok: true, text: t("account.saved") });
            } catch (err) {
              setMsg({ ok: false, text: errText(err) });
            } finally {
              setBusy("");
            }
          }}
        >
          <Switch checked={form.enabled} onChange={(v) => set({ enabled: v })} label={t("backups.schedule")} />
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={`${t("backups.every")} (${t("backups.hours")})`}>
              <input className={inputClass} type="number" min={1} max={720} value={form.everyHours} onChange={(e) => set({ everyHours: Number(e.target.value) })} />
            </Field>
            <Field label={`${t("backups.keep")} (${t("backups.copies")})`}>
              <input className={inputClass} type="number" min={1} max={1000} value={form.keep} onChange={(e) => set({ keep: Number(e.target.value) })} />
            </Field>
            <Field label={t("backups.target")}>
              <select className={inputClass} value={form.target} onChange={(e) => set({ target: e.target.value as "folder" | "s3" })}>
                <option value="folder">{t("backups.folder")}</option>
                <option value="s3">{t("backups.s3")}</option>
              </select>
            </Field>
          </div>
          {form.target === "folder" ? (
            <Field label={t("backups.folder")} hint="Mount a host folder or network share here to keep copies off the data volume.">
              <input className={`${inputClass} font-mono`} value={form.folder} onChange={(e) => set({ folder: e.target.value })} />
            </Field>
          ) : (
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t("backups.endpoint")} hint="e.g. https://s3.eu-central-1.amazonaws.com">
                <input className={inputClass} required value={form.s3.endpoint} onChange={(e) => setS3({ endpoint: e.target.value })} />
              </Field>
              <Field label={t("backups.region")}>
                <input className={inputClass} value={form.s3.region} placeholder="us-east-1" onChange={(e) => setS3({ region: e.target.value })} />
              </Field>
              <Field label={t("backups.bucket")}>
                <input className={inputClass} required value={form.s3.bucket} onChange={(e) => setS3({ bucket: e.target.value })} />
              </Field>
              <Field label={t("backups.prefix")}>
                <input className={inputClass} value={form.s3.prefix} placeholder="mindon" onChange={(e) => setS3({ prefix: e.target.value })} />
              </Field>
              <Field label={t("backups.accessKey")}>
                <input className={inputClass} required autoComplete="off" value={form.s3.accessKey} onChange={(e) => setS3({ accessKey: e.target.value })} />
              </Field>
              <Field label={t("backups.secretKey")} hint={form.secretSet ? t("backups.secretSet") : undefined}>
                <input className={inputClass} type="password" autoComplete="off" required={!form.secretSet} value={form.s3.secretKey ?? ""} onChange={(e) => setS3({ secretKey: e.target.value })} />
              </Field>
              <Check checked={form.s3.pathStyle} onChange={(v) => setS3({ pathStyle: v })}>
                {t("backups.pathStyle")}
              </Check>
            </div>
          )}
          {msg && (
            <p className={msg.ok ? "text-sm text-ok" : "text-sm text-bad"} role={msg.ok ? "status" : "alert"}>
              {msg.text}
            </p>
          )}
          <div className="flex flex-wrap gap-3">
            <Button type="submit" variant="primary" disabled={busy !== ""}>
              {busy === "save" ? t("common.saving") : t("common.save")}
            </Button>
            <Button
              type="button"
              disabled={busy !== ""}
              onClick={async () => {
                setBusy("run");
                setMsg(null);
                try {
                  const run = await api<BackupRun>("/api/backups/run", { method: "POST" });
                  setMsg(run.ok ? { ok: true, text: `${run.name} · ${bytes(run.size)}` } : { ok: false, text: run.error });
                } catch (err) {
                  setMsg({ ok: false, text: errText(err) });
                } finally {
                  setBusy("");
                  qc.invalidateQueries({ queryKey: keys.backups });
                }
              }}
            >
              {busy === "run" ? t("backups.running") : t("backups.runNow")}
            </Button>
          </div>
        </form>
      </Card>
      <Card>
        <CardHeader title={t("backups.history")} />
        {data.runs.length === 0 ? (
          <p className="px-6 pb-6 text-[15px] text-muted">{t("backups.none")}</p>
        ) : (
          <ul className="px-6 pb-4">
            {data.runs.map((r) => (
              <RunRow key={r.id} r={r} />
            ))}
          </ul>
        )}
      </Card>
      <RestoreDialog open={restore} onOpenChange={setRestore} restartAvailable={data.restartAvailable} />
    </>
  );
}
