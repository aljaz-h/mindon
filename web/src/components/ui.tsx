// Small presentational building blocks shared by all screens.
import { clsx } from "clsx";
import type { ButtonHTMLAttributes, ReactNode } from "react";
import { forwardRef } from "react";
import { type Level, levelColor } from "../lib/format";

export function Card({ className, children, ...rest }: { className?: string; children: ReactNode } & React.HTMLAttributes<HTMLElement>) {
  return (
    <section className={clsx("rounded-[12px] border border-border bg-card", className)} {...rest}>
      {children}
    </section>
  );
}

export function CardHeader({ title, subtitle, right, className }: { title: ReactNode; subtitle?: ReactNode; right?: ReactNode; className?: string }) {
  return (
    <div className={clsx("flex items-center justify-between gap-4 px-6 pb-3 pt-5", className)}>
      <div className="min-w-0">
        <h2 className="text-[17px] font-semibold">{title}</h2>
        {subtitle && <p className="mt-0.5 text-sm text-muted">{subtitle}</p>}
      </div>
      {right && <div className="shrink-0 text-sm text-muted">{right}</div>}
    </div>
  );
}

type Variant = "primary" | "secondary" | "ghost" | "danger";

export const Button = forwardRef<HTMLButtonElement, ButtonHTMLAttributes<HTMLButtonElement> & { variant?: Variant; size?: "sm" | "md" }>(
  function Button({ variant = "secondary", size = "md", className, type = "button", ...rest }, ref) {
    return (
      <button
        ref={ref}
        type={type}
        className={clsx(
          "inline-flex items-center justify-center gap-2 rounded-lg font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50",
          size === "md" ? "h-10 px-4 text-[15px]" : "h-8 px-3 text-sm",
          variant === "primary" && "bg-text text-bg hover:bg-white",
          variant === "secondary" && "border border-border bg-[#18181b] text-text hover:bg-[#202024]",
          variant === "ghost" && "text-muted hover:bg-card-hover hover:text-text",
          variant === "danger" && "bg-bad text-bg hover:bg-[#fca5a5]",
          className,
        )}
        {...rest}
      />
    );
  },
);

export function StatusDot({ level, pulse, className }: { level: Level | "idle" | "info"; pulse?: boolean; className?: string }) {
  const color = level === "idle" ? "#71717a" : level === "info" ? "#60a5fa" : levelColor[level];
  return (
    <span
      aria-hidden="true"
      className={clsx("inline-block size-2 shrink-0 rounded-full", pulse && "pulse-dot", className)}
      style={{ background: color, boxShadow: level === "bad" ? `0 0 0 3px ${color}33` : undefined }}
    />
  );
}

export function Pill({ tone, children, className }: { tone: Level | "neutral" | "info"; children: ReactNode; className?: string }) {
  return (
    <span
      className={clsx(
        "inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border px-2.5 py-0.5 text-[13px] font-medium",
        tone === "ok" && "border-ok/30 bg-ok/10 text-ok",
        tone === "warn" && "border-warn/30 bg-warn/10 text-warn",
        tone === "bad" && "border-bad/30 bg-bad/10 text-bad",
        tone === "info" && "border-accent/30 bg-accent/10 text-link",
        tone === "neutral" && "border-border bg-[#18181b] text-muted",
        className,
      )}
    >
      {children}
    </span>
  );
}

export function Chip({ children, title }: { children: ReactNode; title?: string }) {
  return (
    <span title={title} className="whitespace-nowrap rounded-md border border-border bg-card px-2.5 py-1 text-[13px] text-muted">
      {children}
    </span>
  );
}

export function Skeleton({ className }: { className?: string }) {
  return <div className={clsx("skeleton", className)} aria-hidden="true" />;
}

export function EmptyState({ icon, title, children, action }: { icon?: ReactNode; title: string; children?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center justify-center px-6 py-10 text-center">
      {icon && <div className="mb-3 text-muted">{icon}</div>}
      <p className="font-medium">{title}</p>
      {children && <div className="mt-1 max-w-md text-sm text-muted">{children}</div>}
      {action && <div className="mt-4">{action}</div>}
    </div>
  );
}

export function ErrorBox({ error }: { error: unknown }) {
  const msg = error instanceof Error ? error.message : "Something went wrong";
  return (
    <div role="alert" className="rounded-lg border border-bad/30 bg-bad/10 px-4 py-3 text-sm text-bad">
      {msg}
    </div>
  );
}

export function Kbd({ children }: { children: ReactNode }) {
  return <kbd className="rounded border border-border bg-[#18181b] px-1.5 py-0.5 font-mono text-[11px] text-muted">{children}</kbd>;
}
