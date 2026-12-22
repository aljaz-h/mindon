import { useQueryClient } from "@tanstack/react-query";
import { KeyRound } from "lucide-react";
import { useState } from "react";
import { LogoMark } from "../components/Logo";
import { Button } from "../components/ui";
import { t } from "../i18n";
import { api, setCsrf } from "../lib/api";
import { keys } from "../lib/queries";
import type { Me, SetupStatus } from "../lib/types";

const input =
  "h-12 w-full rounded-lg border border-border bg-input px-4 text-[16px] outline-none placeholder:text-[#8b8b94] focus:border-accent";

function Shell({ title, subtitle, children }: { title: string; subtitle: string; children: React.ReactNode }) {
  return (
    <main className="flex min-h-full items-center justify-center px-4 py-12">
      <div className="w-full max-w-[420px]">
        <div className="mb-8 flex flex-col items-center text-center">
          <LogoMark size={56} />
          <h1 className="mt-5 text-[28px] font-semibold tracking-tight">{title}</h1>
          <p className="mt-2 text-[16px] text-muted">{subtitle}</p>
        </div>
        <div className="rounded-2xl border border-border bg-card p-7">{children}</div>
      </div>
    </main>
  );
}

function ErrorText({ error }: { error: string }) {
  if (!error) return null;
  return (
    <p role="alert" className="text-sm text-bad">
      {error}
    </p>
  );
}

type LoginAnswer = Me | { totpRequired: true; ticket: string };

/** Posts credentials; on a complete sign-in it stores the session. */
function useAuthSubmit(path: string) {
  const qc = useQueryClient();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function submit(body: Record<string, string>): Promise<LoginAnswer | null> {
    setError("");
    setBusy(true);
    try {
      const res = await api<LoginAnswer>(path, { method: "POST", body });
      if ("csrf" in res) {
        setCsrf(res.csrf);
        qc.setQueryData(keys.me, res);
        qc.setQueryData<SetupStatus | undefined>(keys.setup, (old) => ({ ...old, needsSetup: false, demo: res.demo }));
      }
      return res;
    } catch (e) {
      setError(e instanceof Error ? e.message : t("auth.failed"));
      return null;
    } finally {
      setBusy(false);
    }
  }
  return { error, busy, submit };
}

export function SetupPage({ codeRequired }: { codeRequired: boolean }) {
  const { error, busy, submit } = useAuthSubmit("/api/setup");
  const [setupCode, setSetupCode] = useState("");
  const [username, setUsername] = useState("");
  const [email, setEmail] = useState("");
  const [name, setName] = useState("");
  const [password, setPassword] = useState("");
  return (
    <Shell title={t("auth.setupTitle")} subtitle={t("auth.setupSubtitle")}>
      <form
        className="space-y-5"
        onSubmit={(e) => {
          e.preventDefault();
          const body = { username, email, name, password };
          submit(codeRequired ? { ...body, setupCode } : body);
        }}
      >
        {codeRequired && (
          <label className="block">
            <span className="mb-2 block text-[15px]">{t("auth.setupCode")}</span>
            <input
              className={input + " font-mono"}
              required
              autoComplete="one-time-code"
              autoCapitalize="none"
              spellCheck={false}
              value={setupCode}
              onChange={(e) => setSetupCode(e.target.value)}
              placeholder="xxxx-xxxx-xxxx"
            />
            <span className="mt-1.5 block text-sm text-muted">{t("auth.setupCodeHint")}</span>
          </label>
        )}
        <label className="block">
          <span className="mb-2 block text-[15px]">{t("auth.name")}</span>
          <input className={input} autoComplete="name" value={name} onChange={(e) => setName(e.target.value)} placeholder="Ada" />
        </label>
        <label className="block">
          <span className="mb-2 block text-[15px]">{t("auth.username")}</span>
          <input
            className={input}
            required
            minLength={2}
            maxLength={64}
            autoComplete="username"
            autoCapitalize="none"
            spellCheck={false}
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            placeholder="admin"
          />
        </label>
        <label className="block">
          <span className="mb-2 block text-[15px]">
            {t("auth.email")} <span className="text-muted">{t("auth.optional")}</span>
          </span>
          <input className={input} type="email" autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} />
          <span className="mt-1.5 block text-sm text-muted">{t("auth.emailHint")}</span>
        </label>
        <label className="block">
          <span className="mb-2 block text-[15px]">{t("auth.password")}</span>
          <input className={input} type="password" required minLength={8} autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
          <span className="mt-1.5 block text-sm text-muted">{t("auth.passwordHint")}</span>
        </label>
        <ErrorText error={error} />
        <Button type="submit" variant="primary" className="h-12 w-full text-[16px]" disabled={busy}>
          {busy ? t("auth.creating") : t("auth.createAdmin")}
        </Button>
      </form>
    </Shell>
  );
}

