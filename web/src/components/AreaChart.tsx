import { useEffect, useRef } from "react";
import uPlot from "uplot";

export interface AreaChartProps {
  ts: number[]; // unix ms
  values: (number | null)[];
  color: string;
  /** Fixed y range, or "auto" (from 0 to the max with headroom). */
  range?: [number, number] | "auto";
  height?: number;
  label: string;
  onHover?: (index: number | null) => void;
}

function hexAlpha(hex: string, a: number) {
  const n = parseInt(hex.slice(1), 16);
  return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${a})`;
}

/** A filled time-series line in the Mindon style: faint grid, no axes. */
export function AreaChart({ ts, values, color, range = "auto", height = 150, label, onHover }: AreaChartProps) {
  const el = useRef<HTMLDivElement>(null);
  const plot = useRef<uPlot | null>(null);
  const hover = useRef(onHover);
  hover.current = onHover;

  useEffect(() => {
    const node = el.current;
    if (!node) return;
    const opts: uPlot.Options = {
      width: node.clientWidth || 400,
      height,
      padding: [6, 0, 0, 0],
      legend: { show: false },
      cursor: { y: false, drag: { x: false, y: false }, points: { size: 7, fill: color, stroke: "#0a0a0b", width: 2 } },
      scales: {
        x: { time: true },
        y: {
          range: (_u, _min, max) => {
            if (range !== "auto") return range;
            const top = max > 0 ? max * 1.2 : 1;
            return [0, top];
          },
        },
      },
      axes: [
        { show: false },
        {
          size: 0,
          stroke: "transparent",
          ticks: { show: false },
          values: () => [],
          grid: { stroke: "#1f1f24", width: 1 },
          splits: (_u, _i, min, max) => [min + (max - min) * 0.25, min + (max - min) * 0.5, min + (max - min) * 0.75],
        },
      ],
      series: [
        {},
        {
          label,
          stroke: color,
          width: 1.6,
          points: { show: false },
          spanGaps: false,
          fill: (u: uPlot) => {
            const g = u.ctx.createLinearGradient(0, u.bbox.top, 0, u.bbox.top + u.bbox.height);
            g.addColorStop(0, hexAlpha(color, 0.32));
            g.addColorStop(1, hexAlpha(color, 0.08));
            return g;
          },
        },
      ],
      hooks: {
        setCursor: [
          (u) => {
            const i = u.cursor.idx;
            hover.current?.(i == null ? null : i);
          },
        ],
      },
    };
    const u = new uPlot(opts, [[], []], node);
    plot.current = u;
    const ro = new ResizeObserver(() => {
      if (node.clientWidth > 0) u.setSize({ width: node.clientWidth, height });
    });
    ro.observe(node);
    const leave = () => hover.current?.(null);
    node.addEventListener("mouseleave", leave);
    return () => {
      ro.disconnect();
      node.removeEventListener("mouseleave", leave);
      u.destroy();
      plot.current = null;
    };
    // Range is part of the options; values flow through setData below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [color, height, label, JSON.stringify(range)]);

  useEffect(() => {
    plot.current?.setData([ts.map((t) => t / 1000), values as number[]]);
  }, [ts, values, color, height, label]);

  return <div ref={el} role="img" aria-label={label} className="w-full" style={{ height }} />;
}
