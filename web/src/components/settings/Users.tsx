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

const emptyForm = { username: "", email: "", name: "", role: "viewer" as Role, password: "", mustChangePassword: true };

/** Username, optional email and display name: shared by the add and edit dialogs. */
function IdentityFields({
  form,
  setForm,
  emailLocked,
}: {
  form: { username: string; email: string; name: string };
  setForm: (f: { username: string; email: string; name: string }) => void;
  emailLocked?: boolean;
}) {
  return (
    <>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t("auth.username")}>
          <input
            className={inputClass}
            required
            minLength={2}
            maxLength={64}
            autoCapitalize="none"
            spellCheck={false}
            autoComplete="off"
            value={form.username}
            onChange={(e) => setForm({ ...form, username: e.target.value })}
          />
        </Field>
        <Field label={t("auth.name")}>
          <input className={inputClass} value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
        </Field>
      </div>
      <Field label={t("account.email")} hint={emailLocked ? t("users.emailSso") : t("users.emailHint")}>
        <input className={inputClass} type="email" autoComplete="off" disabled={emailLocked} value={form.email} onChange={(e) => setForm({ ...form, email: e.target.value })} />
      </Field>
    </>
  );
}

function RoleField({ role, onChange }: { role: Role; onChange: (r: Role) => void }) {
  return (
    <Field label={t("users.role")} hint={t(`account.role.${role}` as const)}>
      <select className={inputClass} value={role} onChange={(e) => onChange(e.target.value as Role)}>
        {roles.map((r) => (
          <option key={r} value={r}>
            {t(`users.roleName.${r}` as const)}
          </option>
        ))}
      </select>
    </Field>
  );
}

function DialogButtons({ busy, onCancel, submit, danger }: { busy: boolean; onCancel: () => void; submit: string; danger?: boolean }) {
  return (
    <div className="flex justify-end gap-3">
      <Button type="button" variant="ghost" onClick={onCancel}>
        {t("common.cancel")}
      </Button>
      <Button type="submit" variant={danger ? "danger" : "primary"} disabled={busy}>
        {submit}
      </Button>
    </div>
  );
}

function ErrorLine({ error }: { error: string }) {
  if (!error) return null;
  return (
    <p role="alert" className="text-sm text-bad">
      {error}
    </p>
  );
}

export function AddUserDialog({ open, onOpenChange, sso }: { open: boolean; onOpenChange: (o: boolean) => void; sso: boolean }) {
  const qc = useQueryClient();
  const [form, setForm] = useState(emptyForm);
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
            setForm(emptyForm);
            onOpenChange(false);
          } catch (err) {
            setError(errText(err));
          } finally {
            setBusy(false);
          }
        }}
      >
        <IdentityFields form={form} setForm={(f) => setForm({ ...form, ...f })} />
        <RoleField role={form.role} onChange={(role) => setForm({ ...form, role })} />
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
        <Check checked={form.mustChangePassword} onChange={(v) => setForm({ ...form, mustChangePassword: v })}>
          {t("users.mustChange")}
        </Check>
        <ErrorLine error={error} />
        <DialogButtons busy={busy} onCancel={() => onOpenChange(false)} submit={t("users.add")} />
      </form>
    </Modal>
  );
}

function EditDialog({ user, self, onClose }: { user: User; self: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const [form, setForm] = useState({ username: user.username, email: user.email, name: user.name, role: user.role });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title={t("users.editTitle", { name: user.username })}>
      <form
        className="mt-4 space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          setError("");
          try {
            const body = user.sso ? { ...form, email: undefined } : form;
            await api(`/api/users/${user.id}`, { method: "PUT", body });
            await qc.invalidateQueries({ queryKey: keys.users });
            if (self) await qc.invalidateQueries({ queryKey: keys.me });
            onClose();
          } catch (err) {
            setError(errText(err));
          } finally {
            setBusy(false);
          }
        }}
      >
        <IdentityFields form={form} setForm={(f) => setForm({ ...form, ...f })} emailLocked={user.sso} />
        {!self && <RoleField role={form.role} onChange={(role) => setForm({ ...form, role })} />}
        <ErrorLine error={error} />
        <DialogButtons busy={busy} onCancel={onClose} submit={t("common.save")} />
      </form>
    </Modal>
  );
}

