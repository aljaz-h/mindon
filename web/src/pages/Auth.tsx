import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { LogoMark } from "../components/Logo";
import { Button } from "../components/ui";
import { api, setCsrf } from "../lib/api";
import { keys } from "../lib/queries";
import type { Me } from "../lib/types";

const input =
  "h-12 w-full rounded-lg border border-border bg-input px-4 text-[16px] outline-none placeholder:text-[#71717a] focus:border-accent";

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

function useAuthSubmit(path: string) {
  const qc = useQueryClient();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function submit(body: Record<string, string>) {
    setError("");
    setBusy(true);
    try {
      const me = await api<Me>(path, { method: "POST", body });
      setCsrf(me.csrf);
      qc.setQueryData(keys.me, me);
      qc.setQueryData(keys.setup, { needsSetup: false, demo: me.demo });
    } catch (e) {
      setError(e instanceof Error ? e.message : "Something went wrong");
    } finally {
      setBusy(false);
    }
  }
  return { error, busy, submit };
}

export function SetupPage() {
  const { error, busy, submit } = useAuthSubmit("/api/setup");
  const [email, setEmail] = useState("");
  const [name, setName] = useState("");
  const [password, setPassword] = useState("");
  return (
    <Shell title="Welcome to Mindon" subtitle="Create the admin account. The server this runs on is already being monitored.">
      <form
        className="space-y-5"
        onSubmit={(e) => {
          e.preventDefault();
          submit({ email, name, password });
        }}
      >
        <label className="block">
          <span className="mb-2 block text-[15px]">Name</span>
          <input className={input} autoComplete="name" value={name} onChange={(e) => setName(e.target.value)} placeholder="Ada" />
        </label>
        <label className="block">
          <span className="mb-2 block text-[15px]">Email</span>
          <input className={input} type="email" required autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} />
        </label>
        <label className="block">
          <span className="mb-2 block text-[15px]">Password</span>
          <input className={input} type="password" required minLength={8} autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
          <span className="mt-1.5 block text-sm text-muted">At least 8 characters.</span>
        </label>
        {error && (
          <p role="alert" className="text-sm text-bad">
            {error}
          </p>
        )}
        <Button type="submit" variant="primary" className="h-12 w-full text-[16px]" disabled={busy}>
          {busy ? "Creating account…" : "Create admin account"}
        </Button>
      </form>
    </Shell>
  );
}

export function LoginPage({ demo }: { demo: boolean }) {
  const { error, busy, submit } = useAuthSubmit("/api/auth/login");
  const [email, setEmail] = useState(demo ? "demo@mindon.local" : "");
  const [password, setPassword] = useState(demo ? "mindon-demo" : "");
  return (
    <Shell title="Sign in to Mindon" subtitle={demo ? "Demo mode: the fields are filled in for you." : "Welcome back."}>
      <form
        className="space-y-5"
        onSubmit={(e) => {
          e.preventDefault();
          submit({ email, password });
        }}
      >
        <label className="block">
          <span className="mb-2 block text-[15px]">Email</span>
          <input className={input} type="email" required autoComplete="username" value={email} onChange={(e) => setEmail(e.target.value)} />
        </label>
        <label className="block">
          <span className="mb-2 block text-[15px]">Password</span>
          <input className={input} type="password" required autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
        </label>
        {error && (
          <p role="alert" className="text-sm text-bad">
            {error}
          </p>
        )}
        <Button type="submit" variant="primary" className="h-12 w-full text-[16px]" disabled={busy}>
          {busy ? "Signing in…" : "Sign in"}
        </Button>
      </form>
    </Shell>
  );
}
