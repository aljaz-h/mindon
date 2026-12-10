import { useId } from "react";

/** The Mindon mark: an Elven arch with a glowing lamp and a star above it. */
export function LogoMark({ size = 28, className }: { size?: number; className?: string }) {
  const id = useId();
  return (
    <svg width={size} height={size} viewBox="0 0 32 32" className={className} aria-hidden="true">
      <defs>
        <radialGradient id={`${id}-glow`} cx="50%" cy="50%" r="50%">
          <stop offset="0" stopColor="#60a5fa" stopOpacity="0.6" />
          <stop offset="1" stopColor="#60a5fa" stopOpacity="0" />
        </radialGradient>
      </defs>
      <path d="M9.5 27V15.5a6.5 6.5 0 0 1 13 0V27" fill="none" stroke="#f4f4f5" strokeWidth="2.6" strokeLinecap="round" />
      <path d="M12.2 25V16.4a3.8 3.8 0 0 1 7.6 0V25" fill="none" stroke="#f4f4f5" strokeOpacity="0.28" strokeWidth="1.1" />
      <path d="M7.5 27.5h17" stroke="#f4f4f5" strokeWidth="2.2" strokeLinecap="round" />
      <path d="M11.5 24.5h9" stroke="#a1a1aa" strokeOpacity="0.55" strokeWidth="1.1" strokeLinecap="round" />
      <circle cx="16" cy="18" r="6.5" fill={`url(#${id}-glow)`} />
      <circle cx="16" cy="18" r="2.9" fill="#60a5fa" />
      <circle cx="15.1" cy="17.1" r="0.8" fill="#dbeafe" />
      <path d="M16 2.6l.85 2.15 2.15.85-2.15.85L16 8.6l-.85-2.15-2.15-.85 2.15-.85z" fill="#f4f4f5" />
    </svg>
  );
}

export function Logo() {
  return (
    <span className="flex items-center gap-2.5">
      <LogoMark size={30} />
      <span className="text-[19px] font-semibold tracking-tight">Mindon</span>
    </span>
  );
}
