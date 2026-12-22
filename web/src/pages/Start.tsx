import { useQueryClient } from "@tanstack/react-query";
import { clsx } from "clsx";
import { ArrowDown, ArrowUp, LayoutGrid, Package, Pencil, Plus, Sparkles, Trash2 } from "lucide-react";
import { type FormEvent, useMemo, useState } from "react";
import { canEdit, canManage, useMe } from "../components/auth";
import { Field, inputClass } from "../components/form";
import { ConfirmDialog, Switch } from "../components/Modal";
import { PageHeader } from "../components/PageHeader";
import { TileEditor } from "../components/start/TileEditor";
import { iconForHint, TileIcon } from "../components/start/TileIcon";
import { Button, Card, CardHeader, EmptyState, ErrorBox, Skeleton, StatusDot } from "../components/ui";
import { t } from "../i18n";
import { api } from "../lib/api";
import { bytes, cpuPct } from "../lib/format";
import { keys, useContainers, useImageUpdates, useIncidents, useMonitors, useStart, useStartSuggestions } from "../lib/queries";
import { hostOf, layout, move, tileLookup, type TileLive } from "../lib/start";
import type { StartGroup, StartPage as StartData, StartSettings, StartTile, TileSuggestion } from "../lib/types";

/** Service tiles with live status from linked monitors and containers. */
/** The start page's tiles. On its own it has a page header; embedded in the
 * dashboard it is a "Services" section with its own edit button. */
export function StartPage({ embedded = false }: { embedded?: boolean } = {}) {
  const q = useStart();
  const me = useMe();
  const containers = useContainers();
  const monitors = useMonitors();
  const incidents = useIncidents("open");
  const updates = useImageUpdates();
  const [editing, setEditing] = useState(false);
  const [tile, setTile] = useState<Partial<StartTile> | null>(null);
  const editor = canEdit(me.data);

  const live = useMemo(
    () => tileLookup({ containers: containers.data, monitors: monitors.data, incidents: incidents.data, updates: updates.data?.items }),
    [containers.data, monitors.data, incidents.data, updates.data],
  );

  const data = q.data;
  const sections = data ? layout(data.groups, data.tiles) : [];
  const title = data?.settings.title || t("start.title");

  const actions =
    editor && data ? (
      <div className="flex gap-3">
        {editing && (
          <Button size={embedded ? "sm" : "md"} onClick={() => setTile({ groupId: 0, public: true })}>
            <Plus size={16} /> {t("start.addTile")}
          </Button>
        )}
        <Button size={embedded ? "sm" : "md"} variant={editing ? "primary" : "secondary"} onClick={() => setEditing(!editing)}>
          {editing ? t("start.done") : (
            <>
              <Pencil size={16} /> {embedded ? t("start.editServices") : t("common.edit")}
            </>
          )}
        </Button>
      </div>
    ) : undefined;

  return (
    <>
      {embedded ? (
        <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
          <h2 className="flex items-center gap-3 text-[20px] font-semibold">
            {t("start.services")}
            {data?.settings.public && <span className="text-[14px] font-normal text-muted"><PublicLink settings={data.settings} /></span>}
          </h2>
          {actions}
        </div>
      ) : (
        <PageHeader title={title} subtitle={data?.settings.public ? <PublicLink settings={data.settings} /> : undefined} primary={actions} />
      )}
      {q.error && <ErrorBox error={q.error} />}
      {!data ? (
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
          {Array.from({ length: 8 }, (_, i) => (
            <Skeleton key={i} className="h-28 rounded-[12px]" />
          ))}
        </div>
      ) : (
        <div className="grid gap-8">
          {editing && <Suggestions data={data} />}
          {data.tiles.length === 0 && !editing && embedded && (
            <Card className="flex flex-wrap items-center justify-between gap-4 px-6 py-5">
              <p className="text-[15px] text-muted">{t("start.emptyExplain")}</p>
              {editor && (
                <Button variant="primary" onClick={() => setEditing(true)}>
                  <Sparkles size={16} /> {t("start.emptyAction")}
                </Button>
              )}
            </Card>
          )}
          {data.tiles.length === 0 && !editing && !embedded && (
            <Card>
              <EmptyState
                icon={<LayoutGrid size={28} />}
                title={t("start.empty")}
                action={
                  editor && (
                    <Button variant="primary" onClick={() => setEditing(true)}>
                      <Sparkles size={16} /> {t("start.emptyAction")}
                    </Button>
                  )
                }
              >
                {t("start.emptyExplain")}
              </EmptyState>
            </Card>
          )}
          {sections.map((s) =>
            s.tiles.length === 0 && !editing ? null : (
              <section key={s.group?.id ?? 0} aria-label={s.group?.name ?? t("start.ungrouped")}>
                {s.group && (
                  <GroupHeader group={s.group} data={data} editing={editing} onAdd={() => setTile({ groupId: s.group!.id, public: true })} />
                )}
                {s.tiles.length === 0 ? (
                  <p className="rounded-[12px] border border-dashed border-border px-6 py-5 text-[15px] text-muted">{t("start.groupEmpty")}</p>
                ) : (
                  <ul className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
                    {s.tiles.map((x, i) => (
                      <li key={x.id}>
                        <Tile
                          tile={x}
                          live={live(x)}
                          editing={editing}
                          onEdit={() => setTile(x)}
                          onMove={(d) => saveOrder(x.groupId, s.tiles, i, d)}
                        />
                      </li>
                    ))}
                  </ul>
                )}
              </section>
            ),
          )}
          {editing && <AddGroup />}
          {editing && canManage(me.data) && <StartSettingsCard settings={data.settings} />}
        </div>
      )}
      {tile && data && <TileEditor tile={tile} groups={data.groups} onClose={() => setTile(null)} />}
    </>
  );
}

