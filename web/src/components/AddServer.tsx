import * as Dialog from "@radix-ui/react-dialog";
import * as Tabs from "@radix-ui/react-tabs";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { clsx } from "clsx";
import { Check, X } from "lucide-react";
import { createContext, type ReactNode, useContext, useEffect, useState } from "react";
import { api } from "../lib/api";
import { bytes, shortKernel, shortOS } from "../lib/format";
import { live } from "../lib/live";
import { keys } from "../lib/queries";
import type { Enrollment, System } from "../lib/types";
import { useMe } from "./auth";
import { Button } from "./ui";

const Ctx = createContext<{ open: () => void }>({ open: () => {} });

export const useAddServer = () => useContext(Ctx);

export function AddServerProvider({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const [instance, setInstance] = useState(0);
  return (
    <Ctx.Provider
      value={{
        open: () => {
          setInstance((n) => n + 1);
          setOpen(true);
        },
      }}
    >
      {children}
      <AddServerDialog key={instance} open={open} onOpenChange={setOpen} />
    </Ctx.Provider>
  );
}

type Step = 1 | 2 | 3;

function StepMark({ n, step, label }: { n: Step; step: Step; label: string }) {
  const done = step > n || (step === 3 && n === 3);
  const current = step === n;
  return (
    <div className="flex items-center gap-3">
      <span
        className={clsx(
          "flex size-8 items-center justify-center rounded-full border text-sm",
          done && "border-ok/40 bg-ok/10 text-ok",
          current && "border-text text-text",
          !done && !current && "border-[#3f3f46] text-muted",
        )}
      >
        {done ? <Check size={16} /> : n}
      </span>
      <span className={clsx("text-[16px]", done ? "text-ok" : current ? "text-text" : "text-muted")}>{label}</span>
    </div>
  );
}

const tabs = [
  { id: "compose", label: "Docker Compose" },
  { id: "oneliner", label: "One-liner" },
  { id: "systemd", label: "Binary (systemd)" },
] as const;

function AddServerDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const me = useMe();
  const [step, setStep] = useState<Step>(1);
  const [name, setName] = useState("");
  const [tags, setTags] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [enr, setEnr] = useState<Enrollment | null>(null);
  const [connected, setConnected] = useState<System | null>(null);
  const [copied, setCopied] = useState(false);
  const [reveal, setReveal] = useState(false);

  // Flip to "connected" as soon as the hub reports the agent online.
  useEffect(() => {
    if (!enr) return;
    return live.subscribe((msg) => {
      if (msg.type !== "system.update") return;
      const sys = msg.payload as System;
      if (sys.id === enr.systemId && sys.status === "online") {
        setConnected(sys);
        setStep(3);
      }
    });
  }, [enr]);

  async function create(e: React.FormEvent) {
    e.preventDefault();
    setError("");
    setBusy(true);
    try {
      const res = await api<Enrollment>("/api/enrollments", { method: "POST", body: { name, tags } });
      setEnr(res);
      setStep(2);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not create the server");
    } finally {
      setBusy(false);
    }
  }

  async function close(next: boolean) {
    if (!next && enr && !connected) {
      // Nothing connected: drop the pending server so it does not linger.
      await api(`/api/systems/${enr.systemId}`, { method: "DELETE" }).catch(() => {});
      qc.invalidateQueries({ queryKey: keys.overview });
    }
    onOpenChange(next);
  }

  async function copy(text: string) {
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      // Clipboard API needs HTTPS; fall back to a hidden textarea.
      const ta = document.createElement("textarea");
      ta.value = text;
      document.body.appendChild(ta);
      ta.select();
      document.execCommand("copy");
      ta.remove();
    }
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  }

  const shown = (s: string) => (enr && !reveal ? s.split(enr.token).join(enr.tokenRedacted) : s);

  return (
    <Dialog.Root open={open} onOpenChange={close}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-40 bg-black/70" />
        <Dialog.Content
          aria-describedby="add-server-desc"
          className="fixed left-1/2 top-1/2 z-50 max-h-[92vh] w-[min(950px,94vw)] -translate-x-1/2 -translate-y-1/2 overflow-y-auto rounded-2xl border border-border bg-card shadow-2xl"
        >
          <div className="flex items-start justify-between gap-6 border-b border-border px-9 py-7">
            <div>
              <Dialog.Title className="text-[26px] font-semibold">Add a server</Dialog.Title>
              <Dialog.Description id="add-server-desc" className="mt-1 text-[16px] text-muted">
                Run one command on the machine. The agent connects back to Mindon by itself, so you don't need to open any ports.
              </Dialog.Description>
            </div>
            <Dialog.Close className="rounded-md p-1 text-muted hover:text-text" aria-label="Close">
              <X size={22} />
            </Dialog.Close>
          </div>

          <div className="px-9 py-7">
            <div className="mb-7 grid grid-cols-3 gap-4">
              <StepMark n={1} step={step} label="Name it" />
              <StepMark n={2} step={step} label="Run the command" />
              <StepMark n={3} step={step} label="Connected" />
            </div>

            <form onSubmit={create} className="grid grid-cols-1 gap-5 sm:grid-cols-[3fr_2fr]">
              <label className="flex flex-col gap-2">
                <span className="text-[16px]">Name</span>
                <input
                  autoFocus
                  required
                  maxLength={64}
                  value={name}
                  readOnly={step > 1}
                  onChange={(e) => setName(e.target.value)}
                  placeholder="media-box"
                  className="h-12 rounded-lg border border-border bg-input px-4 text-[16px] outline-none placeholder:text-[#71717a] focus:border-accent read-only:text-muted"
                />
              </label>
              <label className="flex flex-col gap-2">
                <span className="text-[16px]">
                  Tags <span className="text-muted">(optional)</span>
                </span>
                <input
                  value={tags}
                  readOnly={step > 1}
                  onChange={(e) => setTags(e.target.value)}
                  placeholder="home, media"
                  className="h-12 rounded-lg border border-border bg-input px-4 text-[16px] outline-none placeholder:text-[#71717a] focus:border-accent read-only:text-muted"
                />
              </label>
              {step === 1 && (
                <div className="flex items-center justify-between sm:col-span-2">
                  <p className="text-sm text-bad" role="alert">
                    {error}
                  </p>
                  <Button type="submit" variant="primary" disabled={busy || !name.trim()}>
                    {busy ? "Creating…" : "Continue"}
                  </Button>
                </div>
              )}
            </form>

            {enr && (
              <>
                <Tabs.Root defaultValue="compose" className="mt-7">
                  <Tabs.List aria-label="Install method" className="flex gap-2 border-b border-border">
                    {tabs.map((t) => (
                      <Tabs.Trigger
                        key={t.id}
                        value={t.id}
                        className="-mb-px border-b-2 border-transparent px-5 py-3 text-[16px] text-muted hover:text-text data-[state=active]:border-accent data-[state=active]:font-medium data-[state=active]:text-text"
                      >
                        {t.label}
                      </Tabs.Trigger>
                    ))}
                  </Tabs.List>
                  {tabs.map((t) => (
                    <Tabs.Content key={t.id} value={t.id} className="relative mt-4">
                      <pre className="max-h-64 overflow-auto whitespace-pre rounded-xl border border-border bg-input p-6 pr-28 font-mono text-[14px] leading-7 text-text">
                        {shown(enr.snippets[t.id])}
                      </pre>
                      <Button size="sm" className="absolute right-4 top-4" onClick={() => copy(enr.snippets[t.id])}>
                        {copied ? "Copied" : "Copy"}
                      </Button>
                    </Tabs.Content>
                  ))}
                </Tabs.Root>
                <p className="mt-3 text-[15px] text-muted">
                  The token works once and expires in 1 hour.{" "}
                  <button type="button" className="text-link underline-offset-2 hover:underline" onClick={() => setReveal((r) => !r)}>
                    {reveal ? "Hide token" : "Show token"}
                  </button>
                  {enr.insecure && <span className="text-warn"> This hub is on plain HTTP, so the snippet allows an unencrypted connection.</span>}
                </p>

                {step === 2 ? (
                  <div className="mt-6 flex items-center justify-between gap-4 rounded-xl border border-warn/30 bg-warn/5 px-6 py-5">
                    <div className="flex items-start gap-4">
                      <span className="pulse-dot mt-2 size-3 rounded-full bg-warn" aria-hidden="true" />
                      <div>
                        <p className="text-[17px] font-semibold" role="status">
                          Waiting for the agent…
                        </p>
                        <p className="text-[15px] text-muted">This updates by itself as soon as the agent starts</p>
                      </div>
                    </div>
                    {me.data?.demo && (
                      <Button onClick={() => api(`/api/demo/connect/${enr.systemId}`, { method: "POST" }).catch((e) => setError(e.message))}>
                        Simulate connect
                      </Button>
                    )}
                  </div>
                ) : (
                  connected && (
                    <div className="mt-6 flex items-start gap-4 rounded-xl border border-ok/30 bg-ok/5 px-6 py-5">
                      <span className="mt-2 size-3 rounded-full bg-ok" aria-hidden="true" />
                      <div>
                        <p className="text-[17px] font-semibold" role="status">
                          {connected.name} is connected
                        </p>
                        <p className="text-[15px] text-muted">
                          {[
                            connected.cpuModel,
                            connected.cores ? `${connected.cores} cores` : "",
                            connected.ramBytes ? `${bytes(connected.ramBytes)} RAM` : "",
                            connected.os ? `${shortOS(connected.os)} · kernel ${shortKernel(connected.kernel)}` : "",
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                        </p>
                      </div>
                    </div>
                  )
                )}
              </>
            )}
          </div>

          <div className="flex items-center justify-between border-t border-border px-9 py-6">
            <Button variant="ghost" onClick={() => close(false)}>
              {connected ? "Close" : "Cancel"}
            </Button>
            <Button
              variant="primary"
              disabled={!connected}
              onClick={() => {
                onOpenChange(false);
                if (enr) navigate({ to: "/servers/$id", params: { id: enr.systemId } });
              }}
            >
              Open server
            </Button>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
