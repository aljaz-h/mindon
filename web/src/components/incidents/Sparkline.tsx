import { clock } from "../../lib/format";

/** A small area chart (0–100%) with a dashed marker at the incident start. */
export function Sparkline({ ts, values, marker, color, height = 110 }: { ts: number[]; values: number[]; marker: number; color: string; height?: number }) {
  const w = 400;
  const h = height;
  if (ts.length < 2) return null;
  const t0 = ts[0];
  const t1 = ts[ts.length - 1];
  const span = Math.max(1, t1 - t0);
  const x = (t: number) => ((t - t0) / span) * w;
  const y = (v: number) => h - (Math.min(100, Math.max(0, v)) / 100) * (h - 4) - 2;
  const line = ts.map((t, i) => `${i ? "L" : "M"}${x(t).toFixed(1)},${y(values[i]).toFixed(1)}`).join(" ");
  const area = `${line} L${w},${h} L0,${h} Z`;
  const mx = marker >= t0 && marker <= t1 ? x(marker) : null;
  const last = values[values.length - 1];
  return (
    <figure>
      <svg viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="none" className="block w-full" style={{ height: h }} role="img" aria-label={`Memory from ${clock(t0)}, now ${Math.round(last)}%`}>
        <path d={area} fill={color} fillOpacity={0.15} />
        <path d={line} fill="none" stroke={color} strokeWidth={2} vectorEffect="non-scaling-stroke" />
        {mx != null && <line x1={mx} x2={mx} y1={0} y2={h} stroke="#f4f4f5" strokeDasharray="3 3" strokeWidth={1.2} vectorEffect="non-scaling-stroke" />}
      </svg>
      <figcaption className="relative mt-2 flex justify-between font-mono text-[13px] text-muted">
        <span>{clock(t0)}</span>
        {mx != null && mx / w > 0.15 && mx / w < 0.85 && (
          <span className="absolute -translate-x-1/2" style={{ left: `${(mx / w) * 100}%` }}>
            incident
          </span>
        )}
        <span>{clock(t1)}</span>
      </figcaption>
    </figure>
  );
}