/** Reads (and clears) a single sign-on error the hub put in the URL. */
function takeSsoError(): string {
  const u = new URL(location.href);
  const msg = u.searchParams.get("sso_error") ?? "";
  if (msg) {
    u.searchParams.delete("sso_error");
    history.replaceState(null, "", u.pathname + u.search + u.hash);
  }
  return msg;
}

export function LoginPage({ status }: { status: SetupStatus }) {
  const demo = status.demo;
  const { error, busy, submit } = useAuthSubmit("/api/auth/login");
  const [login, setLogin] = useState(demo ? "demo@mindon.local" : "");
  const [password, setPassword] = useState(demo ? "mindon-demo" : "");
  const [ticket, setTicket] = useState("");
  const [ssoError] = useState(takeSsoError);
  const [showPassword, setShowPassword] = useState(!status.sso?.passwordHidden || new URLSearchParams(location.search).has("password"));

  if (ticket) return <TotpStep ticket={ticket} onBack={() => setTicket("")} />;

  return (
    <Shell title={t("auth.signInTitle")} subtitle={demo ? t("auth.demoHint") : t("auth.welcomeBack")}>
      {status.sso && (
        <div className="space-y-5">
          <a
            href="/api/auth/sso/start"
            className="flex h-12 w-full items-center justify-center gap-2 rounded-lg bg-accent text-[16px] font-medium text-bg hover:bg-[#93c5fd] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >
            <KeyRound size={18} aria-hidden /> {t("auth.sso", { name: status.sso.name })}
          </a>
          <ErrorText error={ssoError} />
          {showPassword ? (
            <div className="flex items-center gap-3 text-sm text-muted" aria-hidden>
              <span className="h-px flex-1 bg-divider" /> {t("auth.or")} <span className="h-px flex-1 bg-divider" />
            </div>
          ) : (
            <button type="button" className="w-full text-center text-sm text-link hover:underline" onClick={() => setShowPassword(true)}>
              {t("auth.usePassword")}
            </button>
          )}
        </div>
      )}
      {showPassword && (
        <form
          className={status.sso ? "mt-5 space-y-5" : "space-y-5"}
          onSubmit={async (e) => {
            e.preventDefault();
            const res = await submit({ login, password });
            if (res && "totpRequired" in res) setTicket(res.ticket);
          }}
        >
          <label className="block">
            <span className="mb-2 block text-[15px]">{t("auth.login")}</span>
            <input
              className={input}
              required
              autoComplete="username"
              autoCapitalize="none"
              spellCheck={false}
              value={login}
              onChange={(e) => setLogin(e.target.value)}
            />
          </label>
          <label className="block">
            <span className="mb-2 block text-[15px]">{t("auth.password")}</span>
            <input className={input} type="password" required autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
          </label>
          <ErrorText error={error} />
          {!status.sso && <ErrorText error={ssoError} />}
          <Button type="submit" variant={status.sso ? "secondary" : "primary"} className="h-12 w-full text-[16px]" disabled={busy}>
            {busy ? t("auth.signingIn") : t("auth.signIn")}
          </Button>
        </form>
      )}
    </Shell>
  );
}

