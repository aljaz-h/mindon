import { useQueryClient } from "@tanstack/react-query";
import { Check as CheckIcon, Copy, Download, KeyRound, ShieldCheck } from "lucide-react";
import { useState } from "react";
import { t } from "../../i18n";
import { api } from "../../lib/api";
import { timeAgo, dateTime } from "../../lib/format";
import { keys, useApiKeys, useTwoFactor } from "../../lib/queries";
import type { ApiKey, Me, Role } from "../../lib/types";
import { canManage, useMe } from "../auth";
import { Field, inputClass } from "../form";
import { ConfirmDialog, Modal } from "../Modal";
import { Button, Card, CardHeader, EmptyState, Pill, Skeleton } from "../ui";

function errText(e: unknown) {
  return e instanceof Error ? e.message : t("auth.failed");
}

/** Copies text and briefly says so. */
export function CopyButton({ text, label = t("twofa.copy") }: { text: string; label?: string }) {
  const [done, setDone] = useState(false);
  return (
    <Button
      size="sm"
      variant="secondary"
      onClick={async () => {
        await navigator.clipboard?.writeText(text).catch(() => {});
        setDone(true);
        setTimeout(() => setDone(false), 1500);
      }}
    >
      {done ? <CheckIcon size={15} aria-hidden /> : <Copy size={15} aria-hidden />} {done ? t("twofa.copied") : label}
    </Button>
  );
}

