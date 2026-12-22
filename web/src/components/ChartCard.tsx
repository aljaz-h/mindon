import { clsx } from "clsx";
import { MoreHorizontal } from "lucide-react";
import type { ReactNode } from "react";
import { type ChartSeries, TimeChart } from "./TimeChart";
import { Card, Skeleton } from "./ui";

interface Props {
  title: string;
  subtitle: ReactNode;
  ts: number[];
  series: ChartSeries[];
  format: (v: number) => string;
  /** The live value shown big in the corner; omit for none. */
  current?: number | null;
  /** How to show current, when it's in other units than the chart. */
  formatCurrent?: (v: number) => string;
  range?: [number, number] | "auto";
  cap?: number;
  rangeLabel: string;
  valueClass?: string;
  loading?: boolean;
  empty?: ReactNode;
  stacked?: boolean;
  total?: boolean;
  /** Replaces the live value, e.g. a filter. */
  right?: ReactNode;
  /** Shows a ⋯ button that opens the detail charts. */
  onDetails?: () => void;
  height?: number;
}

/** A chart in a card: title, subtitle and live value on top, legend for a
 * few series, and the chart with its own axes and tooltip. */
export function ChartCard({
  title,
  subtitle,
  ts,
  series,
  format,
  current,
  formatCurrent,
  range,
  cap,
  rangeLabel,
  valueClass,
  loading,
  empty,
  stacked,
  total,
  right,
  onDetails,
  height = 180,
}: Props) {
  const hasData = series.some((s) => s.values.some((v) => v != null));
  const longRange = rangeLabel === "7d" || rangeLabel === "30d";
  const legend = series.length > 1 && series.length <= 4;

  return (
    <Card className="flex min-w-0 flex-col px-4 pb-3 pt-5 sm:px-6">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0">
          <h3 className="text-[17px] font-semibold">{title}</h3>
          <p className="truncate text-[15px] text-muted">{subtitle}</p>
        </div>
        <div className="flex shrink-0 items-start gap-3">
          {right ??
            (current !== undefined && (
              <div className={clsx("tabular text-[24px] font-semibold leading-none sm:text-[28px]", valueClass)}>{current == null ? "—" : (formatCurrent ?? format)(current)}</div>
            ))}
          {onDetails && (
            <button
              type="button"
              onClick={onDetails}
              aria-label={`${title}: more charts`}
              title="More charts"
              className="-mr-2 -mt-1 flex size-9 items-center justify-center rounded-lg border border-border text-muted hover:bg-card-hover hover:text-text"
            >
              <MoreHorizontal size={16} />
            </button>
          )}
        </div>
      </div>
      {legend && (
        <ul className="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-[13px] text-muted">
          {(stacked ? [...series].reverse() : series).map((s) => (
            <li key={s.label} className="flex items-center gap-1.5">
              <span className="h-2.5 w-2.5 rounded-sm" style={{ background: s.color }} aria-hidden />
              {s.label}
            </li>
          ))}
        </ul>
      )}
      <div className="mt-3 min-w-0 flex-1">
        {loading ? (
          <Skeleton className="h-[180px] w-full" />
        ) : !hasData ? (
          <div className="flex items-center justify-center text-sm text-muted" style={{ height }}>
            {empty ?? "No data for this range yet"}
          </div>
        ) : (
          <TimeChart ts={ts} series={series} stacked={stacked} total={total} range={range} cap={cap} format={format} label={title} longRange={longRange} height={height} />
        )}
      </div>
    </Card>
  );
}
