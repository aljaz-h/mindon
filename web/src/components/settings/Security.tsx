import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { CircleAlert, CircleCheck, ShieldAlert } from "lucide-react";
import type { ReactNode } from "react";
import { useState } from "react";
import { api } from "../../lib/api";
import { keys } from "../../lib/queries";
import { Switch } from "../Modal";
import { Card, CardHeader, ErrorBox, Skeleton } from "../ui";

interface SecurityOverview {
  users: { total: number; admins: number; withTwoFactor: number; adminsWithout2fa: string[]; temporaryPasswords: number };
  sso: { enabled: boolean; name: string; signupRole: string; passwordHidden: boolean; linkedAccounts: number };
  sessionDays: number;
  trustedProxies: string;
  metricsPublic: boolean;
  hubActionsOff: boolean;
  secretFromEnv: boolean;
  apiKeys: number;
  publicStatusPages: number;
  servers: { id: string; name: string; isLocal: boolean; actionsEnabled: boolean; lockedOff: boolean }[];
}

const securityKey = ["security"] as const;

/** One line of the overview: a tick or a warning, what it is, and what to
 * do about it. */
function Row({ ok, title, children, action }: { ok: boolean | "info"; title: string; children?: ReactNode; action?: ReactNode }) {
  return (
    <li className="flex gap-3 border-t border-divider px-6 py-4 first:border-t-0">
      {ok === true ? (
        <CircleCheck size={18} className="mt-0.5 shrink-0 text-ok" aria-label="OK" />
      ) : ok === "info" ? (
        <CircleAlert size={18} className="mt-0.5 shrink-0 text-muted" aria-label="Note" />
      ) : (
        <ShieldAlert size={18} className="mt-0.5 shrink-0 text-warn" aria-label="Worth a look" />
      )}
      <div className="min-w-0 flex-1">
        <p className="font-medium">{title}</p>
        {children && <div className="mt-0.5 text-sm text-muted">{children}</div>}
      </div>
      {action && <div className="shrink-0 self-center text-sm">{action}</div>}
    </li>
  );
}

/** Settings → Security: who can get in and what they can do, at a glance. */
export function SecurityCards() {
  const q = useQuery({ queryKey: securityKey, queryFn: () => api<SecurityOverview>("/api/security") });
  const qc = useQueryClient();
  const [error, setError] = useState("");
  if (q.error) return <ErrorBox error={q.error} />;
  const d = q.data;
  if (!d) return <Skeleton className="h-64" />;
  const u = d.users;

  async function setActions(id: string, on: boolean) {
    setError("");
    try {
      await api(`/api/systems/${id}/settings`, { method: "PUT", body: { actionsEnabled: on } });
      qc.invalidateQueries({ queryKey: securityKey });
      qc.invalidateQueries({ queryKey: keys.system(id) });
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not save");
    }
  }

  const proxies = d.trustedProxies === "" || d.trustedProxies === "private" ? "private addresses (the default)" : d.trustedProxies;
  return (
    <>
      <Card>
        <CardHeader title="Sign-in" />
        <ul className="pb-2">
          <Row ok title="Login is always on">
            Everything except published status pages, badges, the start page's public view, push URLs and agent connections needs an account. Sessions last {d.sessionDays} days
            and end on sign-out or a password change.
          </Row>
          <Row
            ok={u.adminsWithout2fa.length === 0}
            title={`${u.withTwoFactor} of ${u.total} account${u.total === 1 ? " uses" : "s use"} two-factor sign-in`}
            action={
              <Link to="/settings" className="text-link hover:underline">
                Your account
              </Link>
            }
          >
            {u.adminsWithout2fa.length > 0
              ? `Admins without it: ${u.adminsWithout2fa.join(", ")}. An admin can do everything, so a second factor matters most there.`
              : "Every admin has a second factor (or signs in through single sign-on)."}
          </Row>
          {u.temporaryPasswords > 0 && (
            <Row ok="info" title={`${u.temporaryPasswords} account${u.temporaryPasswords === 1 ? " has" : "s have"} a temporary password`}>
              They choose their own the next time they sign in.
            </Row>
          )}
          <Row ok={d.sso.enabled ? true : "info"} title={d.sso.enabled ? `Single sign-on with ${d.sso.name || "your provider"}` : "Single sign-on is off"}>
            {d.sso.enabled
              ? `${d.sso.linkedAccounts} linked account${d.sso.linkedAccounts === 1 ? "" : "s"}. ${d.sso.signupRole ? `New people get the ${d.sso.signupRole} role on first sign-in.` : "Only existing accounts can use it."} ${d.sso.passwordHidden ? "The password form is hidden." : ""}`
              : "Set MINDON_OIDC_ISSUER and the client to sign in through Authentik, Authelia, Keycloak or another provider."}
          </Row>
        </ul>
      </Card>

      <Card>
        <CardHeader title="Container actions and shell" />
        <p className="px-6 pb-3 text-sm text-muted">
          Start, stop, restart, update and remove containers, and open a shell, from Mindon. Off by default, admins only, and every action goes to the audit log. A shell in a container
          is often as good as access to the host: leave it off where you don't need it.
        </p>
        {error && (
          <p role="alert" className="px-6 pb-3 text-sm text-bad">
            {error}
          </p>
        )}
        <ul className="grid gap-4 px-6 pb-6 sm:grid-cols-2">
          {d.servers.map((s) => (
            <li key={s.id}>
              <Switch
                checked={s.actionsEnabled && !s.lockedOff}
                disabled={s.lockedOff}
                onChange={(v) => setActions(s.id, v)}
                label={s.name}
                hint={s.lockedOff ? "Refused on this machine by MINDON_DISABLE_ACTIONS" : s.isLocal ? "The hub's own machine" : undefined}
              />
            </li>
          ))}
        </ul>
      </Card>

      <Card>
        <CardHeader title="Hub" />
        <ul className="pb-2">
          <Row ok="info" title={`Forwarded addresses are trusted from ${proxies}`}>
            Sign-in limits and the audit log use the visitor's address. Behind Cloudflare, set MINDON_TRUSTED_PROXIES=cloudflare.
          </Row>
          <Row ok={!d.metricsPublic} title={d.metricsPublic ? "/metrics is public" : "/metrics needs an API key"}>
            {d.metricsPublic ? "MINDON_METRICS_PUBLIC is on: anyone who can reach the hub can read the metrics." : "Prometheus reads it with a viewer API key."}
          </Row>
          <Row ok="info" title={`${d.apiKeys} API key${d.apiKeys === 1 ? "" : "s"}`} action={
            <Link to="/settings" search={{ tab: "api" }} className="text-link hover:underline">
              Manage
            </Link>
          }>
            Keys never act above their owner's role and can't change accounts.
          </Row>
          <Row ok="info" title={`${d.publicStatusPages} published status page${d.publicStatusPages === 1 ? "" : "s"}`}>
            Published pages show the monitors you put on them, to anyone.
          </Row>
          <Row ok title={d.secretFromEnv ? "Stored secrets are encrypted with MINDON_SECRET" : "Stored secrets are encrypted with /data/secret.key"}>
            Notification tokens, SMTP passwords, registry credentials and two-factor secrets. Back the key up with the database.
          </Row>
        </ul>
      </Card>
    </>
  );
}
