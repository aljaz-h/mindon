import { useEffect, useState } from "react";
import type { BrandIcon } from "../../lib/brandIcons";
import { letterColor, matchIcon } from "../../lib/icons";

// The bundled icon set (~160 KB) loads only when a start page needs it.
let brands: Record<string, BrandIcon> | null = null;
let loading: Promise<Record<string, BrandIcon>> | null = null;

export function loadBrandIcons(): Promise<Record<string, BrandIcon>> {
  if (brands) return Promise.resolve(brands);
  loading ??= import("../../lib/brandIcons").then((m) => (brands = m.brandIcons));
  return loading;
}

export function useBrandIcons(): Record<string, BrandIcon> | null {
  const [set, setSet] = useState(brands);
  useEffect(() => {
    if (!set) loadBrandIcons().then(setSet);
  }, [set]);
  return set;
}

/** The bundled icon ("si:slug") for an image name or Homepage icon, or "". */
export async function iconForHint(hint: string): Promise<string> {
  const set = await loadBrandIcons();
  const slug = matchIcon(hint, (x) => x in set);
  return slug ? "si:" + slug : "";
}

/** A tile's icon: bundled brand icon, stored image, or a letter tile. */
export function TileIcon({ icon, name, size = 40, iconBase = "/api/public/start-icons/" }: { icon: string; name: string; size?: number; iconBase?: string }) {
  const set = useBrandIcons();
  const box = { width: size, height: size };
  if (icon.startsWith("img:")) {
    return <img src={iconBase + icon.slice(4)} alt="" style={box} className="shrink-0 rounded-lg object-contain" loading="lazy" />;
  }
  if (icon.startsWith("si:")) {
    const b = set?.[icon.slice(3)];
    if (!set) return <span style={box} className="skeleton shrink-0 rounded-lg" aria-hidden="true" />;
    if (b) return <BrandGlyph icon={b} size={size} />;
  }
  return <LetterTile name={name} size={size} />;
}

export function BrandGlyph({ icon, size }: { icon: BrandIcon; size: number }) {
  // Very dark brand colors would vanish on the dark card; show those white.
  const color = luminance(icon.h) < 0.08 ? "#f4f4f5" : `#${icon.h}`;
  return (
    <span style={{ width: size, height: size }} className="flex shrink-0 items-center justify-center rounded-lg bg-[#18181b]" aria-hidden="true">
      <svg viewBox="0 0 24 24" width={size * 0.6} height={size * 0.6} fill={color}>
        <path d={icon.p} />
      </svg>
    </span>
  );
}

function LetterTile({ name, size }: { name: string; size: number }) {
  const letter = (name.trim()[0] ?? "?").toUpperCase();
  const color = letterColor(name);
  return (
    <span
      style={{ width: size, height: size, color, backgroundColor: color + "22", fontSize: size * 0.45 }}
      className="flex shrink-0 items-center justify-center rounded-lg font-semibold"
      aria-hidden="true"
    >
      {letter}
    </span>
  );
}

function luminance(hex: string): number {
  const n = parseInt(hex, 16);
  if (Number.isNaN(n)) return 1;
  const ch = [(n >> 16) & 255, (n >> 8) & 255, n & 255].map((v) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * ch[0] + 0.7152 * ch[1] + 0.0722 * ch[2];
}
