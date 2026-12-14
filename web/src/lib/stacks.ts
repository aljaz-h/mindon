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

/** Labels some platforms put a readable name in, when the compose project
 * itself is a generated id (Coolify names projects like "inqgvbnhfwktl84…"). */
const nameLabels = ["mindon.group", "coolify.resourceName", "coolify.projectName"];

/** The heading for a stack: a readable name from the labels, if any. */
function stackTitle(labels: Record<string, string> | null | undefined, fallback: string): string {
  for (const k of nameLabels) {
    const v = labels?.[k]?.trim();
    if (v) return v;
  }
  return fallback;
}

/** Everything a search should match a container's stack by. */
export function stackSearchText(labels: Record<string, string> | null | undefined): string {
  return [stackLabel(labels), ...nameLabels.map((k) => labels?.[k] ?? "")].filter(Boolean).join(" ");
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
export function groupStacks<T>(
  items: T[],
  name: (t: T) => string,
  labels: (t: T) => Record<string, string> | null | undefined,
  /** Order within a stack; by name when omitted. */
  order: (a: T, b: T) => number = (a, b) => name(a).localeCompare(name(b)),
): Stack<T>[] {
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
    const g = byKey.get(k) ?? { key: k, name: stackTitle(l, s), guessed: false, items: [] };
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
  for (const g of out) g.items.sort(order);
  if (standalone.length) out.push({ key: "", name: "", guessed: false, items: standalone.sort(order) });
  return out;
}

/** Collapsed stacks, remembered per browser and per page ("" for the
 * Containers page, which came first). */
function storeKey(scope: string) {
  return scope ? `mindon.collapsedStacks.${scope}` : "mindon.collapsedStacks";
}

export function loadCollapsed(scope = ""): Set<string> {
  try {
    return new Set(JSON.parse(localStorage.getItem(storeKey(scope)) ?? "[]") as string[]);
  } catch {
    return new Set();
  }
}

export function saveCollapsed(s: Set<string>, scope = "") {
  try {
    localStorage.setItem(storeKey(scope), JSON.stringify([...s]));
  } catch {
    // private mode: forget on reload
  }
}