function PublicLink({ settings }: { settings: StartSettings }) {
  const href = settings.domain ? `${location.protocol}//${settings.domain}/` : "/home";
  return (
    <a href={href} target="_blank" rel="noreferrer" className="text-link hover:underline">
      {t("start.publicAt", { url: settings.domain || location.host + "/home" })}
    </a>
  );
}

async function saveOrder(groupId: number, tiles: StartTile[], i: number, delta: number) {
  const next = move(tiles, i, delta);
  if (next === tiles) return;
  await api("/api/start/layout", { method: "PUT", body: { groups: [], tiles: next.map((x, pos) => ({ id: x.id, groupId, position: pos })) } });
}

function Tile({ tile, live, editing, onEdit, onMove }: { tile: StartTile; live: TileLive; editing: boolean; onEdit: () => void; onMove: (d: number) => void }) {
  const { monitor, container, incident, update } = live;
  const body = (
    <>
      <div className="flex items-start gap-3">
        <TileIcon icon={tile.icon} name={tile.name} />
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <span className="truncate text-[16px] font-medium">{tile.name}</span>
            {live.level !== "idle" && <StatusDot level={live.level} pulse={live.level === "bad"} />}
          </div>
          <div className="truncate text-sm text-muted">{tile.description || hostOf(tile.url)}</div>
        </div>
      </div>
      {(monitor || container || update || incident) && (
        <div className="mt-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-[13px] text-muted">
          {incident && <span className="font-medium text-bad">{t("start.inIncident")}</span>}
          {monitor && (
            <span className={clsx(monitor.status === "down" && "text-bad")}>
              {t(`start.monitor.${monitor.status}`)}
              {monitor.status === "up" && monitor.lastLatencyMs != null && ` · ${Math.round(monitor.lastLatencyMs)} ms`}
            </span>
          )}
          {container &&
            (container.state === "running" ? (
              <span className="font-mono">
                {cpuPct(container.cpu)} · {bytes(container.mem)}
              </span>
            ) : (
              <span className="text-bad">{container.state}</span>
            ))}
          {update && (
            <span className="inline-flex items-center gap-1 text-warn">
              <Package size={13} /> {t("start.update")}
            </span>
          )}
        </div>
      )}
    </>
  );
  const frame = clsx(
    "block h-full rounded-[12px] border bg-card p-4 transition-colors",
    live.level === "bad" ? "border-bad/60" : "border-border",
    !editing && "hover:border-[#2a2a30] hover:bg-card-hover focus-visible:outline-2 focus-visible:outline-accent",
  );
  if (!editing) {
    return (
      <a href={tile.url} target="_blank" rel="noreferrer" className={frame} title={incident ? incident.title : undefined}>
        {body}
      </a>
    );
  }
  return (
    <div className={frame}>
      {body}
      <div className="mt-3 flex gap-1 border-t border-divider pt-3">
        <Button size="sm" variant="ghost" onClick={onEdit}>
          <Pencil size={14} /> {t("common.edit")}
        </Button>
        <span className="flex-1" />
        <Button size="sm" variant="ghost" onClick={() => onMove(-1)} aria-label={t("start.moveUp", { name: tile.name })}>
          <ArrowUp size={14} />
        </Button>
        <Button size="sm" variant="ghost" onClick={() => onMove(1)} aria-label={t("start.moveDown", { name: tile.name })}>
          <ArrowDown size={14} />
        </Button>
      </div>
    </div>
  );
}

