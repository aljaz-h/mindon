// Matching container images and Homepage icon names to bundled icons.

/** Image names and Homepage icon names that differ from Simple Icons slugs. */
const aliases: Record<string, string> = {
  postgres: "postgresql",
  homeassistant: "homeassistant",
  hass: "homeassistant",
  traefik: "traefikproxy",
  mosquitto: "eclipsemosquitto",
  adguardhome: "adguard",
  paperless: "paperlessngx",
  npm: "nginxproxymanager",
  guacamole: "apacheguacamole",
  codeserver: "coder",
  calibre: "calibreweb",
  firefly: "fireflyiii",
  pihole: "pihole",
  wikijs: "wikidotjs",
  wiki: "wikidotjs",
  unifi: "ubiquiti",
  unificontroller: "ubiquiti",
  mongo: "mongodb",
  rabbit: "rabbitmq",
  qbittorrentnox: "qbittorrent",
  hashicorpvault: "vault",
};

/** Words that don't name the app: immich-server, portainer-ce, … */
const filler = new Set(["server", "ce", "ee", "web", "app", "docker", "official", "latest", "oss", "community", "nox", "ui", "frontend", "backend"]);

/**
 * Finds the bundled icon for a hint like "lscr.io/linuxserver/jellyfin:latest",
 * "ghcr.io/immich-app/immich-server:v1", "home-assistant.png" or "Pi-hole".
 */
export function matchIcon(hint: string, has: (slug: string) => boolean): string {
  if (!hint) return "";
  let name = hint.toLowerCase().trim();
  name = name.replace(/@.*$/, "");
  const lastSlash = name.lastIndexOf("/");
  const colon = name.lastIndexOf(":");
  if (colon > lastSlash) name = name.slice(0, colon);
  const parts = name.split("/");
  const tries: string[] = [];
  for (const part of [parts[parts.length - 1], parts[parts.length - 2] ?? ""]) {
    const base = part.replace(/\.(png|svg|webp|jpg|ico)$/, "");
    if (!base) continue;
    const words = base.split(/[-_.\s]+/).filter(Boolean);
    tries.push(words.join(""));
    const meaningful = words.filter((w) => !filler.has(w));
    tries.push(meaningful.join(""), ...meaningful);
  }
  for (const t of tries) {
    if (!t) continue;
    const slug = aliases[t] ?? t;
    if (has(slug)) return slug;
  }
  return "";
}

/** A stable color for letter tiles. */
export function letterColor(name: string): string {
  const palette = ["#60a5fa", "#a78bfa", "#2dd4bf", "#fbbf24", "#f472b6", "#4ade80", "#fb923c", "#93c5fd"];
  let h = 0;
  for (const ch of name) h = (h * 31 + ch.charCodeAt(0)) >>> 0;
  return palette[h % palette.length];
}
