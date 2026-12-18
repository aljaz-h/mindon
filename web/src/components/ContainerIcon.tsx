import { clsx } from "clsx";
import { Box } from "lucide-react";
import { useMemo } from "react";
import { matchIcon } from "../lib/icons";
import { useBrandIcons } from "./start/TileIcon";

/** A container's app icon from the bundled set (matched by image, then name;
 * never fetched), or a plain box, with an optional status dot in the corner. */
export function ContainerIcon({ image, name, size = 18, dot, health }: { image: string; name: string; size?: number; dot?: string; health?: string }) {
  const set = useBrandIcons();
  const icon = useMemo(() => {
    if (!set) return null;
    // The registry path's owner ("lscr.io/linuxserver/sonarr") says who built
    // the image, not what it is: only the image's own name and the
    // container's name count.
    const has = (s: string) => s in set && !publishers.has(s);
    const own = image.replace(/[@:][^/]*$/, "").split("/").pop() ?? "";
    const slug = matchIcon(own, has) || matchIcon(name, has);
    return slug ? set[slug] : null;
  }, [set, image, name]);
  const color = icon ? (luminance(icon.h) < 0.08 ? "#f4f4f5" : `#${icon.h}`) : undefined;
  return (
    <span className="relative inline-flex shrink-0" style={{ width: size, height: size }} aria-hidden="true">
      {icon ? (
        <svg viewBox="0 0 24 24" width={size} height={size} fill={color}>
          <path d={icon.p} />
        </svg>
      ) : (
        <Box size={size} className="text-[#52525b]" strokeWidth={1.6} />
      )}
      {health === "healthy" || health === "unhealthy" || health === "starting" ? (
        // The health check's result as a badge: a tick, a cross or "…".
        <span
          className={clsx(
            "absolute -bottom-1 -right-1 flex size-[11px] items-center justify-center rounded-full text-[8px] font-bold leading-none text-bg ring-2 ring-sidebar",
            health === "healthy" ? "bg-ok" : health === "unhealthy" ? "bg-bad" : "bg-warn",
          )}
        >
          {health === "healthy" ? "✓" : health === "unhealthy" ? "✕" : "…"}
        </span>
      ) : (
        dot && <span className={clsx("absolute -bottom-0.5 -right-0.5 size-2 rounded-full ring-2 ring-sidebar", dot)} />
      )}
    </span>
  );
}

const publishers = new Set(["linuxserver", "docker", "github", "gitlab", "hashicorp"]);

function luminance(hex: string): number {
  const n = parseInt(hex, 16);
  const c = [(n >> 16) & 255, (n >> 8) & 255, n & 255].map((v) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2];
}