export function AccountCard() {
  const me = useMe();
  const qc = useQueryClient();
  const u = me.data?.user;
  const [profile, setProfile] = useState({ username: u?.username ?? "", email: u?.email ?? "", name: u?.name ?? "" });
  const [saved, setSaved] = useState<{ ok: boolean; text: string } | null>(null);
  const [pw, setPw] = useState({ current: "", new: "" });
  const [pwMsg, setPwMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [busy, setBusy] = useState(false);
  if (!u) return null;
  const hasPassword = u.hasPassword;
  return (
    <Card>
      <CardHeader
        title={t("account.title")}
        subtitle={t(`account.role.${u.role}` as const) + (u.sso ? ` · ${t("account.sso")}` : "")}
        right={
          <Button
            size="sm"
            onClick={async () => {
              await api("/api/auth/logout", { method: "POST" }).catch(() => {});
              qc.clear();
              location.href = "/";
            }}
          >
            {t("account.signOut")}
          </Button>
        }
      />
      <div className="grid gap-x-10 gap-y-8 px-6 pb-6 md:grid-cols-2">
        <form
          className="flex flex-col gap-4"
          onSubmit={async (e) => {
            e.preventDefault();
            setSaved(null);
            try {
              const body = u.sso ? { username: profile.username, name: profile.name } : profile;
              await api("/api/account", { method: "PUT", body });
              qc.setQueryData<Me | null>(keys.me, (old) => (old ? { ...old, user: { ...old.user, ...body } } : old));
              setSaved({ ok: true, text: t("account.saved") });
            } catch (err) {
              setSaved({ ok: false, text: errText(err) });
            }
          }}
        >
          <h3 className="font-medium">{t("account.profile")}</h3>
          <Field label={t("auth.username")}>
            <input
              className={inputClass}
              required
              minLength={2}
              maxLength={64}
              autoCapitalize="none"
              spellCheck={false}
              autoComplete="username"
              value={profile.username}
              onChange={(e) => setProfile({ ...profile, username: e.target.value })}
            />
          </Field>
          <Field label={t("account.email")} hint={u.sso ? t("account.emailSso") : t("auth.emailHint")}>
            <input
              className={inputClass}
              type="email"
              autoComplete="email"
              disabled={u.sso}
              value={profile.email}
              onChange={(e) => setProfile({ ...profile, email: e.target.value })}
            />
          </Field>
          <Field label={t("account.name")}>
            <input className={inputClass} value={profile.name} onChange={(e) => setProfile({ ...profile, name: e.target.value })} autoComplete="name" />
          </Field>
          {saved && (
            <p className={saved.ok ? "text-sm text-ok" : "text-sm text-bad"} role={saved.ok ? "status" : "alert"}>
              {saved.text}
            </p>
          )}
          <div className="mt-auto">
            <Button type="submit">{t("account.save")}</Button>
          </div>
        </form>
        <form
          className="flex flex-col gap-4"
          onSubmit={async (e) => {
            e.preventDefault();
            setBusy(true);
            setPwMsg(null);
            try {
              await api("/api/account/password", { method: "PUT", body: pw });
              setPw({ current: "", new: "" });
              qc.setQueryData<Me | null>(keys.me, (old) => (old ? { ...old, user: { ...old.user, hasPassword: true } } : old));
              setPwMsg({ ok: true, text: t("account.passwordChanged") });
            } catch (err) {
              setPwMsg({ ok: false, text: errText(err) });
            } finally {
              setBusy(false);
            }
          }}
        >
          <h3 className="font-medium">{hasPassword ? t("account.changePassword") : t("account.setPassword")}</h3>
          {hasPassword && (
            <Field label={t("account.currentPassword")}>
              <input className={inputClass} type="password" autoComplete="current-password" required value={pw.current} onChange={(e) => setPw({ ...pw, current: e.target.value })} />
            </Field>
          )}
          <Field label={t("account.newPassword")} hint={t("auth.passwordHint")}>
            <input className={inputClass} type="password" autoComplete="new-password" minLength={8} required value={pw.new} onChange={(e) => setPw({ ...pw, new: e.target.value })} />
          </Field>
          {pwMsg && (
            <p className={pwMsg.ok ? "text-sm text-ok" : "text-sm text-bad"} role={pwMsg.ok ? "status" : "alert"}>
              {pwMsg.text}
            </p>
          )}
          <div className="mt-auto">
            <Button type="submit" disabled={busy}>
              {hasPassword ? t("account.changePassword") : t("account.setPassword")}
            </Button>
          </div>
        </form>
      </div>
    </Card>
  );
}

function downloadText(name: string, text: string) {
  const a = document.createElement("a");
  a.href = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}

function RecoveryCodes({ codes, onDone }: { codes: string[]; onDone: () => void }) {
  const text = codes.join("\n");
  return (
    <div className="mt-4 space-y-4">
      <p className="text-[15px] text-muted">{t("twofa.recoveryExplain")}</p>
      <ul className="grid grid-cols-2 gap-2 rounded-lg border border-border bg-input p-4 font-mono text-[15px]" aria-label={t("twofa.recoveryTitle")}>
        {codes.map((c) => (
          <li key={c}>{c}</li>
        ))}
      </ul>
      <div className="flex flex-wrap justify-end gap-3">
        <CopyButton text={text} />
        <Button size="sm" variant="secondary" onClick={() => downloadText("mindon-recovery-codes.txt", text + "\n")}>
          <Download size={15} aria-hidden /> {t("twofa.download")}
        </Button>
        <Button size="sm" variant="primary" onClick={onDone}>
          {t("twofa.done")}
        </Button>
      </div>
    </div>
  );
}

export function TwoFactorCard() {
  const me = useMe();
  const qc = useQueryClient();
  const status = useTwoFactor();
  const [setup, setSetup] = useState<{ secret: string; qr: string } | null>(null);
  const [code, setCode] = useState("");
  const [codes, setCodes] = useState<string[] | null>(null);
  const [confirm, setConfirm] = useState<null | "disable" | "recovery">(null);
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const on = status.data?.enabled ?? false;
  const refresh = () => {
    qc.invalidateQueries({ queryKey: keys.twoFactor });
    qc.invalidateQueries({ queryKey: keys.me });
  };
  const run = async (fn: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try {
      await fn();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card>
      <CardHeader
        title={
          <span className="flex items-center gap-2">
            <ShieldCheck size={18} aria-hidden /> {t("twofa.title")}
          </span>
        }
        right={status.data && <Pill tone={on ? "ok" : "neutral"}>{on ? t("twofa.on") : t("twofa.off")}</Pill>}
      />
      <div className="flex flex-wrap items-center justify-between gap-4 px-6 pb-6">
        <p className="max-w-xl text-[15px] text-muted">
          {t("twofa.explain")}
          {on && status.data && <span className="block pt-1">{t("twofa.recoveryLeft", { count: status.data.recoveryLeft })}</span>}
        </p>
        {status.isPending ? (
          <Skeleton className="h-10 w-28" />
        ) : on ? (
          <div className="flex gap-3">
            <Button variant="secondary" onClick={() => setConfirm("recovery")}>
              {t("twofa.newCodes")}
            </Button>
            <Button variant="danger" onClick={() => setConfirm("disable")}>
              {t("twofa.disable")}
            </Button>
          </div>
        ) : (
          <Button
            variant="primary"
            disabled={busy}
            onClick={() =>
              run(async () => {
                setSetup(await api<{ secret: string; qr: string }>("/api/account/2fa/setup", { method: "POST" }));
                setCode("");
              })
            }
          >
            {t("twofa.enable")}
          </Button>
        )}
      </div>

      <Modal open={!!setup || !!codes} onOpenChange={(o) => !o && (setSetup(null), setCodes(null), refresh())} title={codes ? t("twofa.recoveryTitle") : t("twofa.title")}>
        {codes ? (
          <RecoveryCodes
            codes={codes}
            onDone={() => {
              setCodes(null);
              setSetup(null);
              refresh();
            }}
          />
        ) : (
          setup && (
            <form
              className="mt-4 space-y-4"
              onSubmit={(e) => {
                e.preventDefault();
                run(async () => {
                  const res = await api<{ recoveryCodes: string[] }>("/api/account/2fa/enable", { method: "POST", body: { code } });
                  setCodes(res.recoveryCodes);
                });
              }}
            >
              <p className="text-[15px] text-muted">{t("twofa.scan")}</p>
              <div className="flex flex-col items-center gap-3 sm:flex-row sm:items-start">
                <img src={setup.qr} alt="QR code for your authenticator app" width={196} height={196} className="rounded-lg bg-white p-2" />
                <div className="min-w-0 space-y-2">
                  <p className="text-sm text-muted">{t("twofa.key")}</p>
                  <p className="break-all font-mono text-[15px]">{setup.secret.replace(/(.{4})/g, "$1 ").trim()}</p>
                  <CopyButton text={setup.secret} />
                </div>
              </div>
              <Field label={t("auth.code")} hint={t("twofa.confirm")}>
                <input className={`${inputClass} font-mono tracking-[0.2em]`} inputMode="numeric" autoComplete="one-time-code" maxLength={6} required value={code} onChange={(e) => setCode(e.target.value)} />
              </Field>
              {error && (
                <p role="alert" className="text-sm text-bad">
                  {error}
                </p>
              )}
              <div className="flex justify-end gap-3">
                <Button type="button" variant="ghost" onClick={() => setSetup(null)}>
                  {t("common.cancel")}
                </Button>
                <Button type="submit" variant="primary" disabled={busy}>
                  {t("twofa.enable")}
                </Button>
              </div>
            </form>
          )
        )}
      </Modal>

      <Modal
        open={confirm !== null}
        onOpenChange={(o) => !o && (setConfirm(null), setPassword(""), setError(""))}
        title={confirm === "disable" ? t("twofa.disable") : t("twofa.newCodes")}
      >
        <form
          className="mt-4 space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            run(async () => {
              // Without a password (single sign-on only), a code confirms instead.
              const body = me.data?.user.hasPassword ? { password } : { password: "", code: password };
              if (confirm === "disable") {
                await api("/api/account/2fa/disable", { method: "POST", body });
                setConfirm(null);
                refresh();
              } else {
                const res = await api<{ recoveryCodes: string[] }>("/api/account/2fa/recovery", { method: "POST", body });
                setConfirm(null);
                setCodes(res.recoveryCodes);
              }
              setPassword("");
            });
          }}
        >
          <Field label={me.data?.user.hasPassword ? t("twofa.confirmPassword") : t("auth.code")}>
            <input className={inputClass} type="password" autoComplete="current-password" required autoFocus value={password} onChange={(e) => setPassword(e.target.value)} />
          </Field>
          {error && (
            <p role="alert" className="text-sm text-bad">
              {error}
            </p>
          )}
          <div className="flex justify-end gap-3">
            <Button type="button" variant="ghost" onClick={() => setConfirm(null)}>
              {t("common.cancel")}
            </Button>
            <Button type="submit" variant={confirm === "disable" ? "danger" : "primary"} disabled={busy}>
              {confirm === "disable" ? t("twofa.disable") : t("twofa.newCodes")}
            </Button>
          </div>
        </form>
      </Modal>
    </Card>
  );
}

