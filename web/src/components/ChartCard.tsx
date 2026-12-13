import { clsx } from "clsx";
import { type ReactNode, useState } from "react";
import { clock, dateTime } from "../lib/format";
import { AreaChart } from "./AreaChart";
import { Card, Skeleton } from "./ui";

interface Props {
  title: string;
  subtitle: ReactNode;
  ts: number[];
  values: (number | null)[];
  color: string;
  format: (v: number) => string;
  current: number | null | undefined;
  range?: [number, number] | "auto";
  rangeLabel: string;
  valueClass?: string;
  loading?: boolean;
  empty?: ReactNode;
}

/** A chart in a card: title and live value on top, hover shows the point. */
export function ChartCard({ title, subtitle, ts, values, color, format, current, range, rangeLabel, valueClass, loading, empty }: Props) {
  const [hover, setHover] = useState<number | null>(null);
  const hv = hover != null ? values[hover] : null;
  const shown = hover != null && hv != null ? hv : current;
  const longRange = rangeLabel === "7d" || rangeLabel === "30d";
  const hasData = values.some((v) => v != null);

  return (
    <Card className="flex min-w-0 flex-col px-4 pb-4 pt-5 sm:px-6">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0">
          <h3 className="text-[17px] font-semibold">{title}</h3>
          <p className="truncate text-[15px] text-muted">
            {hover != null && ts[hover] ? (longRange ? dateTime(ts[hover]) : clock(ts[hover])) : subtitle}
          </p>
        </div>
        <div className={clsx("tabular shrink-0 text-[24px] font-semibold leading-none sm:text-[28px]", valueClass)}>
          {shown == null ? "—" : format(shown)}
        </div>
      </div>
      <div className="mt-4 min-w-0 flex-1">
        {loading ? (
          <Skeleton className="h-[150px] w-full" />
        ) : !hasData ? (
          <div className="flex h-[150px] items-center justify-center text-sm text-muted">{empty ?? "No data for this range yet"}</div>
        ) : (
          <AreaChart ts={ts} values={values} color={color} range={range} label={title} onHover={setHover} />
        )}
      </div>
      <div className="mt-2 flex justify-between font-mono text-xs text-muted">
        <span>-{rangeLabel}</span>
        <span>now</span>
      </div>
    </Card>
  );
}
