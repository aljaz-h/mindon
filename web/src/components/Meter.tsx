import { level, levelColor, pct } from "../lib/format";

/** A horizontal usage bar plus its value, coloured by threshold. */
export function Meter({ value, label }: { value: number | null | undefined; label: string }) {
  if (value == null || !isFinite(value)) {
    return <span className="text-muted">—</span>;
  }
  const v = Math.max(0, Math.min(100, value));
  const color = levelColor[level(value)];
  return (
    <div className="flex items-center gap-3">
      <div
        role="meter"
        aria-label={label}
        aria-valuenow={Math.round(v)}
        aria-valuemin={0}
        aria-valuemax={100}
        className="h-2 w-full min-w-12 max-w-32 overflow-hidden rounded-full bg-[#27272a]"
      >
        <div className="h-full rounded-full transition-[width] duration-500" style={{ width: `${v}%`, background: color }} />
      </div>
      <span className="tabular w-11 shrink-0 text-right text-[15px]">{pct(value)}</span>
    </div>
  );
}