const roles: Role[] = ["viewer", "editor", "admin"];

export function NewApiKeyDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const me = useMe();
  const qc = useQueryClient();
  const [name, setName] = useState("");
  const [role, setRole] = useState<Role>("viewer");
  const [days, setDays] = useState(0);
  const [token, setToken] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const mine = me.data?.user.role ?? "viewer";
  const allowed = roles.filter((r) => roles.indexOf(r) <= roles.indexOf(mine));
  const close = (o: boolean) => {
    if (!o) {
      setToken("");
      setName("");
      setError("");
    }
    onOpenChange(o);
  };
  return (
    <Modal open={open} onOpenChange={close} title={t("keys.new")} description={token ? t("keys.created") : t("keys.explain")}>
      {token ? (
        <div className="mt-4 space-y-4">
          <p className="break-all rounded-lg border border-border bg-input p-3 font-mono text-[14px]" data-testid="new-api-key">
            {token}
          </p>
          <div className="flex justify-end gap-3">
            <CopyButton text={token} />
            <Button variant="primary" onClick={() => close(false)}>
              {t("common.close")}
            </Button>
          </div>
        </div>
      ) : (
        <form
          className="mt-4 space-y-4"
          onSubmit={async (e) => {
            e.preventDefault();
            setBusy(true);
            setError("");
            try {
              const res = await api<{ token: string }>("/api/api-keys", { method: "POST", body: { name, role, expiresInDays: days } });
              setToken(res.token);
              qc.invalidateQueries({ queryKey: ["api-keys"] });
            } catch (err) {
              setError(errText(err));
            } finally {
              setBusy(false);
            }
          }}
        >
          <Field label={t("keys.name")}>
            <input className={inputClass} required maxLength={80} value={name} onChange={(e) => setName(e.target.value)} placeholder={t("keys.namePlaceholder")} />
          </Field>
          <div className="grid grid-cols-2 gap-4">
            <Field label={t("keys.role")}>
              <select className={inputClass} value={role} onChange={(e) => setRole(e.target.value as Role)}>
                {allowed.map((r) => (
                  <option key={r} value={r}>
                    {r}
                  </option>
                ))}
              </select>
            </Field>
            <Field label={t("keys.expires")}>
              <select className={inputClass} value={days} onChange={(e) => setDays(Number(e.target.value))}>
                <option value={0}>{t("keys.never")}</option>
                {[30, 90, 365].map((d) => (
                  <option key={d} value={d}>
                    {t("keys.days", { count: d })}
                  </option>
                ))}
              </select>
            </Field>
          </div>
          {error && (
            <p role="alert" className="text-sm text-bad">
              {error}
            </p>
          )}
          <div className="flex justify-end gap-3">
            <Button type="button" variant="ghost" onClick={() => close(false)}>
              {t("common.cancel")}
            </Button>
            <Button type="submit" variant="primary" disabled={busy}>
              {t("keys.create")}
            </Button>
          </div>
        </form>
      )}
    </Modal>
  );
}

