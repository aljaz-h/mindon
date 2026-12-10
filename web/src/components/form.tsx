import { clsx } from "clsx";
import type { ReactNode } from "react";

export const inputClass =
  "h-11 w-full rounded-lg border border-border bg-input px-3 text-[15px] outline-none placeholder:text-[#71717a] focus:border-accent disabled:text-muted";
export const textareaClass =
  "w-full rounded-lg border border-border bg-input px-3 py-2 font-mono text-[13px] outline-none placeholder:text-[#71717a] focus:border-accent";

/** A labelled form control with an optional hint underneath (kept out of
 * the label so the control's accessible name stays short). */
export function Field({ label, hint, children, className }: { label: ReactNode; hint?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <div className={clsx("flex min-w-0 flex-col gap-1.5", className)}>
      <label className="flex min-w-0 flex-col gap-1.5">
        <span className="text-[15px]">{label}</span>
        {children}
      </label>
      {hint && <span className="text-xs text-muted">{hint}</span>}
    </div>
  );
}

export function Check({ checked, onChange, children }: { checked: boolean; onChange: (v: boolean) => void; children: ReactNode }) {
  return (
    <label className="flex cursor-pointer items-center gap-2 text-[15px]">
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} className="size-4 accent-[#60a5fa]" />
      {children}
    </label>
  );
}

/** "Key: value" lines ↔ a header map. */
export function headersToText(h: Record<string, string> | undefined): string {
  return Object.entries(h ?? {})
    .map(([k, v]) => `${k}: ${v}`)
    .join("\n");
}

export function textToHeaders(s: string): Record<string, string> | undefined {
  const out: Record<string, string> = {};
  for (const line of s.split("\n")) {
    const i = line.indexOf(":");
    if (i > 0) out[line.slice(0, i).trim()] = line.slice(i + 1).trim();
  }
  return Object.keys(out).length ? out : undefined;
}
