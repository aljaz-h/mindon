// Log lines as the viewer keeps them: grouped stack traces, level counts,
// filtering. Pure code, so it is unit-tested without a browser.

export type LogLevel = "fatal" | "error" | "warn" | "info" | "debug" | "trace" | "";

/** Every level, most severe first; "" is "unknown". */
export const ALL_LEVELS: LogLevel[] = ["fatal", "error", "warn", "info", "debug", "trace", ""];

/** A line as the hub sends it. */
export interface WireLine {
  ts: number;
  s: "out" | "err";
  m: string;
  l?: LogLevel;
  /** The text with its colour codes, when it has any. */
  c?: string;
}

/** A displayed entry: one line plus the continuation lines grouped under it. */
export interface Entry {
  id: number;
  ts: number;
  stream: "out" | "err";
  level: LogLevel;
  msg: string;
  cont: string[];
  /** msg with its colour codes, when it has any. */
  color?: string;
  /** The same for cont, by index. */
  contColor?: Record<number, string>;
}

const LEVEL_RANK: Record<LogLevel, number> = { "": 0, trace: 1, debug: 2, info: 3, warn: 4, error: 5, fatal: 6 };

const zeroCounts = (): Record<LogLevel, number> => ({ "": 0, trace: 0, debug: 0, info: 0, warn: 0, error: 0, fatal: 0 });

/**
 * Continuation lines belong to the entry above: indented lines ("    at foo",
 * Python's "  File …"), "Caused by:", "... 12 more", and everything inside a
 * Python traceback up to and including its final "Error: message" line.
 */
export function isContinuation(msg: string): boolean {
  return /^[ \t]+\S/.test(msg) || /^(Caused by:|\.\.\. \d+ more|\}$|\]$)/.test(msg);
}

const GROUP_GAP_MS = 2000;
export const MAX_ENTRIES = 20_000;

export class LogBuffer {
  entries: Entry[] = [];
  counts: Record<LogLevel, number> = zeroCounts();
  total = 0;
  lastTs = 0;
  version = 0;
  private nextId = 1;
  private traceback = false;

  constructor(private max = MAX_ENTRIES) {}

  add(lines: WireLine[]) {
    for (const ln of lines) {
      const level = ln.l ?? "";
      const prev = this.entries[this.entries.length - 1];
      const close = prev && prev.stream === ln.s && ln.ts - prev.ts <= GROUP_GAP_MS && prev.cont.length < 500;
      const tbStart = /^Traceback \(most recent call last\):/.test(ln.m);
      if (close && (isContinuation(ln.m) || this.traceback)) {
        prev.cont.push(ln.m);
        if (ln.c) (prev.contColor ??= {})[prev.cont.length - 1] = ln.c;
        // A Python traceback ends with its first unindented line ("ValueError: …").
        if (this.traceback && !/^[ \t]/.test(ln.m)) this.traceback = false;
        if (LEVEL_RANK[level] > LEVEL_RANK[prev.level] && level !== "") {
          this.counts[prev.level]--;
          prev.level = level;
          this.counts[level]++;
        }
      } else if (close && tbStart) {
        prev.cont.push(ln.m);
        if (ln.c) (prev.contColor ??= {})[prev.cont.length - 1] = ln.c;
        this.traceback = true;
      } else {
        this.traceback = tbStart;
        this.entries.push({ id: this.nextId++, ts: ln.ts, stream: ln.s, level, msg: ln.m, cont: [], ...(ln.c ? { color: ln.c } : {}) });
        this.counts[level]++;
      }
      this.total++;
      if (ln.ts > this.lastTs) this.lastTs = ln.ts;
    }
    if (this.entries.length > this.max) {
      const drop = this.entries.length - Math.floor(this.max * 0.8);
      for (const e of this.entries.slice(0, drop)) this.counts[e.level]--;
      this.entries = this.entries.slice(drop);
    }
    this.version++;
  }

  clear() {
    this.entries = [];
    this.counts = zeroCounts();
    this.total = 0;
    this.lastTs = 0;
    this.version++;
  }
}

export interface Filter {
  text: string;
  regex: boolean;
  /** The levels shown; null shows all. */
  levels: LogLevel[] | null;
  /** stdout, stderr or both. */
  stream: "all" | "out" | "err";
}

export const noFilter: Filter = { text: "", regex: false, levels: null, stream: "all" };

/** True when a filter hides anything. */
export function filtering(f: Filter): boolean {
  return !!f.text || f.levels !== null || f.stream !== "all";
}

/** Builds a matcher; returns an error message for an invalid regex. */
export function compileFilter(f: Filter): { test: (e: Entry) => boolean; highlight: RegExp | null; error?: string } {
  let re: RegExp | null = null;
  if (f.text) {
    try {
      re = f.regex ? new RegExp(f.text, "i") : new RegExp(escapeRegExp(f.text), "i");
    } catch (e) {
      return { test: () => false, highlight: null, error: e instanceof Error ? e.message : "invalid regular expression" };
    }
  }
  const levels = f.levels ? new Set(f.levels) : null;
  const stream = f.stream;
  const test = (e: Entry) => {
    if (levels && !levels.has(e.level)) return false;
    if (stream !== "all" && e.stream !== stream) return false;
    if (!re) return true;
    if (re.test(e.msg)) return true;
    return e.cont.some((c) => re!.test(c));
  };
  return { test, highlight: re ? new RegExp(re.source, "gi") : null };
}

export function escapeRegExp(s: string) {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/** Splits text into plain and highlighted parts. */
export function highlightParts(text: string, re: RegExp | null): { text: string; hit: boolean }[] {
  if (!re) return [{ text, hit: false }];
  const out: { text: string; hit: boolean }[] = [];
  let last = 0;
  re.lastIndex = 0;
  for (let m = re.exec(text); m; m = re.exec(text)) {
    if (m[0] === "") {
      re.lastIndex++;
      continue;
    }
    if (m.index > last) out.push({ text: text.slice(last, m.index), hit: false });
    out.push({ text: m[0], hit: true });
    last = m.index + m[0].length;
    if (out.length > 200) break;
  }
  if (last < text.length) out.push({ text: text.slice(last), hit: false });
  return out;
}

/** HH:MM:SS.mmm in the browser's time zone. */
export function clock(ts: number): string {
  const d = new Date(ts);
  const p = (n: number, w = 2) => String(n).padStart(w, "0");
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`;
}

/** Pretty-prints a JSON message, or returns null when it is not JSON. */
export function prettyJSON(msg: string): string | null {
  const t = msg.trim();
  if (!(t.startsWith("{") && t.endsWith("}")) && !(t.startsWith("[") && t.endsWith("]"))) return null;
  try {
    return JSON.stringify(JSON.parse(t), null, 2);
  } catch {
    return null;
  }
}

/** The text of a .log download. */
export function toLogFile(entries: Entry[]): string {
  const out: string[] = [];
  for (const e of entries) {
    out.push(`${new Date(e.ts).toISOString()} ${e.stream} ${e.msg}`);
    for (const c of e.cont) out.push(c);
  }
  return out.join("\n") + "\n";
}
