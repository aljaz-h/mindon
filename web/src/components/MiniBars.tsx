import { useMemo } from "react";

/** A small bar sparkline: the last hour at a glance. Values are averaged
 * into `bars` buckets; the tallest bar is `max` (or the largest value). */
export function MiniBars({ values, max, color, height = 22, bars = 36, label }: { values: number[]; max?: number; color: string; height?: number; bars?: number; label?: string }) {
  const cols = useMemo(() => {
    if (values.length === 0) return [];
    const n = Math.min(bars, values.length);
    const out: number[] = [];
    for (let i = 0; i < n; i++) {
      const a = Math.floor((i * values.length) / n);
      const b = Math.max(a + 1, Math.floor(((i + 1) * values.length) / n));
      let sum = 0;
      for (let j = a; j < b; j++) sum += values[j];
      out.push(sum / (b - a));
    }
    return out;
  }, [values, bars]);
  const top = max ?? Math.max(...cols, 0);
  const w = 100 / Math.max(bars, 1);
  return (
    <svg viewBox={`0 0 100 ${height}`} preserveAspectRatio="none" className="block w-full" style={{ height }} role={label ? "img" : undefined} aria-label={label} aria-hidden={label ? undefined : true}>
      {cols.map((v, i) => {
        const h = top > 0 ? Math.max(1, (v / top) * height) : 1;
        return <rect key={i} x={(bars - cols.length + i) * w + w * 0.15} y={height - h} width={w * 0.7} height={h} fill={color} opacity={0.85} />;
      })}
    </svg>
  );
}