export function ApiKeysCard() {
  const me = useMe();
  const admin = canManage(me.data);
  const list = useApiKeys(admin);
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const [revoke, setRevoke] = useState<ApiKey | null>(null);
  const [error, setError] = useState("");
  const now = Date.now();
  const metricsURL = `${location.origin}/metrics`;
  return (
    <Card>
      <CardHeader
        title={
          <span className="flex items-center gap-2">
            <KeyRound size={18} aria-hidden /> {t("keys.title")}
          </span>
        }
        right={
          <Button size="sm" variant="primary" onClick={() => setOpen(true)}>
            {t("keys.new")}
          </Button>
        }
      />
      <div className="space-y-2 px-6 pb-4 text-[15px] text-muted">
        <p>{t("keys.explain")}</p>
        <p>
          {t("keys.metrics", { url: metricsURL })}{" "}
          <a className="text-link hover:underline" href="/api/openapi.json" target="_blank" rel="noreferrer">
            {t("keys.docs")}
          </a>
        </p>
      </div>
      {list.isPending ? (
        <div className="px-6 pb-6">
          <Skeleton className="h-12 w-full" />
        </div>
      ) : (list.data ?? []).length === 0 ? (
        <EmptyState title={t("keys.empty")}>{t("keys.emptyBody")}</EmptyState>
      ) : (
        <ul className="px-6 pb-4">
          {list.data!.map((k) => (
            <li key={k.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-divider py-3">
              <span className="font-medium">{k.name}</span>
              <span className="font-mono text-sm text-muted">{k.prefix}…</span>
              <Pill tone="neutral">{k.role}</Pill>
              {admin && k.userId !== me.data?.user.id && <span className="text-sm text-muted">{k.userEmail}</span>}
              <span className="ml-auto text-sm text-muted">
                {k.lastUsedAt ? t("keys.lastUsed", { when: timeAgo(k.lastUsedAt, now) }) : t("keys.unused")}
                {k.expiresAt > 0 && ` · ${t("keys.expires").toLowerCase()} ${dateTime(k.expiresAt)}`}
              </span>
              <Button size="sm" variant="ghost" onClick={() => setRevoke(k)}>
                {t("keys.revoke")}
              </Button>
            </li>
          ))}
        </ul>
      )}
      <NewApiKeyDialog open={open} onOpenChange={setOpen} />
      <ConfirmDialog
        open={!!revoke}
        onOpenChange={(o) => !o && (setRevoke(null), setError(""))}
        title={t("keys.revokeTitle", { name: revoke?.name ?? "" })}
        description={t("keys.revokeBody")}
        confirm={t("keys.revoke")}
        error={error}
        onConfirm={async () => {
          try {
            await api(`/api/api-keys/${revoke!.id}`, { method: "DELETE" });
            setRevoke(null);
            qc.invalidateQueries({ queryKey: ["api-keys"] });
          } catch (e) {
            setError(errText(e));
          }
        }}
      />
    </Card>
  );
}
