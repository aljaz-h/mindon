// How log lines look, per browser: shared by every log pane on the page.
import { useSyncExternalStore } from "react";

export interface LogPrefs {
  fontSize: "sm" | "md" | "lg";
  /** Wrap long lines instead of scrolling sideways. */
  wrap: boolean;
  timestamps: boolean;
  /** Show the date as well as the time. */
  showDate: boolean;
  /** Tighter rows, so more lines fit. */
  compact: boolean;
  /** Tint error rows (the level is always coloured). */
  highlightErrors: boolean;
  /** Lines in a row that say the same thing show once, with a count. */
  fold: boolean;
  /** Lead a JSON line with its message, the other fields dimmed. */
  readable: boolean;
  /** Container list: bundled app icons next to names. */
  appIcons: boolean;
  /** Container list: include stopped containers. */
  showStopped: boolean;
  /** Container list: group by compose project or shared name. */
  groupStacks: boolean;
  /** Show the colours the app itself wrote. */
  colors: boolean;
  /** The level as a coloured dot instead of a word. */
  levelDot: boolean;
  /** Mark lines with "out" or "err". */
  streamLabels: boolean;
  timeFormat: "24h" | "12h";
  dateFormat: "auto" | "iso" | "dmy" | "mdy";
  /** Ctrl+F (⌘F) searches the logs instead of the page. */
  ctrlF: boolean;
  /** P, D, C and I act on the active log pane without a modifier. */
  singleKeys: boolean;
  /** Containers pinned to the top of the list. */
  pinned: number[];
}

export const defaultLogPrefs: LogPrefs = {
  fontSize: "md",
  wrap: true,
  timestamps: true,
  showDate: false,
  compact: false,
  highlightErrors: true,
  fold: false,
  readable: false,
  appIcons: true,
  showStopped: true,
  groupStacks: true,
  colors: true,
  levelDot: false,
  streamLabels: false,
  timeFormat: "24h",
  dateFormat: "auto",
  ctrlF: true,
  singleKeys: true,
  pinned: [],
};

const key = "mindon.logPrefs";
const listeners = new Set<() => void>();
let current = load();

function load(): LogPrefs {
  try {
    return { ...defaultLogPrefs, ...(JSON.parse(localStorage.getItem(key) ?? "{}") as Partial<LogPrefs>) };
  } catch {
    return defaultLogPrefs;
  }
}

export function setLogPrefs(patch: Partial<LogPrefs>) {
  current = { ...current, ...patch };
  try {
    localStorage.setItem(key, JSON.stringify(current));
  } catch {
    // private mode: keep for this page only
  }
  for (const l of listeners) l();
}

export function useLogPrefs(): LogPrefs {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => current,
    () => current,
  );
}

/** Consecutive lines with the same text (and no continuation lines) become
 * one, the last of them, with how many there were. */
export function foldRepeats<T extends { msg: string; cont: string[]; level: string }>(list: T[]): (T & { repeat?: number })[] {
  const out: (T & { repeat?: number })[] = [];
  for (const e of list) {
    const prev = out.at(-1);
    if (prev && e.cont.length === 0 && prev.cont.length === 0 && prev.msg === e.msg && prev.level === e.level) {
      out[out.length - 1] = { ...e, repeat: (prev.repeat ?? 1) + 1 };
    } else {
      out.push(e);
    }
  }
  return out;
}

const messageKeys = ["msg", "message", "MESSAGE", "Message", "log", "event"];
const hiddenKeys = new Set(["level", "lvl", "severity", "time", "ts", "timestamp", "@timestamp", "t"]);

/** A JSON log line split into its message and the other fields, or null when
 * the line isn't a JSON object with a message. */
export function readableJSON(line: string): { lead: string; fields: [string, string][] } | null {
  const s = line.trimStart();
  if (!s.startsWith("{")) return null;
  let obj: unknown;
  try {
    obj = JSON.parse(s);
  } catch {
    return null;
  }
  if (!obj || typeof obj !== "object" || Array.isArray(obj)) return null;
  const rec = obj as Record<string, unknown>;
  const mk = messageKeys.find((k) => typeof rec[k] === "string");
  if (!mk) return null;
  const fields: [string, string][] = [];
  for (const [k, v] of Object.entries(rec)) {
    if (k === mk || hiddenKeys.has(k) || v == null) continue;
    fields.push([k, typeof v === "string" ? v : JSON.stringify(v)]);
  }
  return { lead: rec[mk] as string, fields };
}

const pad = (n: number, w = 2) => String(n).padStart(w, "0");

/** A log line's time per the preferences: 24-hour or 12-hour, with
 * milliseconds, and the date in the chosen order when wanted. */
export function formatLogTime(ts: number, p: Pick<LogPrefs, "timeFormat" | "dateFormat" | "showDate">): string {
  const d = new Date(ts);
  const ms = pad(d.getMilliseconds(), 3);
  let time: string;
  if (p.timeFormat === "12h") {
    const h = d.getHours() % 12 || 12;
    time = `${h}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${ms} ${d.getHours() < 12 ? "AM" : "PM"}`;
  } else {
    time = `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${ms}`;
  }
  if (!p.showDate) return time;
  const y = d.getFullYear();
  const m = pad(d.getMonth() + 1);
  const day = pad(d.getDate());
  const date =
    p.dateFormat === "iso" ? `${y}-${m}-${day}` : p.dateFormat === "dmy" ? `${day}/${m}/${y}` : p.dateFormat === "mdy" ? `${m}/${day}/${y}` : d.toLocaleDateString();
  return `${date} ${time}`;
}
