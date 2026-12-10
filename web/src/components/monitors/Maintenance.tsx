import { useQueryClient } from "@tanstack/react-query";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { type FormEvent, useState } from "react";
import { api } from "../../lib/api";
import { dateTime } from "../../lib/format";
import { keys, useMaintenance, useMonitors } from "../../lib/queries";
import type { MaintenanceWindow } from "../../lib/types";
import { canEdit, useMe } from "../auth";
import { Check, Field, inputClass } from "../form";
import { Modal } from "../Modal";
import { Button, EmptyState, Pill } from "../ui";

/** Whether a window covers `at`, mirroring the hub's rule. */
export function maintenanceActive(w: MaintenanceWindow, at = Date.now()) {
  if (at < w.startsAt) return false;
  const dur = w.endsAt - w.startsAt;
  const period = w.recurrence === "daily" ? 86_400_000 : w.recurrence === "weekly" ? 7 * 86_400_000 : 0;
  return period ? (at - w.startsAt) % period < dur : at < w.endsAt;
}

function toLocalInput(ms: number) {
  const d = new Date(ms - new Date(ms).getTimezoneOffset() * 60_000);
  return d.toISOString().slice(0, 16);
}

/** Lists maintenance windows and edits them. */
export function MaintenanceDialog({ onClose }: { onClose: () => void }) {
  const me = useMe();
  const qc = useQueryClient();
  const list = useMaintenance();
  const monitors = useMonitors();
  const [editing, setEditing] = useState<Partial<MaintenanceWindow> | null>(null);
  const editor = canEdit(me.data);
  const names = new Map((monitors.data ?? []).map((m) => [m.id, m.name]));

  if (editing) {
    return <MaintenanceForm initial={editing} onDone={() => setEditing(null)} />;
  }
  const windows = list.data ?? [];
  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title="Maintenance windows" description="During a window, checks keep running but nothing is sent and the time doesn't count against uptime." size="md">
      <div className="mt-5">
        {windows.length === 0 ? (
          <EmptyState title="No maintenance planned">Plan one before upgrades or reboots so nobody gets woken up.</EmptyState>
        ) : (
          <ul className="divide-y divide-divider rounded-lg border border-border">
            {windows.map((w) => (
              <li key={w.id} className="flex items-center gap-3 px-4 py-3">
                <div className="min-w-0 flex-1">
                  <p className="font-medium">
                    {w.name} {maintenanceActive(w) && <Pill tone="info">active</Pill>}
                  </p>
                  <p className="text-sm text-muted">
                    {dateTime(w.startsAt)} – {dateTime(w.endsAt)}
                    {w.recurrence !== "none" && `, repeats ${w.recurrence}`} · {w.monitors.length ? w.monitors.map((id) => names.get(id) ?? "deleted").join(", ") : "all monitors"}
                  </p>
                </div>
                {editor && (
                  <>
                    <Button size="sm" aria-label={`Edit ${w.name}`} onClick={() => setEditing(w)}>
                      <Pencil size={15} />
                    </Button>
                    <Button
                      size="sm"
                      aria-label={`Delete ${w.name}`}
                      onClick={async () => {
                        await api(`/api/maintenance/${w.id}`, { method: "DELETE" }).catch(() => {});
                        qc.invalidateQueries({ queryKey: keys.maintenance });
                      }}
                    >
                      <Trash2 size={15} />
                    </Button>
                  </>
                )}
              </li>
            ))}
          </ul>
        )}
        <div className="mt-5 flex justify-end gap-2">
          <Button onClick={onClose}>Close</Button>
          {editor && (
            <Button variant="primary" onClick={() => setEditing({ recurrence: "none", monitors: [], startsAt: Date.now(), endsAt: Date.now() + 3_600_000 })}>
              <Plus size={15} /> Plan maintenance
            </Button>
          )}
        </div>
      </div>
    </Modal>
  );
}

function MaintenanceForm({ initial, onDone }: { initial: Partial<MaintenanceWindow>; onDone: () => void }) {
  const qc = useQueryClient();
  const monitors = useMonitors();
  const [name, setName] = useState(initial.name ?? "");
  const [start, setStart] = useState(toLocalInput(initial.startsAt ?? Date.now()));
  const [end, setEnd] = useState(toLocalInput(initial.endsAt ?? Date.now() + 3_600_000));
  const [recurrence, setRecurrence] = useState(initial.recurrence ?? "none");
  const [all, setAll] = useState((initial.monitors ?? []).length === 0);
  const [chosen, setChosen] = useState<number[]>(initial.monitors ?? []);
  const [error, setError] = useState("");

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError("");
    try {
      await api(initial.id ? `/api/maintenance/${initial.id}` : "/api/maintenance", {
        method: initial.id ? "PUT" : "POST",
        body: { name, startsAt: new Date(start).getTime(), endsAt: new Date(end).getTime(), recurrence, monitors: all ? [] : chosen },
      });
      qc.invalidateQueries({ queryKey: keys.maintenance });
      onDone();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save");
    }
  }

  return (
    <Modal open onOpenChange={(o) => !o && onDone()} title={initial.id ? "Edit maintenance" : "Plan maintenance"} description="Times are in your browser's time zone." size="md">
      <form onSubmit={submit} className="mt-5 grid gap-4">
        <Field label="Name">
          <input autoFocus required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} placeholder="NAS upgrade" className={inputClass} />
        </Field>
        <div className="grid gap-4 sm:grid-cols-3">
          <Field label="Starts">
            <input type="datetime-local" required value={start} onChange={(e) => setStart(e.target.value)} className={inputClass} />
          </Field>
          <Field label="Ends">
            <input type="datetime-local" required value={end} onChange={(e) => setEnd(e.target.value)} className={inputClass} />
          </Field>
          <Field label="Repeat">
            <select value={recurrence} onChange={(e) => setRecurrence(e.target.value as MaintenanceWindow["recurrence"])} className={inputClass}>
              <option value="none">Once</option>
              <option value="daily">Every day</option>
              <option value="weekly">Every week</option>
            </select>
          </Field>
        </div>
        <fieldset className="grid gap-2">
          <legend className="mb-1 text-[15px]">Monitors</legend>
          <Check checked={all} onChange={setAll}>
            All monitors
          </Check>
          {!all && (
            <div className="grid max-h-48 gap-2 overflow-y-auto rounded-lg border border-border p-3 sm:grid-cols-2">
              {(monitors.data ?? []).map((m) => (
                <Check key={m.id} checked={chosen.includes(m.id)} onChange={(v) => setChosen((c) => (v ? [...c, m.id] : c.filter((x) => x !== m.id)))}>
                  {m.name}
                </Check>
              ))}
            </div>
          )}
        </fieldset>
        <div className="flex items-center justify-between gap-3">
          <p role="alert" className="text-sm text-bad">
            {error}
          </p>
          <div className="flex gap-2">
            <Button type="button" onClick={onDone}>
              Back
            </Button>
            <Button type="submit" variant="primary">
              Save window
            </Button>
          </div>
        </div>
      </form>
    </Modal>
  );
}
