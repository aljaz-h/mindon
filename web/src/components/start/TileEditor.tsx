import { useQueryClient } from "@tanstack/react-query";
import { clsx } from "clsx";
import { Globe, Upload } from "lucide-react";
import { type ChangeEvent, type FormEvent, useMemo, useState } from "react";
import { t } from "../../i18n";
import { api } from "../../lib/api";
import { keys, useContainers, useMonitors } from "../../lib/queries";
import type { StartGroup, StartTile } from "../../lib/types";
import { Check, Field, inputClass } from "../form";
import { ConfirmDialog, Modal } from "../Modal";
import { Button, ErrorBox } from "../ui";
import { BrandGlyph, iconForHint, TileIcon, useBrandIcons } from "./TileIcon";

/** Add or edit a tile: link, description, what it's linked to and its icon. */
export function TileEditor({ tile, groups, onClose }: { tile: Partial<StartTile>; groups: StartGroup[]; onClose: () => void }) {
  const qc = useQueryClient();
  const containers = useContainers();
  const monitors = useMonitors();
  const [form, setForm] = useState({
    name: tile.name ?? "",
    url: tile.url ?? "",
    description: tile.description ?? "",
    icon: tile.icon ?? "",
    groupId: tile.groupId ?? 0,
    link: tile.containerName ? `${tile.systemId}/${tile.containerName}` : "",
    monitorId: tile.monitorId ?? 0,
    public: tile.public ?? true,
  });
  const [busy, setBusy] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [err, setErr] = useState("");
  const set = (patch: Partial<typeof form>) => setForm((f) => ({ ...f, ...patch }));

  const containerOptions = useMemo(
    () => [...(containers.data ?? [])].sort((a, b) => a.systemName.localeCompare(b.systemName) || a.name.localeCompare(b.name)),
    [containers.data],
  );

  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setErr("");
    const [systemId, ...rest] = form.link ? form.link.split("/") : [""];
    const body = {
      name: form.name,
      url: form.url,
      description: form.description,
      icon: form.icon,
      groupId: form.groupId,
      systemId: form.link ? systemId : "",
      containerName: rest.join("/"),
      monitorId: form.monitorId,
      public: form.public,
    };
    try {
      await api(tile.id ? `/api/start/tiles/${tile.id}` : "/api/start/tiles", { method: tile.id ? "PUT" : "POST", body });
      qc.invalidateQueries({ queryKey: keys.start });
      onClose();
    } catch (e) {
      setErr(e instanceof Error ? e.message : t("auth.failed"));
    } finally {
      setBusy(false);
    }
  }

  async function remove() {
    try {
      await api(`/api/start/tiles/${tile.id}`, { method: "DELETE" });
      qc.invalidateQueries({ queryKey: keys.start });
      onClose();
    } catch (e) {
      setErr(e instanceof Error ? e.message : t("auth.failed"));
    }
  }

  async function linkContainer(link: string) {
    set({ link });
    const c = containers.data?.find((x) => `${x.systemId}/${x.name}` === link);
    if (c && !form.icon) set({ icon: await iconForHint(c.image) });
  }

  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title={tile.id ? tile.name : t("start.addTile")} size="md">
      <form onSubmit={save} className="mt-5 grid gap-4">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t("start.name")}>
            <input className={inputClass} value={form.name} onChange={(e) => set({ name: e.target.value })} required maxLength={80} autoFocus={!tile.id} />
          </Field>
          <Field label={t("start.url")}>
            <input className={inputClass} type="url" value={form.url} onChange={(e) => set({ url: e.target.value })} required placeholder="https://" />
          </Field>
        </div>
        <Field label={t("start.description")}>
          <input className={inputClass} value={form.description} onChange={(e) => set({ description: e.target.value })} maxLength={200} />
        </Field>
        <div className="grid gap-4 sm:grid-cols-3">
          <Field label={t("start.group")}>
            <select className={inputClass} value={form.groupId} onChange={(e) => set({ groupId: Number(e.target.value) })}>
              <option value={0}>{t("start.noGroup")}</option>
              {groups.map((g) => (
                <option key={g.id} value={g.id}>
                  {g.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label={t("start.container")}>
            <select className={inputClass} value={form.link} onChange={(e) => linkContainer(e.target.value)}>
              <option value="">{t("start.none")}</option>
              {containerOptions.map((c) => (
                <option key={c.id} value={`${c.systemId}/${c.name}`}>
                  {c.systemName} / {c.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label={t("start.monitor")}>
            <select className={inputClass} value={form.monitorId} onChange={(e) => set({ monitorId: Number(e.target.value) })}>
              <option value={0}>{t("start.none")}</option>
              {monitors.data?.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.name}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <IconPicker icon={form.icon} name={form.name || "?"} url={form.url} hint={form.name} onChange={(icon) => set({ icon })} />
        <Check checked={form.public} onChange={(v) => set({ public: v })}>
          {t("start.tilePublic")}
        </Check>
        {err && <ErrorBox error={new Error(err)} />}
        <div className="mt-2 flex flex-wrap items-center gap-3">
          {tile.id && (
            <Button variant="ghost" className="text-bad" onClick={() => setRemoving(true)}>
              {t("start.deleteTile")}
            </Button>
          )}
          <span className="flex-1" />
          <Button variant="ghost" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" variant="primary" disabled={busy}>
            {busy ? t("common.saving") : t("common.save")}
          </Button>
        </div>
      </form>
      <ConfirmDialog
        open={removing}
        onOpenChange={setRemoving}
        title={t("start.deleteTile")}
        description={tile.name ?? ""}
        confirm={t("common.delete")}
        onConfirm={remove}
      />
    </Modal>
  );
}

/** Bundled icons (searchable), the site's favicon, an upload, or a letter. */
function IconPicker({ icon, name, url, hint, onChange }: { icon: string; name: string; url: string; hint: string; onChange: (icon: string) => void }) {
  const brands = useBrandIcons();
  const [search, setSearch] = useState("");
  const [busy, setBusy] = useState("");
  const [err, setErr] = useState("");

  const matches = useMemo(() => {
    if (!brands) return [];
    const q = (search || hint).toLowerCase().replace(/[^a-z0-9]/g, "");
    const all = Object.entries(brands);
    const hits = q ? all.filter(([slug, b]) => slug.includes(q) || b.t.toLowerCase().replace(/[^a-z0-9]/g, "").includes(q)) : [];
    return (hits.length ? hits : search ? [] : all).slice(0, 48);
  }, [brands, search, hint]);

  async function fetchFavicon() {
    setBusy("fetch");
    setErr("");
    try {
      const r = await api<{ icon: string }>("/api/start/icons/fetch", { method: "POST", body: { url } });
      onChange(r.icon);
    } catch (e) {
      setErr(e instanceof Error ? e.message : t("auth.failed"));
    } finally {
      setBusy("");
    }
  }

  async function upload(e: ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (!file) return;
    if (file.size > 256 * 1024) {
      setErr(t("start.iconTooBig"));
      return;
    }
    setBusy("upload");
    setErr("");
    try {
      const data = await new Promise<string>((ok, fail) => {
        const r = new FileReader();
        r.onload = () => ok(String(r.result));
        r.onerror = () => fail(r.error);
        r.readAsDataURL(file);
      });
      const res = await api<{ icon: string }>("/api/start/icons", { method: "POST", body: { data } });
      onChange(res.icon);
    } catch (e) {
      setErr(e instanceof Error ? e.message : t("auth.failed"));
    } finally {
      setBusy("");
    }
  }

  return (
    <fieldset className="grid gap-3 rounded-lg border border-border p-4">
      <legend className="px-1 text-[15px]">{t("start.icon")}</legend>
      <div className="flex flex-wrap items-center gap-3">
        <TileIcon icon={icon} name={name} size={44} />
        <Button size="sm" onClick={fetchFavicon} disabled={!url || !!busy}>
          <Globe size={14} /> {busy === "fetch" ? t("start.fetching") : t("start.fetchFavicon")}
        </Button>
        <label className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg border border-border bg-[#18181b] px-3 text-sm hover:bg-[#202024] focus-within:outline-2 focus-within:outline-accent">
          <Upload size={14} /> {busy === "upload" ? t("common.saving") : t("start.upload")}
          <input type="file" accept="image/png,image/jpeg,image/gif,image/webp,image/svg+xml,image/x-icon,.ico" className="sr-only" onChange={upload} />
        </label>
        <Button size="sm" variant="ghost" onClick={() => onChange("")} disabled={!icon}>
          {t("start.letter")}
        </Button>
      </div>
      <input className={inputClass} value={search} onChange={(e) => setSearch(e.target.value)} placeholder={t("start.searchIcons")} aria-label={t("start.searchIcons")} />
      <div className="grid max-h-48 grid-cols-[repeat(auto-fill,minmax(40px,1fr))] gap-2 overflow-y-auto" role="listbox" aria-label={t("start.icon")}>
        {matches.map(([slug, b]) => (
          <button
            key={slug}
            type="button"
            role="option"
            aria-selected={icon === "si:" + slug}
            title={b.t}
            aria-label={b.t}
            onClick={() => onChange("si:" + slug)}
            className={clsx("rounded-lg p-0.5", icon === "si:" + slug ? "outline-2 outline-accent" : "hover:outline hover:outline-border")}
          >
            <BrandGlyph icon={b} size={36} />
          </button>
        ))}
        {brands && matches.length === 0 && <p className="col-span-full text-sm text-muted">{t("start.noIcons")}</p>}
      </div>
      {err && <p className="text-sm text-bad" role="alert">{err}</p>}
    </fieldset>
  );
}
