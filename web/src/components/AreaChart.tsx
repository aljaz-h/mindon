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
  const box = useRef<HTMLDivElement>(null);
  const el = useRef<HTMLDivElement>(null);
  const plot = useRef<uPlot | null>(null);
  const hover = useRef(onHover);
  hover.current = onHover;
  const data = useRef<uPlot.AlignedData>([[], []]);
  data.current = [ts.map((t) => t / 1000), values as number[]];

  useEffect(() => {
    const outer = box.current;
    const node = el.current;
    if (!outer || !node) return;
    const opts: uPlot.Options = {
      width: outer.clientWidth || 400,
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
    // Built with the current data, so a rebuild (colour, range) never blanks the chart.
    const u = new uPlot(opts, data.current, node);
    plot.current = u;

    // The canvas sits in an absolutely placed layer, so it never props the
    // layout open: the box follows its column and the chart follows the box,
    // at most once per frame.
    let frame = 0;
    const ro = new ResizeObserver(() => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => {
        const w = outer.clientWidth;
        if (w > 0 && w !== u.width) u.setSize({ width: w, height });
      });
    });
    ro.observe(outer);

    const leave = () => hover.current?.(null);
    node.addEventListener("mouseleave", leave);

    // Touch: a finger dragged along the chart reads it like a mouse would.
    // Listeners are passive, so vertical swipes still scroll the page.
    const touch = (e: TouchEvent) => {
      const p = e.touches[0];
      if (!p) return;
      const r = u.over.getBoundingClientRect();
      u.setCursor({ left: Math.min(Math.max(p.clientX - r.left, 0), r.width), top: r.height / 2 });
    };
    const touchEnd = () => {
      u.setCursor({ left: -10, top: -10 });
      hover.current?.(null);
    };
    u.over.addEventListener("touchstart", touch, { passive: true });
    u.over.addEventListener("touchmove", touch, { passive: true });
    u.over.addEventListener("touchend", touchEnd);
    u.over.addEventListener("touchcancel", touchEnd);
    return () => {
      cancelAnimationFrame(frame);
      ro.disconnect();
      node.removeEventListener("mouseleave", leave);
      u.destroy();
      plot.current = null;
    };
    // Range is part of the options; values flow through setData below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [color, height, label, JSON.stringify(range)]);

  useEffect(() => {
    plot.current?.setData(data.current);
  }, [ts, values]);

  return (
    <div ref={box} role="img" aria-label={label} className="relative w-full min-w-0 overflow-hidden" style={{ height }}>
      <div ref={el} className="absolute inset-0 touch-pan-y" />
    </div>
  );
}