function TotpStep({ ticket, onBack }: { ticket: string; onBack: () => void }) {
  const { error, busy, submit } = useAuthSubmit("/api/auth/login/totp");
  const [code, setCode] = useState("");
  return (
    <Shell title={t("auth.totpTitle")} subtitle={t("auth.totpSubtitle")}>
      <form
        className="space-y-5"
        onSubmit={(e) => {
          e.preventDefault();
          submit({ ticket, code });
        }}
      >
        <label className="block">
          <span className="mb-2 block text-[15px]">{t("auth.code")}</span>
          <input
            className={`${input} font-mono tracking-[0.2em]`}
            required
            autoFocus
            autoComplete="one-time-code"
            inputMode="text"
            maxLength={20}
            value={code}
            onChange={(e) => setCode(e.target.value)}
            placeholder="123456"
          />
          <span className="mt-1.5 block text-sm text-muted">{t("auth.codeHint")}</span>
        </label>
        <ErrorText error={error} />
        <Button type="submit" variant="primary" className="h-12 w-full text-[16px]" disabled={busy}>
          {busy ? t("auth.verifying") : t("auth.verify")}
        </Button>
        <button type="button" className="w-full text-center text-sm text-link hover:underline" onClick={onBack}>
          {t("auth.back")}
        </button>
      </form>
    </Shell>
  );
}

/** Shown instead of the app while the account still has a password someone else chose. */
export function ChangePasswordPage() {
  const qc = useQueryClient();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [again, setAgain] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  return (
    <Shell title={t("auth.newPasswordTitle")} subtitle={t("auth.newPasswordSubtitle")}>
      <form
        className="space-y-5"
        onSubmit={async (e) => {
          e.preventDefault();
          if (next !== again) {
            setError(t("auth.passwordMismatch"));
            return;
          }
          setError("");
          setBusy(true);
          try {
            await api("/api/account/password", { method: "PUT", body: { current, new: next } });
            qc.setQueryData<Me | null>(keys.me, (old) => (old ? { ...old, user: { ...old.user, hasPassword: true, mustChangePassword: false } } : old));
            await qc.invalidateQueries();
          } catch (err) {
            setError(err instanceof Error ? err.message : t("auth.failed"));
          } finally {
            setBusy(false);
          }
        }}
      >
        <label className="block">
          <span className="mb-2 block text-[15px]">{t("auth.currentPassword")}</span>
          <input className={input} type="password" required autoFocus autoComplete="current-password" value={current} onChange={(e) => setCurrent(e.target.value)} />
        </label>
        <label className="block">
          <span className="mb-2 block text-[15px]">{t("auth.newPassword")}</span>
          <input className={input} type="password" required minLength={8} autoComplete="new-password" value={next} onChange={(e) => setNext(e.target.value)} />
          <span className="mt-1.5 block text-sm text-muted">{t("auth.passwordHint")}</span>
        </label>
        <label className="block">
          <span className="mb-2 block text-[15px]">{t("auth.confirmPassword")}</span>
          <input className={input} type="password" required minLength={8} autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} />
        </label>
        <ErrorText error={error} />
        <Button type="submit" variant="primary" className="h-12 w-full text-[16px]" disabled={busy}>
          {busy ? t("auth.saving") : t("auth.savePassword")}
        </Button>
        <button
          type="button"
          className="w-full text-center text-sm text-link hover:underline"
          onClick={async () => {
            await api("/api/auth/logout", { method: "POST" }).catch(() => {});
            qc.clear();
            location.href = "/";
          }}
        >
          {t("auth.signOut")}
        </button>
      </form>
    </Shell>
  );
}