function GroupHeader({ group, data, editing, onAdd }: { group: StartGroup; data: StartData; editing: boolean; onAdd: () => void }) {
  const qc = useQueryClient();
  const [renaming, setRenaming] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [name, setName] = useState(group.name);
  const [err, setErr] = useState("");
  const ordered = [...data.groups].sort((a, b) => a.position - b.position);
  const i = ordered.findIndex((g) => g.id === group.id);

  async function rename(e: FormEvent) {
    e.preventDefault();
    try {
      await api(`/api/start/groups/${group.id}`, { method: "PUT", body: { name } });
      setRenaming(false);
      qc.invalidateQueries({ queryKey: keys.start });
    } catch (e) {
      setErr(e instanceof Error ? e.message : t("auth.failed"));
    }
  }
  async function moveGroup(d: number) {
    const next = move(ordered, i, d);
    if (next === ordered) return;
    await api("/api/start/layout", { method: "PUT", body: { groups: next.map((g) => g.id), tiles: [] } });
  }
  async function remove() {
    await api(`/api/start/groups/${group.id}`, { method: "DELETE" });
    setRemoving(false);
  }

  return (
    <div className="mb-3 flex items-center gap-2">
      {renaming ? (
        <form onSubmit={rename} className="flex items-center gap-2">
          <input className={clsx(inputClass, "h-9")} value={name} onChange={(e) => setName(e.target.value)} aria-label={t("start.groupName")} autoFocus />
          <Button size="sm" type="submit" variant="primary">
            {t("common.save")}
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setRenaming(false)}>
            {t("common.cancel")}
          </Button>
          {err && <span className="text-sm text-bad">{err}</span>}
        </form>
      ) : (
        <h2 className="text-[13px] font-semibold uppercase tracking-wider text-muted">{group.name}</h2>
      )}
      {editing && !renaming && (
        <div className="ml-auto flex gap-1">
          <Button size="sm" variant="ghost" onClick={onAdd}>
            <Plus size={14} /> {t("start.addTile")}
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setRenaming(true)}>
            {t("start.rename")}
          </Button>
          <Button size="sm" variant="ghost" onClick={() => moveGroup(-1)} aria-label={t("start.moveUp", { name: group.name })}>
            <ArrowUp size={14} />
          </Button>
          <Button size="sm" variant="ghost" onClick={() => moveGroup(1)} aria-label={t("start.moveDown", { name: group.name })}>
            <ArrowDown size={14} />
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setRemoving(true)} aria-label={t("start.deleteGroup", { name: group.name })}>
            <Trash2 size={14} />
          </Button>
        </div>
      )}
      <ConfirmDialog
        open={removing}
        onOpenChange={setRemoving}
        title={t("start.deleteGroup", { name: group.name })}
        description={t("start.deleteGroupExplain")}
        confirm={t("common.delete")}
        onConfirm={remove}
      />
    </div>
  );
}