function PasswordDialog({ user, onClose }: { user: User; onClose: () => void }) {
  const [password, setPassword] = useState("");
  const [mustChange, setMustChange] = useState(true);
  const [twoFactor, setTwoFactor] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const qc = useQueryClient();
  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title={t("users.resetTitle", { name: user.username })} description={t("users.resetBody")}>
      <form
        className="mt-4 space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          if (!password && !twoFactor) return;
          setBusy(true);
          setError("");
          try {
            await api(`/api/users/${user.id}/reset`, {
              method: "POST",
              body: { password: password || undefined, disableTwoFactor: twoFactor, mustChangePassword: password ? mustChange : undefined },
            });
            qc.invalidateQueries({ queryKey: keys.users });
            onClose();
          } catch (err) {
            setError(errText(err));
          } finally {
            setBusy(false);
          }
        }}
      >
        <Field label={t("account.newPassword")} hint={t("auth.passwordHint")}>
          <input className={inputClass} type="password" autoComplete="new-password" minLength={8} required={!twoFactor} value={password} onChange={(e) => setPassword(e.target.value)} />
        </Field>
        {password && (
          <Check checked={mustChange} onChange={setMustChange}>
            {t("users.mustChange")}
          </Check>
        )}
        {user.totpEnabled && (
          <Check checked={twoFactor} onChange={setTwoFactor}>
            {t("users.disable2fa")}
          </Check>
        )}
        <ErrorLine error={error} />
        <DialogButtons busy={busy} onCancel={onClose} submit={t("users.reset")} danger />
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
  const [edit, setEdit] = useState<User | null>(null);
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
                    {u.name || u.username} {self && <span className="text-sm font-normal text-muted">({t("users.you")})</span>}
                  </p>
                  <p className="truncate text-sm text-muted">
                    {[u.name ? u.username : "", u.email !== u.username ? u.email : ""].filter(Boolean).join(" · ")}
                    {u.name || (u.email && u.email !== u.username) ? " · " : ""}
                    {u.lastLoginAt ? t("users.lastLogin", { when: timeAgo(u.lastLoginAt, now) }) : t("users.neverLoggedIn")}
                  </p>
                </div>
                <div className="flex items-center gap-2">
                  {u.totpEnabled && <Pill tone="ok">{t("users.twofa")}</Pill>}
                  {u.sso && <Pill tone="info">SSO</Pill>}
                  {u.mustChangePassword && <Pill tone="warn">{t("users.pendingPassword")}</Pill>}
                </div>
                <label className="sr-only" htmlFor={`role-${u.id}`}>
                  {t("users.role")} {u.username}
                </label>
                <select id={`role-${u.id}`} className={`${inputClass} !h-9 !w-32`} value={u.role} disabled={self} onChange={(e) => setRole(u, e.target.value as Role)}>
                  {roles.map((r) => (
                    <option key={r} value={r}>
                      {t(`users.roleName.${r}` as const)}
                    </option>
                  ))}
                </select>
                <div className="flex gap-1">
                  <Button size="sm" variant="ghost" onClick={() => setEdit(u)}>
                    {t("users.edit")}
                  </Button>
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
      {reset && <PasswordDialog user={reset} onClose={() => setReset(null)} />}
      {edit && <EditDialog user={edit} self={edit.id === me.data?.user.id} onClose={() => setEdit(null)} />}
      <ConfirmDialog
        open={!!remove}
        onOpenChange={(o) => !o && (setRemove(null), setError(""))}
        title={t("users.removeTitle", { name: remove?.username ?? "" })}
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
