/** Simple fuzzy match: every character of the query appears in order. */
export function fuzzy(text: string, query: string): boolean {
  const t = text.toLowerCase();
  let i = 0;
  for (const ch of query.toLowerCase().replace(/\s+/g, "")) {
    i = t.indexOf(ch, i);
    if (i < 0) return false;
    i++;
  }
  return true;
}

/**
 * Fuzzy match with a rank: null when it does not match, otherwise lower is
 * better. Rewards substrings, matches at the start of a word and short spans.
 */
export function fuzzyScore(text: string, query: string): number | null {
  const t = text.toLowerCase();
  const q = query.toLowerCase().replace(/\s+/g, "");
  if (!q) return 0;
  const sub = t.indexOf(q);
  if (sub >= 0) return sub === 0 || /[\s/_.:-]/.test(t[sub - 1]) ? 0 : 1 + sub / 100;
  let i = 0;
  let first = -1;
  for (const ch of q) {
    i = t.indexOf(ch, i);
    if (i < 0) return null;
    if (first < 0) first = i;
    i++;
  }
  return 10 + (i - first - q.length);
}
