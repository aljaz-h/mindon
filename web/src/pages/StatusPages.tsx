import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { clsx } from "clsx";
import { ArrowDown, ArrowUp, ExternalLink, Globe, Plus, Trash2, X } from "lucide-react";
import { useEffect, useState } from "react";
import { canEdit, useMe } from "../components/auth";
import { Check, Field, inputClass, textareaClass } from "../components/form";
import { ConfirmDialog, Modal } from "../components/Modal";
import { MonitorStatusDot } from "../components/monitors/bits";
import { PageHeader } from "../components/PageHeader";
import { Button, Card, CardHeader, EmptyState, ErrorBox, Pill, Skeleton } from "../components/ui";
import { api } from "../lib/api";
import { dateTime, timeAgo } from "../lib/format";
import { useNow } from "../lib/hooks";
import { keys, useMonitors, useStatusPage, useStatusPages } from "../lib/queries";
import type { StatusIncident, StatusPage } from "../lib/types";

export const incidentLabels: Record<StatusIncident["status"], string> = {
  investigating: "Investigating",
  identified: "Identified",
  monitoring: "Monitoring",
  resolved: "Resolved",
};

export function incidentTone(s: StatusIncident["status"]) {
  return s === "resolved" ? "ok" : s === "monitoring" ? "info" : s === "identified" ? "warn" : "bad";
}

export function StatusPagesPage() {
  const me = useMe();
  const editor = canEdit(me.data);
  const pages = useStatusPages();
  const [creating, setCreating] = useState(false);
  return (
    <>
      <PageHeader
        title="Status pages"
        subtitle="Public pages with uptime bars and incident posts"
        primary={
          editor && (
            <Button variant="primary" className="h-12 px-5 text-[16px]" onClick={() => setCreating(true)}>
              <Plus size={18} /> New status page
            </Button>
          )
        }
      />
      {pages.error ? (
        <ErrorBox error={pages.error} />
      ) : !pages.data ? (
        <Card className="space-y-3 p-5">
          <Skeleton className="h-12" />
          <Skeleton className="h-12" />
        </Card>
      ) : pages.data.length === 0 ? (
        <Card>
          <EmptyState
            icon={<Globe size={28} />}
            title="No status pages yet"
            action={
              editor && (
                <Button variant="primary" onClick={() => setCreating(true)}>
                  <Plus size={16} /> Create a status page
                </Button>
              )
            }
          >
            Pick the monitors your users care about. They see 90 days of uptime and your incident updates, never your URLs or error messages.
          </EmptyState>
        </Card>
      ) : (
        <Card>
          <ul>
            {pages.data.map((p) => (
              <li key={p.id} className="flex flex-wrap items-center gap-4 border-t border-divider px-5 py-4 first:border-t-0">
                <div className="min-w-0 flex-1">
                  <Link to="/status-pages/$id" params={{ id: String(p.id) }} className="font-medium hover:underline">
                    {p.title}
                  </Link>
                  <p className="text-sm text-muted">
                    /status/{p.slug}
                    {p.customDomain && ` · ${p.customDomain}`} · {p.groups.reduce((n, g) => n + g.monitors.length, 0)} monitors
                  </p>
                </div>
                <Pill tone={p.published ? "ok" : "neutral"}>{p.published ? "Published" : "Draft"}</Pill>
                <a href={`/status/${p.slug}`} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1.5 text-[15px] text-link hover:underline">
                  View <ExternalLink size={14} />
                </a>
              </li>
            ))}
          </ul>
        </Card>
      )}
      {creating && <CreateDialog onClose={() => setCreating(false)} />}
    </>
  );
}

function slugify(s: string) {
  return s
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 63);
}

function CreateDialog({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const monitors = useMonitors();
  const [title, setTitle] = useState("");
  const [slug, setSlug] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title="New status page">
      <form
        className="mt-5 space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          setError("");
          try {
            // Start with every monitor in its own group so the page isn't empty.
            const groups = new Map<string, number[]>();
            for (const m of monitors.data ?? []) groups.set(m.group || "Services", [...(groups.get(m.group || "Services") ?? []), m.id]);
            const p = await api<StatusPage>("/api/status-pages", {
              method: "POST",
              body: { title: title.trim(), slug: slug || slugify(title), theme: "auto", published: false, groups: [...groups].map(([name, ids]) => ({ name, monitors: ids })) },
            });
            qc.invalidateQueries({ queryKey: keys.statusPages });
            navigate({ to: "/status-pages/$id", params: { id: String(p.id) } });
          } catch (err) {
            setError(err instanceof Error ? err.message : "Could not create");
            setBusy(false);
          }
        }}
      >
        <Field label="Title">
          <input className={inputClass} value={title} onChange={(e) => setTitle(e.target.value)} placeholder="Example Inc. status" required maxLength={100} autoFocus />
        </Field>
        <Field label="Address" hint={`Served at /status/${slug || slugify(title) || "…"}`}>
          <input className={inputClass} value={slug} onChange={(e) => setSlug(slugify(e.target.value))} placeholder={slugify(title) || "status"} />
        </Field>
        {error && (
          <p role="alert" className="text-sm text-bad">
            {error}
          </p>
        )}
        <div className="flex justify-end gap-3 pt-2">
          <Button type="button" variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" disabled={busy || !title.trim()}>
            {busy ? "Creating…" : "Create draft"}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

