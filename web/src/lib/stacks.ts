// Groups containers into stacks: what a person thinks of as "one app".

/** Labels checked in order. mindon.group lets anyone override the guess. */
const stackLabels = ["mindon.group", "com.docker.compose.project", "com.docker.stack.namespace", "io.podman.compose.project"];

/** The stack a container's labels put it in, or "" when they say nothing. */
export function stackLabel(labels: Record<string, string> | null | undefined): string {
  if (!labels) return "";
  for (const k of stackLabels) {
    const v = labels[k]?.trim();
    if (v) return v;
  }
  return "";
}

/** First word of a container name ("immich_server" → "immich"), used to
 * group unlabelled containers that clearly belong together. */
function namePrefix(name: string): string {
  const m = /^([a-z0-9]+)[-_.]/i.exec(name.replace(/^\//, ""));
  return m && m[1].length >= 3 ? m[1].toLowerCase() : "";
}

export interface Stack<T> {
  /** Stable key for collapse state; "" for containers in no stack. */
  key: string;
  name: string;
  /** True when grouped by a shared name rather than a label. */
  guessed: boolean;
  items: T[];
}

/**
 * Splits one host's containers into stacks: by label first (two or more
 * containers, or any mindon.group), then the rest sharing a name prefix (two
 * or more), then everything else as "other" (key ""). Stacks are sorted by
 * name, the others last.
 */
export function groupStacks<T>(items: T[], name: (t: T) => string, labels: (t: T) => Record<string, string> | null | undefined): Stack<T>[] {
  const byKey = new Map<string, Stack<T>>();
  const chosen = new Set<string>();
  const loose: T[] = [];
  for (const it of items) {
    const l = labels(it);
    const s = stackLabel(l);
    if (!s) {
      loose.push(it);
      continue;
    }
    const k = s.toLowerCase();
    if (l?.["mindon.group"]?.trim()) chosen.add(k);
    const g = byKey.get(k) ?? { key: k, name: s, guessed: false, items: [] };
    g.items.push(it);
    byKey.set(k, g);
  }
  const byPrefix = new Map<string, T[]>();
  for (const it of loose) {
    const p = namePrefix(name(it));
    byPrefix.set(p, [...(byPrefix.get(p) ?? []), it]);
  }
  const standalone: T[] = [];
  for (const [p, list] of byPrefix) {
    if (!p || (list.length < 2 && !byKey.has(p))) {
      standalone.push(...list);
      continue;
    }
    const existing = byKey.get(p);
    if (existing) existing.items.push(...list);
    else byKey.set(p, { key: p, name: p, guessed: true, items: list });
  }
  // A one-container compose project is just a container: a heading for each
  // would only add noise. A group someone named with mindon.group stays.
  for (const [k, g] of byKey) {
    if (g.items.length === 1 && !chosen.has(k)) {
      standalone.push(g.items[0]);
      byKey.delete(k);
    }
  }
  const out = [...byKey.values()].sort((a, b) => a.name.localeCompare(b.name));
  for (const g of out) g.items.sort((a, b) => name(a).localeCompare(name(b)));
  if (standalone.length) out.push({ key: "", name: "", guessed: false, items: standalone.sort((a, b) => name(a).localeCompare(name(b))) });
  return out;
}

const storeKey = "mindon.collapsedStacks";

/** Collapsed stacks, remembered per browser. */
export function loadCollapsed(): Set<string> {
  try {
    return new Set(JSON.parse(localStorage.getItem(storeKey) ?? "[]") as string[]);
  } catch {
    return new Set();
  }
}

export function saveCollapsed(s: Set<string>) {
  try {
    localStorage.setItem(storeKey, JSON.stringify([...s]));
  } catch {
    // private mode: forget on reload
  }
}
