import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { t } from "../../i18n";
import { api } from "../../lib/api";
import { timeAgo } from "../../lib/format";
import { keys, useUsers } from "../../lib/queries";
import type { Role, User } from "../../lib/types";
import { useMe } from "../auth";
import { Check, Field, inputClass } from "../form";
import { ConfirmDialog, Modal } from "../Modal";
import { Button, Card, CardHeader, Pill, Skeleton } from "../ui";

const roles: Role[] = ["admin", "editor", "viewer"];

function errText(e: unknown) {
  return e instanceof Error ? e.message : t("auth.failed");
}

export function AddUserDialog({ open, onOpenChange, sso }: { open: boolean; onOpenChange: (o: boolean) => void; sso: boolean }) {
  const qc = useQueryClient();
  const [form, setForm] = useState({ email: "", name: "", role: "viewer" as Role, password: "" });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  return (
    <Modal open={open} onOpenChange={onOpenChange} title={t("users.add")}>
      <form
        className="mt-4 space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          setError("");
          try {
            await api("/api/users", { method: "POST", body: form });
            qc.invalidateQueries({ queryKey: keys.users });
            setForm({ email: "", name: "", role: "viewer", password: "" });
            onOpenChange(false);
          } catch (err) {
            setError(errText(err));
          } finally {
            setBusy(false);
          }
        }}
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t("auth.email")}>
            <input className={inputClass} type="email" required value={form.email} onChange={(e) => setForm({ ...form, email: e.target.value })} />
          </Field>
          <Field label={t("auth.name")}>
            <input className={inputClass} value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
          </Field>
        </div>
        <Field label={t("users.role")} hint={t(`account.role.${form.role}` as const)}>
          <select className={inputClass} value={form.role} onChange={(e) => setForm({ ...form, role: e.target.value as Role })}>
            {roles.map((r) => (
              <option key={r} value={r}>
                {r}
              </option>
            ))}
          </select>
        </Field>
        <Field label={t("users.initialPassword")} hint={sso ? `${t("users.initialPasswordHint")} ${t("users.ssoOptional")}` : t("users.initialPasswordHint")}>
          <input
            className={inputClass}
            type="password"
            autoComplete="new-password"
            minLength={8}
            required={!sso}
            value={form.password}
            onChange={(e) => setForm({ ...form, password: e.target.value })}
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
          <Button type="submit" variant="primary" disabled={busy}>
            {t("users.add")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function ResetDialog({ user, onClose }: { user: User | null; onClose: () => void }) {
  const [password, setPassword] = useState("");
  const [twoFactor, setTwoFactor] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const qc = useQueryClient();
  return (
    <Modal open={!!user} onOpenChange={(o) => !o && onClose()} title={t("users.resetTitle", { email: user?.email ?? "" })} description={t("users.resetBody")}>
      <form
        className="mt-4 space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          setError("");
          try {
            await api(`/api/users/${user!.id}/reset`, { method: "POST", body: { password: password || undefined, disableTwoFactor: twoFactor } });
            qc.invalidateQueries({ queryKey: keys.users });
            setPassword("");
            setTwoFactor(false);
            onClose();
          } catch (err) {
            setError(errText(err));
          } finally {
            setBusy(false);
          }
        }}
      >
        <Field label={t("account.newPassword")} hint={t("auth.passwordHint")}>
          <input className={inputClass} type="password" autoComplete="new-password" minLength={8} value={password} onChange={(e) => setPassword(e.target.value)} />
        </Field>
        {user?.totpEnabled && (
          <Check checked={twoFactor} onChange={setTwoFactor}>
            {t("users.disable2fa")}
          </Check>
        )}
        {error && (
          <p role="alert" className="text-sm text-bad">
            {error}
          </p>
        )}
        <div className="flex justify-end gap-3">
          <Button type="button" variant="ghost" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" variant="danger" disabled={busy || (!password && !twoFactor)}>
            {t("users.reset")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

export function UsersCard({ sso }: { sso: boolean }) {
  const me = useMe();
  const users = useUsers();
  const qc = useQueryClient();
  const [adding, setAdding] = useState(false);
  const [reset, setReset] = useState<User | null>(null);
  const [remove, setRemove] = useState<User | null>(null);
  const [error, setError] = useState("");
  const now = Date.now();

  async function setRole(u: User, role: Role) {
    setError("");
    try {
      await api(`/api/users/${u.id}`, { method: "PUT", body: { name: u.name, role } });
      qc.invalidateQueries({ queryKey: keys.users });
    } catch (e) {
      setError(errText(e));
    }
  }

  return (
    <Card>
      <CardHeader
        title={t("users.title")}
        right={
          <Button size="sm" variant="primary" onClick={() => setAdding(true)}>
            {t("users.add")}
          </Button>
        }
      />
      {error && (
        <p role="alert" className="px-6 pb-3 text-sm text-bad">
          {error}
        </p>
      )}
      {users.isPending ? (
        <div className="px-6 pb-6">
          <Skeleton className="h-12 w-full" />
        </div>
      ) : (
        <ul className="px-6 pb-4">
          {users.data?.map((u) => {
            const self = u.id === me.data?.user.id;
            return (
              <li key={u.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-divider py-3 first:border-t-0">
                <div className="min-w-0 flex-1 basis-56">
                  <p className="truncate font-medium">
                    {u.name || u.email} {self && <span className="text-sm font-normal text-muted">({t("users.you")})</span>}
                  </p>
                  <p className="truncate text-sm text-muted">
                    {u.name ? `${u.email} · ` : ""}
                    {u.lastLoginAt ? t("users.lastLogin", { when: timeAgo(u.lastLoginAt, now) }) : t("users.neverLoggedIn")}
                  </p>
                </div>
                <div className="flex items-center gap-2">
                  {u.totpEnabled && <Pill tone="ok">{t("users.twofa")}</Pill>}
                  {u.sso && <Pill tone="info">SSO</Pill>}
                </div>
                <label className="sr-only" htmlFor={`role-${u.id}`}>
                  {t("users.role")} {u.email}
                </label>
                <select id={`role-${u.id}`} className={`${inputClass} h-9 w-28`} value={u.role} disabled={self} onChange={(e) => setRole(u, e.target.value as Role)}>
                  {roles.map((r) => (
                    <option key={r} value={r}>
                      {r}
                    </option>
                  ))}
                </select>
                <div className="flex gap-1">
                  <Button size="sm" variant="ghost" onClick={() => setReset(u)} disabled={self}>
                    {t("users.reset")}
                  </Button>
                  <Button size="sm" variant="ghost" onClick={() => setRemove(u)} disabled={self}>
                    {t("users.remove")}
                  </Button>
                </div>
              </li>
            );
          })}
        </ul>
      )}
      <AddUserDialog open={adding} onOpenChange={setAdding} sso={sso} />
      <ResetDialog user={reset} onClose={() => setReset(null)} />
      <ConfirmDialog
        open={!!remove}
        onOpenChange={(o) => !o && (setRemove(null), setError(""))}
        title={t("users.removeTitle", { email: remove?.email ?? "" })}
        description={t("users.removeBody")}
        confirm={t("users.remove")}
        error={error}
        onConfirm={async () => {
          try {
            await api(`/api/users/${remove!.id}`, { method: "DELETE" });
            setRemove(null);
            qc.invalidateQueries({ queryKey: keys.users });
          } catch (e) {
            setError(errText(e));
          }
        }}
      />
    </Card>
  );
}