export function StatusPageEditor() {
  const { id } = useParams({ from: "/status-pages/$id" });
  const q = useStatusPage(Number(id));
  if (q.error) return <ErrorBox error={q.error} />;
  if (!q.data) {
    return (
      <div className="space-y-6" aria-busy="true">
        <Skeleton className="h-16 w-1/2" />
        <Skeleton className="h-80" />
      </div>
    );
  }
  return <Editor key={q.data.page.id} page={q.data.page} incidents={q.data.incidents ?? []} />;
}

function Editor({ page, incidents }: { page: StatusPage; incidents: StatusIncident[] }) {
  const me = useMe();
  const editor = canEdit(me.data);
  const qc = useQueryClient();
  const navigate = useNavigate();
  const monitors = useMonitors();
  const [p, setP] = useState(page);
  const [saved, setSaved] = useState(true);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [confirmDelete, setConfirmDelete] = useState(false);
  useEffect(() => setSaved(JSON.stringify(p) === JSON.stringify(page)), [p, page]);
  const set = (patch: Partial<StatusPage>) => setP((x) => ({ ...x, ...patch }));
  const setGroup = (i: number, patch: Partial<StatusPage["groups"][number]>) => set({ groups: p.groups.map((g, j) => (j === i ? { ...g, ...patch } : g)) });
  const used = new Set(p.groups.flatMap((g) => g.monitors));
  const byId = new Map((monitors.data ?? []).map((m) => [m.id, m]));

  async function save() {
    setBusy("save");
    setError("");
    try {
      const out = await api<StatusPage>(`/api/status-pages/${p.id}`, { method: "PUT", body: p });
      qc.setQueryData(keys.statusPage(p.id), (old: { page: StatusPage; incidents: StatusIncident[] } | undefined) => old && { ...old, page: out });
      qc.invalidateQueries({ queryKey: keys.statusPages });
      setP(out);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not save");
    } finally {
      setBusy("");
    }
  }

  return (
    <>
      <PageHeader
        breadcrumb={
          <Link to="/status-pages" className="hover:text-text">
            Status pages
          </Link>
        }
        title={page.title}
        subtitle={
          <span className="flex items-center gap-2">
            <Pill tone={page.published ? "ok" : "neutral"}>{page.published ? "Published" : "Draft"}</Pill>
            <a href={`/status/${page.slug}`} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1.5 text-link hover:underline">
              /status/{page.slug} <ExternalLink size={14} />
            </a>
          </span>
        }
        primary={
          editor && (
            <div className="flex gap-2">
              <Button className="h-12" variant="ghost" aria-label="Delete status page" onClick={() => setConfirmDelete(true)}>
                <Trash2 size={16} />
              </Button>
              <Button className="h-12 px-5" variant="primary" disabled={saved || !!busy} onClick={save}>
                {busy === "save" ? "Saving…" : saved ? "Saved" : "Save changes"}
              </Button>
            </div>
          )
        }
      />
      {error && (
        <p role="alert" className="mb-4 text-sm text-bad">
          {error}
        </p>
      )}
      <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
        <div className="space-y-6">
          <Card>
            <CardHeader title="Page" />
            <fieldset disabled={!editor} className="grid gap-4 px-5 pb-5 sm:grid-cols-2">
              <Field label="Title">
                <input className={inputClass} value={p.title} onChange={(e) => set({ title: e.target.value })} maxLength={100} />
              </Field>
              <Field label="Address" hint={`/status/${p.slug}`}>
                <input className={inputClass} value={p.slug} onChange={(e) => set({ slug: slugify(e.target.value) })} />
              </Field>
              <Field label="Description (optional)" className="sm:col-span-2">
                <textarea className={clsx(textareaClass, "font-sans text-[15px]")} rows={2} value={p.description} onChange={(e) => set({ description: e.target.value })} maxLength={2000} />
              </Field>
              <Field label="Theme">
                <select className={inputClass} value={p.theme} onChange={(e) => set({ theme: e.target.value as StatusPage["theme"] })}>
                  <option value="auto">Follow the visitor's system</option>
                  <option value="light">Light</option>
                  <option value="dark">Dark</option>
                </select>
              </Field>
              <Field label="Custom domain (optional)" hint="Point the domain at Mindon (or your proxy) and it serves this page on /">
                <input className={inputClass} value={p.customDomain} onChange={(e) => set({ customDomain: e.target.value.trim().toLowerCase() })} placeholder="status.example.com" />
              </Field>
              <div className="sm:col-span-2">
                <Check checked={p.published} onChange={(v) => set({ published: v })}>
                  Published: anyone with the link can see it
                </Check>
              </div>
            </fieldset>
          </Card>

          <Card>
            <CardHeader
              title="Monitors"
              right={
                editor && (
                  <Button size="sm" onClick={() => set({ groups: [...p.groups, { name: "New group", monitors: [] }] })}>
                    <Plus size={14} /> Add group
                  </Button>
                )
              }
            />
            <div className="space-y-4 px-5 pb-5">
              {p.groups.length === 0 && <p className="text-muted">Add a group, then pick the monitors to show in it.</p>}
              {p.groups.map((g, i) => (
                <div key={i} className="rounded-lg border border-border p-4">
                  <div className="mb-3 flex items-center gap-2">
                    <label className="sr-only" htmlFor={`g${i}`}>
                      Group name
                    </label>
                    <input id={`g${i}`} disabled={!editor} className={clsx(inputClass, "h-10 font-medium")} value={g.name} onChange={(e) => setGroup(i, { name: e.target.value })} />
                    {editor && (
                      <>
                        <Button size="sm" variant="ghost" aria-label="Move group up" disabled={i === 0} onClick={() => set({ groups: move(p.groups, i, -1) })}>
                          <ArrowUp size={15} />
                        </Button>
                        <Button size="sm" variant="ghost" aria-label="Move group down" disabled={i === p.groups.length - 1} onClick={() => set({ groups: move(p.groups, i, 1) })}>
                          <ArrowDown size={15} />
                        </Button>
                        <Button size="sm" variant="ghost" aria-label={`Remove group ${g.name}`} onClick={() => set({ groups: p.groups.filter((_, j) => j !== i) })}>
                          <Trash2 size={15} />
                        </Button>
                      </>
                    )}
                  </div>
                  <ul className="space-y-1.5">
                    {g.monitors.map((mid) => {
                      const m = byId.get(mid);
                      return (
                        <li key={mid} className="flex items-center gap-3 text-[15px]">
                          {m ? <MonitorStatusDot status={m.status} /> : <span className="size-2.5" />}
                          <span className="flex-1 truncate">{m?.name ?? `Deleted monitor #${mid}`}</span>
                          {editor && (
                            <Button size="sm" variant="ghost" aria-label={`Remove ${m?.name ?? mid}`} onClick={() => setGroup(i, { monitors: g.monitors.filter((x) => x !== mid) })}>
                              <X size={14} />
                            </Button>
                          )}
                        </li>
                      );
                    })}
                  </ul>
                  {editor && (
                    <select
                      aria-label={`Add a monitor to ${g.name}`}
                      className={clsx(inputClass, "mt-3 h-10 text-muted")}
                      value=""
                      onChange={(e) => e.target.value && setGroup(i, { monitors: [...g.monitors, Number(e.target.value)] })}
                    >
                      <option value="">Add a monitor…</option>
                      {(monitors.data ?? [])
                        .filter((m) => !used.has(m.id))
                        .map((m) => (
                          <option key={m.id} value={m.id}>
                            {m.name}
                          </option>
                        ))}
                    </select>
                  )}
                </div>
              ))}
            </div>
          </Card>
        </div>
        <IncidentsCard pageId={page.id} incidents={incidents} editor={editor} />
      </div>
      <ConfirmDialog
        open={confirmDelete}
        onOpenChange={setConfirmDelete}
        title={`Delete ${page.title}?`}
        description="The public page and its incident posts go away. Monitors are kept."
        confirm="Delete page"
        busy={busy === "delete"}
        onConfirm={async () => {
          setBusy("delete");
          await api(`/api/status-pages/${page.id}`, { method: "DELETE" }).catch(() => {});
          qc.invalidateQueries({ queryKey: keys.statusPages });
          navigate({ to: "/status-pages" });
        }}
      />
    </>
  );
}

