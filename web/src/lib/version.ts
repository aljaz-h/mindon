/** Compares MAJOR.MINOR.PATCH versions; a -suffix (0.5.0-dev) sorts before the plain release. */
export function newer(a: string, b: string): boolean {
  const parse = (v: string): [number[], string] => {
    const s = v.trim().replace(/^v/, "").split(" ")[0];
    const [core, suffix = ""] = s.split(/-(.*)/s);
    const nums = core.split(".").map((x) => parseInt(x, 10) || 0);
    return [[nums[0] ?? 0, nums[1] ?? 0, nums[2] ?? 0], suffix];
  };
  const [pa, sa] = parse(a);
  const [pb, sb] = parse(b);
  for (let i = 0; i < 3; i++) if (pa[i] !== pb[i]) return pa[i] > pb[i];
  return sa === "" && sb !== "";
}
