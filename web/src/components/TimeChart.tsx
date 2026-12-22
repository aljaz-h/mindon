import { useEffect, useMemo, useRef, useState } from "react";
import uPlot from "uplot";
import { clock, dateTime } from "../lib/format";

export interface ChartSeries {
  label: string;
  /** "#rrggbb" or "hsl(h s% l%)". */
  color: string;
  values: (number | null)[];
}

export interface TimeChartProps {
  ts: number[]; // unix ms
  series: ChartSeries[];
  /** Draw the series on top of each other (first = bottom). */
  stacked?: boolean;
  /** Fixed y range, or "auto" (0 to the top with headroom). */
  range?: [number, number] | "auto";
  /** The most an "auto" range may reach, like 100 for a percentage. */
  cap?: number;
  height?: number;
  format: (v: number) => string;
  /** Accessible name. */
  label: string;
  /** Show dates as well as times (7d and 30d). */
  longRange?: boolean;
  /** Add a total row to the tooltip. */
  total?: boolean;
  /** Tooltip rows before "+N more" (all by default, in columns when many). */
  maxRows?: number;
  onHover?: (index: number | null) => void;
}

/** A colour at some opacity, for fills. */
export function withAlpha(color: string, a: number): string {
  if (color.startsWith("#")) {
    const n = parseInt(color.slice(1), 16);
    return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${a})`;
  }
  const m = /^hsl\((.+)\)$/.exec(color);
  return m ? `hsl(${m[1].replace(/,/g, " ")} / ${a})` : color;
}

/** Distinct colours for many series, red for the first through violet. */
export function rainbow(n: number): string[] {
  return Array.from({ length: n }, (_, i) => `hsl(${Math.round(n <= 1 ? 0 : (i / (n - 1)) * 280)} 75% 62%)`);
}

const axisFont = "12px Inter, system-ui, sans-serif";
const muted = "#a1a1aa";

let measureCtx: CanvasRenderingContext2D | null = null;
function textWidth(s: string): number {
  measureCtx ??= document.createElement("canvas").getContext("2d");
  if (!measureCtx) return s.length * 7;
  measureCtx.font = axisFont;
  return measureCtx.measureText(s).width;
}

const timeFmt = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" });
const dayFmt = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric" });

/** One-line time axis labels: times for short ranges (the date at
 * midnight), dates for ranges over two days. */
function timeTicks(u: uPlot, splits: number[]): string[] {
  const span = (u.scales.x.max ?? 0) - (u.scales.x.min ?? 0);
  return splits.map((sec) => {
    const d = new Date(sec * 1000);
    if (span > 2 * 86400) return dayFmt.format(d);
    return d.getHours() === 0 && d.getMinutes() === 0 ? dayFmt.format(d) : timeFmt.format(d);
  });
}

/** Cumulative sums for stacking; missing points count as 0. */
function stack(series: ChartSeries[]): number[][] {
  const acc = new Array(series[0]?.values.length ?? 0).fill(0);
  return series.map((s) => s.values.map((v, i) => (acc[i] += v ?? 0)));
}

interface Hover {
  idx: number;
  left: number;
  top: number;
}

/**
 * A time-series chart in the Mindon style: value axis on the left, time axis
 * below, faint grid, one or more filled series (optionally stacked), and a
 * tooltip listing every series at the cursor. Follows its column's width,
 * keeps its data when it redraws, and reads by touch.
 */
export function TimeChart({ ts, series, stacked, range = "auto", cap = Infinity, height = 180, format, label, longRange, total, maxRows = Infinity, onHover }: TimeChartProps) {
  const box = useRef<HTMLDivElement>(null);
  const el = useRef<HTMLDivElement>(null);
  const plot = useRef<uPlot | null>(null);
  const hoverCb = useRef(onHover);
  hoverCb.current = onHover;
  const fmt = useRef(format);
  fmt.current = format;
  const [hover, setHover] = useState<Hover | null>(null);

  const drawn = useMemo(() => (stacked ? stack(series) : series.map((s) => s.values)), [series, stacked]);
  const data = useRef<uPlot.AlignedData>([[]]);
  data.current = [ts.map((t) => t / 1000), ...drawn] as uPlot.AlignedData;
  // Rebuilt only when the set of series changes; values flow through setData.
  const shape = series.map((s) => s.label + s.color).join("|") + (stacked ? "|s" : "") + JSON.stringify(range) + height;

  useEffect(() => {
    const outer = box.current;
    const node = el.current;
    if (!outer || !node) return;
    const n = series.length;
    const opts: uPlot.Options = {
      width: outer.clientWidth || 400,
      height,
      padding: [8, 4, 0, 0],
      legend: { show: false },
      cursor: {
        y: false,
        drag: { x: false, y: false },
        points: { size: 6, width: 2, stroke: "#0a0a0b", fill: (_u, i) => series[i - 1]?.color ?? muted },
      },
      scales: {
        // A lone sample gets half an hour of room instead of a huge span.
        x: { time: true, range: (_u, min, max) => (max - min < 60 ? [min - 1800, max + 60] : [min, max]) },
        y: {
          range: (_u, _min, max) => {
            if (range !== "auto") return range;
            return [0, Math.min(max > 0 ? max * 1.15 : 1, cap)];
          },
        },
      },
      axes: [
        {
          stroke: muted,
          font: axisFont,
          size: 26,
          gap: 4,
          grid: { show: false },
          ticks: { show: false },
          space: 70,
          values: (u, splits) => timeTicks(u, splits),
        },
        {
          stroke: muted,
          font: axisFont,
          gap: 6,
          ticks: { show: false },
          grid: { stroke: "#1f1f24", width: 1 },
          splits: (_u, _i, min, max) => [0, 0.25, 0.5, 0.75, 1].map((f) => min + (max - min) * f),
          values: (_u, splits) => splits.map((v) => fmt.current(v)),
          size: (_u, values) => (values ? Math.ceil(Math.max(...values.map(textWidth))) + 12 : 40),
        },
      ],
      series: [
        {},
        ...series.map((s) => ({
          label: s.label,
          stroke: s.color,
          width: stacked ? 1 : 1.6,
          points: { show: false },
          spanGaps: stacked,
          fill: stacked
            ? withAlpha(s.color, 0.45)
            : (u: uPlot) => {
                const g = u.ctx.createLinearGradient(0, u.bbox.top, 0, u.bbox.top + u.bbox.height);
                g.addColorStop(0, withAlpha(s.color, n > 1 ? 0.22 : 0.32));
                g.addColorStop(1, withAlpha(s.color, 0.04));
                return g;
              },
        })),
      ],
      // Each stacked series fills down to the one below it, not to zero.
      bands: stacked ? series.slice(1).map((_, i) => ({ series: [i + 2, i + 1] as [number, number] })) : undefined,
      hooks: {
        setCursor: [
          (u) => {
            const i = u.cursor.idx;
            hoverCb.current?.(i == null ? null : i);
            setHover(i == null || u.cursor.left == null || u.cursor.left < 0 ? null : { idx: i, left: u.cursor.left + u.bbox.left / devicePixelRatio, top: u.cursor.top ?? 0 });
          },
        ],
      },
    };
    const u = new uPlot(opts, data.current, node);
    plot.current = u;

    let frame = 0;
    const ro = new ResizeObserver(() => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => {
        const w = outer.clientWidth;
        if (w > 0 && w !== u.width) u.setSize({ width: w, height });
      });
    });
    ro.observe(outer);

    const leave = () => {
      hoverCb.current?.(null);
      setHover(null);
    };
    node.addEventListener("mouseleave", leave);
    // Touch: a finger dragged along the chart reads it like a mouse would.
    // Passive listeners, so vertical swipes still scroll the page.
    const touch = (e: TouchEvent) => {
      const p = e.touches[0];
      if (!p) return;
      const r = u.over.getBoundingClientRect();
      u.setCursor({ left: Math.min(Math.max(p.clientX - r.left, 0), r.width), top: r.height / 2 });
    };
    const touchEnd = () => {
      u.setCursor({ left: -10, top: -10 });
      leave();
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
    // The options depend only on the series' shape; values go through setData.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shape]);

  useEffect(() => {
    plot.current?.setData(data.current);
  }, [ts, drawn]);

  const boxLeft = box.current?.getBoundingClientRect().left ?? 0;
  return (
    <div ref={box} role="img" aria-label={label} className="relative w-full min-w-0" style={{ height: height }}>
      <div ref={el} className="absolute inset-0 touch-pan-y overflow-hidden" />
      {hover && ts[hover.idx] != null && (
        <Tooltip
          time={longRange ? dateTime(ts[hover.idx]) : clock(ts[hover.idx])}
          rows={series.map((s) => ({ label: s.label, color: s.color, value: s.values[hover.idx] }))}
          format={format}
          total={total}
          maxRows={maxRows}
          sort={series.length > 3}
          left={hover.left}
          boxLeft={boxLeft}
        />
      )}
    </div>
  );
}

function Tooltip({
  time,
  rows,
  format,
  total,
  maxRows,
  sort,
  left,
  boxLeft,
}: {
  time: string;
  rows: { label: string; color: string; value: number | null }[];
  format: (v: number) => string;
  total?: boolean;
  maxRows: number;
  sort: boolean;
  left: number;
  /** The chart's left edge in the window, to keep the tooltip on screen. */
  boxLeft: number;
}) {
  let list = rows.filter((r) => r.value != null) as { label: string; color: string; value: number }[];
  if (sort) list = [...list].sort((a, b) => b.value - a.value);
  else list = [...list].reverse(); // top series first, as drawn
  const shown = list.slice(0, maxRows);
  const rest = list.slice(maxRows);
  const sum = list.reduce((n, r) => n + r.value, 0);
  // Many series (every container of a host) spread over columns.
  const cols = shown.length > 40 ? 3 : shown.length > 16 ? 2 : 1;
  const boxWidth = cols === 1 ? 260 : cols * 230;
  // Right of the cursor if it fits in the window, else left of it, else
  // wherever it fits: x is relative to the chart.
  const winW = typeof window === "undefined" ? 1600 : window.innerWidth;
  const cursorX = boxLeft + left;
  let x: number;
  if (winW - cursorX - 14 >= boxWidth) x = left + 14;
  else if (cursorX - 14 >= boxWidth) x = left - 14 - boxWidth;
  else x = Math.max(8 - boxLeft, Math.min(left + 14, winW - boxLeft - boxWidth - 8));
  return (
    <div
      aria-hidden
      className="pointer-events-none absolute z-30 overflow-hidden rounded-lg border border-border bg-[#0f0f11]/95 px-3 py-2 text-[13px] shadow-xl backdrop-blur"
      style={{ left: x, top: 0, width: cols > 1 ? boxWidth : undefined, minWidth: 180, maxWidth: cols > 1 ? undefined : boxWidth }}
    >
      <p className="mb-1 font-medium text-text">{time}</p>
      <ul className="gap-x-5" style={{ columnCount: cols }}>
        {shown.map((r) => (
          <li key={r.label} className="flex break-inside-avoid items-center gap-2 py-px">
            <span className="h-2.5 w-1 shrink-0 rounded-sm" style={{ background: r.color }} />
            <span className="min-w-0 flex-1 truncate text-muted">{r.label}</span>
            <span className="tabular shrink-0 font-medium text-text">{format(r.value)}</span>
          </li>
        ))}
      </ul>
      {rest.length > 0 && (
        <p className="mt-1 flex justify-between gap-2 text-muted">
          <span>+{rest.length} more</span>
          <span className="tabular">{format(rest.reduce((n, r) => n + r.value, 0))}</span>
        </p>
      )}
      {total && list.length > 1 && (
        <p className="mt-1 flex justify-between gap-2 border-t border-divider pt-1">
          <span className="text-muted">Total</span>
          <span className="tabular font-medium">{format(sum)}</span>
        </p>
      )}
    </div>
  );
}