function move<T>(list: T[], i: number, d: number): T[] {
  const out = [...list];
  [out[i], out[i + d]] = [out[i + d], out[i]];
  return out;
}

function IncidentsCard({ pageId, incidents, editor }: { pageId: number; incidents: StatusIncident[]; editor: boolean }) {
  const [editing, setEditing] = useState<Partial<StatusIncident> | null>(null);
  const now = useNow(30_000);
  return (
    <Card className="self-start">
      <CardHeader
        title="Incidents"
        right={
          editor && (
            <Button size="sm" onClick={() => setEditing({ status: "investigating" })}>
              <Plus size={14} /> Post incident
            </Button>
          )
        }
      />
      {incidents.length === 0 ? (
        <EmptyState title="No incidents posted">When something breaks, post what you know. Visitors see the latest update on top.</EmptyState>
      ) : (
        <ul className="pb-2">
          {incidents.map((i) => (
            <li key={i.id} className="border-t border-divider px-5 py-4">
              <div className="flex items-start gap-3">
                <Pill tone={incidentTone(i.status)}>{incidentLabels[i.status]}</Pill>
                <div className="min-w-0 flex-1">
                  <p className="font-medium">{i.title}</p>
                  {i.body && <p className="mt-1 whitespace-pre-wrap text-[15px] text-muted">{i.body}</p>}
                  <p className="mt-1 text-sm text-muted" title={dateTime(i.updatedAt)}>
                    Posted {timeAgo(i.createdAt, now)}
                    {i.updatedAt > i.createdAt + 1000 && ` · updated ${timeAgo(i.updatedAt, now)}`}
                  </p>
                </div>
                {editor && (
                  <Button size="sm" variant="ghost" onClick={() => setEditing(i)}>
                    Update
                  </Button>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}
      {editing && <IncidentDialog pageId={pageId} initial={editing} onClose={() => setEditing(null)} />}
    </Card>
  );
}

function IncidentDialog({ pageId, initial, onClose }: { pageId: number; initial: Partial<StatusIncident>; onClose: () => void }) {
  const qc = useQueryClient();
  const [title, setTitle] = useState(initial.title ?? "");
  const [body, setBody] = useState(initial.body ?? "");
  const [status, setStatus] = useState<StatusIncident["status"]>(initial.status ?? "investigating");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function run(fn: () => Promise<unknown>) {
    setBusy(true);
    setError("");
    try {
      await fn();
      qc.invalidateQueries({ queryKey: keys.statusPage(pageId) });
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not save");
      setBusy(false);
    }
  }
  const base = `/api/status-pages/${pageId}/incidents`;
  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title={initial.id ? "Update incident" : "Post an incident"}>
      <form
        className="mt-5 space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          run(() => api(initial.id ? `${base}/${initial.id}` : base, { method: initial.id ? "PUT" : "POST", body: { title, body, status } }));
        }}
      >
        <Field label="Title">
          <input className={inputClass} value={title} onChange={(e) => setTitle(e.target.value)} placeholder="Website is slow to load" required maxLength={200} autoFocus />
        </Field>
        <div className="flex flex-col gap-1.5">
          <span className="text-[15px]">Status</span>
          <div role="radiogroup" aria-label="Status" className="flex flex-wrap gap-2">
            {(Object.keys(incidentLabels) as StatusIncident["status"][]).map((s) => (
              <button
                key={s}
                type="button"
                role="radio"
                aria-checked={status === s}
                onClick={() => setStatus(s)}
                className={clsx("h-9 rounded-lg border px-3 text-[14px]", status === s ? "border-accent/60 bg-accent/15 text-link" : "border-border text-muted hover:text-text")}
              >
                {incidentLabels[s]}
              </button>
            ))}
          </div>
        </div>
        <Field label="Message" hint="Shown publicly. Plain text.">
          <textarea className={clsx(textareaClass, "font-sans text-[15px]")} rows={5} value={body} onChange={(e) => setBody(e.target.value)} maxLength={10000} placeholder="We're looking into it." />
        </Field>
        {error && (
          <p role="alert" className="text-sm text-bad">
            {error}
          </p>
        )}
        <div className="flex gap-3 pt-2">
          {initial.id && (
            <Button type="button" variant="ghost" className="text-bad" disabled={busy} onClick={() => run(() => api(`${base}/${initial.id}`, { method: "DELETE" }))}>
              Delete
            </Button>
          )}
          <Button type="button" variant="ghost" className="ml-auto" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" disabled={busy || !title.trim()}>
            {busy ? "Saving…" : initial.id ? "Update" : "Post"}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
