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