function AddGroup() {
  const [name, setName] = useState("");
  const [err, setErr] = useState("");
  async function add(e: FormEvent) {
    e.preventDefault();
    setErr("");
    try {
      await api("/api/start/groups", { method: "POST", body: { name } });
      setName("");
    } catch (e) {
      setErr(e instanceof Error ? e.message : t("auth.failed"));
    }
  }
  return (
    <form onSubmit={add} className="flex flex-wrap items-end gap-3">
      <Field label={t("start.newGroup")} className="w-72">
        <input className={inputClass} value={name} onChange={(e) => setName(e.target.value)} placeholder={t("start.groupPlaceholder")} />
      </Field>
      <Button type="submit" disabled={!name.trim()}>
        <Plus size={16} /> {t("start.addGroup")}
      </Button>
      {err && <span className="text-sm text-bad">{err}</span>}
    </form>
  );
}

/** Services found from Traefik/Caddy/Homepage labels and published ports. */
function Suggestions({ data }: { data: StartData }) {
  const q = useStartSuggestions(true);
  const [busy, setBusy] = useState<string>("");
  const [err, setErr] = useState("");
  const items = q.data ?? [];

  async function add(s: TileSuggestion) {
    setBusy(s.key);
    setErr("");
    try {
      const icon = await iconForHint(s.iconHint || s.image);
      let groupId = 0;
      if (s.group) {
        const g = data.groups.find((x) => x.name.toLowerCase() === s.group.toLowerCase()) ?? (await api<StartGroup>("/api/start/groups", { method: "POST", body: { name: s.group } }));
        groupId = g.id;
      }
      await api("/api/start/tiles", {
        method: "POST",
        body: {
          name: s.name,
          url: s.url,
          description: s.description,
          icon,
          groupId,
          systemId: s.systemId,
          containerName: s.containerName,
          monitorId: s.monitorId,
          public: true,
        },
      });
    } catch (e) {
      setErr(e instanceof Error ? e.message : t("auth.failed"));
    } finally {
      setBusy("");
    }
  }

  if (q.isLoading) return <Skeleton className="h-24 rounded-[12px]" />;
  if (items.length === 0) return null;
  return (
    <Card>
      <CardHeader title={t("start.suggestions")} right={t("start.suggestionsCount", { count: items.length })} />
      <p className="-mt-1 px-6 pb-3 text-[15px] text-muted">{t("start.suggestionsExplain")}</p>
      {err && (
        <div className="px-6 pb-3">
          <ErrorBox error={new Error(err)} />
        </div>
      )}
      <ul className="divide-y divide-divider border-t border-divider">
        {items.map((s) => (
          <li key={s.key} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-6 py-3">
            <span className="font-medium">{s.name}</span>
            <span className="min-w-0 flex-1 truncate font-mono text-sm text-link">{s.url}</span>
            <span className="text-sm text-muted">{s.reason}</span>
            <Button size="sm" onClick={() => add(s)} disabled={!!busy}>
              {busy === s.key ? t("common.saving") : t("start.add")}
            </Button>
          </li>
        ))}
      </ul>
    </Card>
  );
}

/** Public view and its host name (admins). */
function StartSettingsCard({ settings }: { settings: StartSettings }) {
  const qc = useQueryClient();
  const [form, setForm] = useState(settings);
  const [state, setState] = useState<"idle" | "saving" | "saved">("idle");
  const [err, setErr] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    setState("saving");
    setErr("");
    try {
      await api("/api/start/settings", { method: "PUT", body: form });
      qc.invalidateQueries({ queryKey: keys.start });
      setState("saved");
      setTimeout(() => setState("idle"), 2500);
    } catch (e) {
      setErr(e instanceof Error ? e.message : t("auth.failed"));
      setState("idle");
    }
  }
  return (
    <Card>
      <CardHeader title={t("start.settings")} />
      <form onSubmit={save} className="grid gap-5 px-6 pb-6">
        <Field label={t("start.pageTitle")} className="max-w-md">
          <input className={inputClass} value={form.title} onChange={(e) => setForm({ ...form, title: e.target.value })} placeholder={t("start.title")} />
        </Field>
        <Switch checked={form.public} onChange={(v) => setForm({ ...form, public: v, domain: v ? form.domain : "" })} label={t("start.public")} hint={t("start.publicHint")} />
        {form.public && (
          <Field label={t("start.domain")} hint={t("start.domainHint")} className="max-w-md">
            <input className={inputClass} value={form.domain} onChange={(e) => setForm({ ...form, domain: e.target.value })} placeholder="home.example.com" />
          </Field>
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
    </Card>
  );
}
