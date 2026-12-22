<p align="center">
  <img src="web/public/favicon.svg" width="72" alt="Mindon logo: an arch with a glowing blue lamp and a star above it">
</p>

<h1 align="center">Mindon</h1>

<p align="center">
  Self-hosted monitoring for homelabs and small servers.<br>
  Server metrics, Docker containers, logs, uptime checks, image updates and a start page in <b>one app</b>, linked together.
</p>

<p align="center"><img src="docs/screenshots/overview.png" alt="Mindon overview: summary cards, a systems table with CPU, memory and disk meters, and a recent events feed" width="900"></p>

> *Mindon* is Quenya for "tower", after the Mindon Eldaliéva, whose lamp could be seen from far away.

**Status:** all six phases on [the roadmap](#roadmap) are done: metrics, logs, uptime and status pages, incidents, users and API, and image updates with a start page.

## Quick start (60 seconds)

On the machine that will run Mindon:

```bash
curl -fsSLO https://raw.githubusercontent.com/aljaz-h/mindon/main/deploy/docker-compose.yml
```

```bash
docker compose up -d
```

Get the one-time setup code from the log:

```bash
docker logs mindon
```

Open `http://YOUR-SERVER:8090`, enter the code, create the admin account, and the host plus its containers appear within seconds. That is the whole setup: one container, no config file, no database server. (The code means a stranger who finds a fresh hub before you do can't claim it.)

On a server reachable from the internet, read [Running on a VPS](#running-on-a-vps) first.

The compose file is short enough to paste:

```yaml
services:
  mindon:
    image: ghcr.io/aljaz-h/mindon:latest
    restart: unless-stopped
    ports: ["8090:8090"]
    volumes:
      - mindon-data:/data
      - /var/run/docker.sock:/var/run/docker.sock:ro
      - /proc:/host/proc:ro
      - /sys:/host/sys:ro
volumes:
  mindon-data:
```

### Add more servers

Click **Add server**, give it a name, and copy one of the three snippets (Docker Compose, one-liner, or a static binary with systemd) to the other machine. The agent dials *out* to the hub over WebSocket, so you never open ports or expose the Docker socket on that machine. The dialog flips to "connected" by itself as soon as the agent starts.

<p align="center"><img src="docs/screenshots/add-server.png" alt="Add a server dialog with a Docker Compose snippet and a waiting-for-agent status" width="760"></p>

### Updating

Pull the new image and recreate the container; your data stays in the `mindon-data` volume:

```bash
docker compose pull && docker compose up -d
```

Images on `ghcr.io/aljaz-h/mindon` and `ghcr.io/aljaz-h/mindon-agent`:

| Tag | What it is |
|---|---|
| `latest` | The newest release. Use this. |
| `0.5.1`, `0.5` | A fixed release, or the newest patch of a minor version. Pin one to choose when you update, or to go back. |
| `edge` | Every commit on `main` that passed CI. Newest features, least tested. |

Settings → About shows when a new release is out. Agents installed as a binary (not Docker) update from there with one click.

### Try it without servers

```bash
make demo
```

This builds everything and starts the hub with five fake servers, 43 containers, 30 days of history and live updates. Sign in with `demo@mindon.local` / `mindon-demo`. In demo mode the Add server dialog has a **Simulate connect** button.

## What you get today

| | |
|---|---|
| **Overview** | Servers, containers, a live systems table with CPU / memory / disk meters, network, temperature and uptime, and a feed of recent events (agent connects, container starts, crashes, OOM kills, health changes). |
| **Server detail** | Host facts, charts with axes and tooltips for CPU, memory (used and cache), disk I/O (read and write), network (in and out), temperature and disk usage over 1h, 12h, 24h, 7d and 30d, Docker CPU, memory and network per container stacked with a filter, a usage chart per filesystem, more behind ⋯ (CPU time per state and per core; disk utilization, I/O time, queue depth and wait; traffic and totals per interface), and a sortable containers table that spots crash loops and containers near their memory limit. |
| **Disk health** (optional) | What SATA and NVMe drives say about themselves (SMART): healthy, wearing out or failing and why, temperature, life used and hours. A built-in alert when a drive needs replacing. Sleeping disks are left asleep. |
| **GPUs** | NVIDIA cards: usage, memory, temperature and power, live and over time. |
| **Containers** | Every container on every server, grouped by host, with fuzzy search. |
| **Dashboard** | One page with the summary, your service tiles (with live status), servers, monitors and recent events. |
| **Logs** | Live tail of any container (last 300 lines, then follow) at 1,000+ lines/s without stutter; plain or regex search; levels detected from JSON, logfmt, `ERROR`/`WARN`/`[error]` prefixes and stderr; stack traces grouped into one entry; pretty JSON on expand; pause/resume; split view with up to 4 containers; download as `.log`; local timestamps. Containers grouped by stack with app icons and health badges, a hover card with the last hour, live CPU/memory/network/disk above the lines, a summary per server (Docker's disk use and what's reclaimable), time ranges (live, last 15 minutes to 24 hours, or a custom range), stdout/stderr and multi-level filters (fatal and trace included), a ⋮ menu with single-key shortcuts (pin, clear, download, copy, inspect with secrets masked), earlier containers with the same name, Ctrl+F to search, and view options per browser in Settings → Log viewer (font size, wrap, timestamps and formats, level dots, stdout/stderr labels, compact, fold repeated lines, readable JSON, the app's own colours). |
| **Stored logs** | Optional, per server or per container: kept as one SQLite file per day with full-text search, so a search over a week of 5 million lines answers in well under a second. "Jump to a time" shows what was logged around any moment. Retention and a daily size cap are set in Settings. |
| **Log alerts** | A regex and a count in a window (e.g. `OOM|killed` 3× in 5 minutes on `api`) fires an event on the overview and a message on your default notification channels. |
| **Container actions** | Start, stop, restart, pull & recreate, remove (with confirmation) and a shell in the browser (xterm.js). Off by default, turned on per server, admins only, every action in the audit log. |
| **Monitors** | HTTP(S) (status codes, keyword, JSON path, headers, body, basic/bearer auth), TCP port, ping, DNS, SSL certificate expiry, domain expiry (RDAP), push/heartbeat URLs for cron jobs, and Docker container running/healthy. Per-monitor interval, retries before "down", a faster retry interval while confirming, jittered scheduling, response-time history (1h to 90d), groups, tags and maintenance windows (one-off, daily or weekly). |
| **Suggestions** | Mindon reads your containers' published ports, Traefik `Host()` rules, Caddy labels and health checks and offers ready-made monitors, already linked to the container. |
| **Notifications** | Discord, Slack, Telegram, ntfy, Gotify, email (SMTP), webhooks with your own body template, **push to your phone or browser** (no extra app, encrypted from the hub to the device), and through one URL: Pushover, Matrix, Teams, Signal, Mattermost, Home Assistant, PagerDuty and [more](https://shoutrrr.nickfedor.com/latest/services/overview/). A test button per channel. One message when an incident opens, one if it gets worse, one when it's over; never one per check or per related alert. Channel settings are encrypted at rest. |
| **Incidents** | When something breaks, related alerts become one incident with a timeline from 15 minutes before: the memory climb, the OOM kill, the error in the logs, the failed check, and a likely cause with its evidence ("Container api hit its memory limit"). Acknowledge, silence, add notes, or post to a status page. A red banner on the overview while it lasts. |
| **Alert rules** | Thresholds with a "for" time on all or specific servers, containers and monitors: CPU, memory, disk, temperature, GPU temperature and memory, disks that are failing or wearing out, offline, container memory against its limit, crashes, restart loops, failing health checks, response time, certificate days. Flapping alerts mute themselves; silences and quiet hours (warnings only) keep the night quiet. |
| **Status pages** | Public pages at `/status/<name>` or on your own domain: groups, 90-day uptime bars, incident posts, light, dark or automatic theme. Visitors never see URLs, hosts or error messages. |
| **Agents** | One-command enrollment with single-use tokens that expire in an hour, permanent per-agent keys stored hashed, revoke by removing the server, 10 minutes of buffering while the hub is unreachable, reconnect with backoff and jitter. |
| **Live everything** | One multiplexed WebSocket per browser tab; nothing reloads. |
| **⌘K** | Jump to any server, container or page, or run an action: add a monitor, server or user, create an API key, back up now, acknowledge an incident, pause or check a monitor, silence a server, restart a container. `g o`, `g s`, `g c`, `g l`, `g m`, `g i` shortcuts; `/` searches the log pane. |
| **Users and sign-in** | Admins, editors (monitors, rules, status pages, incidents) and read-only viewers. Two-factor sign-in with any authenticator app plus 10 single-use recovery codes. Optional single sign-on with any OpenID Connect provider (Authentik, Authelia, Keycloak, Pocket ID, Google…). |
| **API** | Every screen is built on a REST API, described at `/api/openapi.json`. API keys act with their own role, never more than their owner's. |
| **Prometheus** | `/metrics` exposes servers, filesystems, containers, monitors (up, latency, uptime, certificate days) and open incidents for Grafana or alerting you already have. |
| **Badges** | SVG badges for status pages and the monitors on them: status, uptime (24h or 30d) or response time, for READMEs and wikis. |
| **Backups** | Download a backup or restore one from Settings; scheduled backups to a folder or any S3-compatible bucket (AWS, Backblaze B2, MinIO, Garage, R2), keeping the last N. |
| **Image updates** | Every few hours (6 by default) the hub asks each image's registry whether its tag now points to a newer image, one request per image however many containers use it, without pulling and without counting against Docker Hub's pull limits. Containers with a newer image get an "Update" badge; the Updates page lists them with versions (`1.27.3 → 1.27.4`) when the image is labelled; one notification per new image, never one per check; one click pulls and recreates the container, and "image updated" lands on its timeline (and in an incident's, if one follows). Private registries take a user and token, stored encrypted. Pinned (`@sha256:`) and locally built images are listed as "can't check", never as up to date. |
| **Start page** | Tiles for the apps you run, in groups, each linked to its container and monitor: up or down, response time, CPU and memory, an update badge, and red during an incident. Mindon suggests tiles from Traefik, Caddy and Homepage labels and published ports. Icons work offline: 120 bundled app icons, the site's own icon (fetched once by the hub), an upload, or a letter. Optional public view at `/home` or on its own host name, showing only up or down. ⌘K finds services. |
| **Updates** | Settings → About says when a new release is out (a small notice in the sidebar too), and remote agents installed from the binary update themselves with one click, checksum-verified. |
| **Phone and PWA** | Every page works on a phone; add Mindon to your home screen for a full-screen app. |

<p align="center"><img src="docs/screenshots/incident.png" alt="Incident timeline: API is down, with the OOM kill, exit code 137, failed checks and heap errors from the logs, the likely cause 'Container api hit its memory limit', a memory sparkline and the linked monitor, container and host" width="900"></p>

<p align="center"><img src="docs/screenshots/server.png" alt="Server detail page with six metric charts and a containers table" width="900"></p>

<p align="center"><img src="docs/screenshots/logs.png" alt="Logs viewer: containers grouped by server on the left, a live tail with level chips and counts, and a restart badge" width="900"></p>

<p align="center"><img src="docs/screenshots/monitors.png" alt="Monitors list grouped by Public, Certificates and Home, with a strip of recent checks, uptime for 24 hours and 30 days, and response time per monitor" width="900"></p>

<p align="center"><img src="docs/screenshots/monitor.png" alt="Monitor detail: down for 3 minutes with HTTP 502, uptime and response-time cards, recent checks, a response-time chart, status changes and notifications sent" width="900"></p>

<p align="center"><img src="docs/screenshots/start.png" alt="Start page: service tiles grouped into Home, Media, Public and Lab, each with its icon, up status, response time, CPU and memory and an update badge; the API tile is red during an incident" width="900"></p>

<p align="center"><img src="docs/screenshots/updates.png" alt="Updates page: six containers with newer images, each with its version change such as 1.124.0 → 1.124.2 and an Update button" width="900"></p>

<p align="center"><img src="docs/screenshots/status-page.png" alt="Public status page in light theme: overall state, an open incident, and 90-day uptime bars per service" width="700"></p>

<p align="center"><img src="docs/screenshots/settings.png" alt="Settings, API tab: two API keys, one viewer key for Prometheus and one editor key for Home Assistant with an expiry date, and a link to the OpenAPI reference" width="900"></p>

<p align="center"><img src="docs/screenshots/phone.png" alt="Mindon on a phone: a top bar with menu and search, the overview with a red 'API is down' banner linked to the container that hit its memory limit" width="320"></p>

## How it compares

| | Mindon | Beszel | Dozzle | Uptime Kuma |
|---|---|---|---|---|
| Host and container metrics with history | ✅ | ✅ | – | – |
| Live Docker logs | ✅ | – | ✅ | – |
| Stored, searchable logs | ✅ | – | – | – |
| Uptime checks, notifications and status pages | ✅ | – | – | ✅ |
| Monitors suggested from your containers | ✅ | – | – | – |
| Incidents that link checks, containers, logs and metrics | ✅ | – | – | – |
| Image update checks | ✅ | – | – | – |
| Start page of your services with live status | ✅ | – | – | – |
| Agents dial out (no open ports) | ✅ | optional | – | n/a |
| Containers to run for a single server | 1 | 2 | 1 | 1 |

All three are great tools; Mindon's point is having them in one place, tied together, so that when a site goes down you see the container that crashed and the memory that ran out on the same screen.

## Configuration

Everything has a default. Set these only if you need them:

| Variable | Default | What it does |
|---|---|---|
| `MINDON_ADDR` | `:8090` | Listen address |
| `MINDON_DATA` | `/data` in the image, `./data` otherwise | Database and secret key |
| `MINDON_PUBLIC_URL` | from the browser's address | URL agents use, e.g. `https://mindon.example.com` |
| `MINDON_LOCAL_AGENT` | `true` | Monitor the hub's own machine |
| `MINDON_LOCAL_NAME` | host name | Name of the hub's own machine |
| `MINDON_DOCKER_SOCKET` | `/var/run/docker.sock` | Docker or Podman socket |
| `MINDON_RETENTION_RAW` / `_1M` / `_1H` | `24h` / `7d` / `365d` | How long 10-second, 1-minute and 1-hour data is kept |
| `MINDON_SECRET` | generated into `/data/secret.key` | Key that encrypts notification channel settings (webhook URLs, tokens, SMTP passwords). Back it up with the database; without it those settings can't be read and must be re-entered. |
| `MINDON_DISK_HEALTH` | `false` | Read the health data (SMART) of the hub's own disks, see [Disk health and GPUs](#disk-health-and-gpus) |
| `MINDON_DISABLE_ACTIONS` | `false` | Make the built-in agent refuse container actions and shells, whatever the settings say |
| `MINDON_TRUSTED_PROXIES` | private addresses | Who may set `X-Forwarded-For`: `none`, `cloudflare` (Cloudflare in front of your proxy), or addresses/CIDRs such as `172.18.0.0/16` |
| `MINDON_SETUP_CODE` | random, printed on first start | Fixed setup code for scripted installs |
| `MINDON_UPDATE_CHECK` | `true` | Look for new releases on GitHub once a day (nothing about you is sent) |
| `MINDON_IMAGE_UPDATES` | `true` | Check container images for updates (schedule in Settings → Updates). Needs access to the registries your images come from |
| `MINDON_METRICS_PUBLIC` | `false` | Serve `/metrics` without an API key, for a scraper on a trusted network |
| `MINDON_OIDC_ISSUER` | – | Turns on single sign-on, e.g. `https://auth.example.com/application/o/mindon` |
| `MINDON_OIDC_CLIENT_ID` / `_CLIENT_SECRET` | – | The client registered at your provider; redirect URL `https://<mindon>/api/auth/sso/callback` |
| `MINDON_OIDC_NAME` | `single sign-on` | Button text: "Sign in with …" |
| `MINDON_OIDC_SIGNUP_ROLE` | – | `viewer`, `editor` or `admin` to create accounts for new people on first sign-in; empty means only existing users (matched by verified email) can use SSO |
| `MINDON_OIDC_DISABLE_PASSWORD` | `false` | Hide the password form (`/?password=1` still shows it, so you can't lock yourself out) |

Agent variables: `HUB_URL`, `TOKEN` (first start only), `KEY_FILE` (default `/var/lib/mindon-agent/key`), `DOCKER_SOCKET`, `INSECURE=true` to allow a hub without HTTPS, `DISABLE_ACTIONS=true` to refuse container actions and shells on that machine, `DISK_HEALTH=true` to read the disks' health data, `DISABLE_UPDATE=true` to refuse self-updates (agents in a container never self-update; pull a new image instead).

Log storage (retention, default 7 days, and a daily size cap, default 500 MB) is set in **Settings → Log storage**; stored logs live in `/data/logs/YYYY-MM-DD.db`.

Prefer a file? Copy [`deploy/.env.example`](deploy/.env.example) to `.env` next to your `docker-compose.yml`, uncomment what you need and add `env_file: .env` to the service. Nothing in it is required: the hub generates its own secret key.

### Disk health and GPUs

**Disk health** is off by default, because reading it takes raw access to the disks. To turn it on, pass the disks to the container (the hub's, or an agent's with `DISK_HEALTH`):

```yaml
    environment:
      MINDON_DISK_HEALTH: "true"        # DISK_HEALTH on an agent
    cap_add: [SYS_RAWIO, SYS_ADMIN]     # SATA needs the first, NVMe the second
    devices:
      - /dev/sda
      - /dev/nvme0
```

The agent installer does it with `--disk-health`. Virtual disks (most VPSs) and many USB or RAID adapters have no health data to read.

**NVIDIA GPUs** show up on their own when the agent can run `nvidia-smi`. The agent installed as a binary can. In Docker, install the [NVIDIA Container Toolkit](https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html), use the `-nvidia` image tag (`ghcr.io/aljaz-h/mindon:latest-nvidia` or `mindon-agent:latest-nvidia`) and add `gpus: all` to the service.

### Push notifications

Settings → Notifications → **Turn on**, on each phone or browser. It needs HTTPS, and on an iPhone or iPad Mindon has to be added to the Home Screen first. The hub sends through the browser maker's push service (Google, Apple, Mozilla or Microsoft), so it needs internet access for this; that service sees when a device gets a message, not what it says.

### Users, passwords and two-factor sign-in

Settings → Users (admins): add people with a username, an optional email, a role (**viewer** reads, **editor** also manages monitors, rules, status pages and incidents, **admin** does everything) and a starting password. Unless you untick it, that password is temporary and they choose their own at the first sign-in. **Set password** gives someone a new one.

Two-factor sign-in (Settings → Account → Turn on) is standard TOTP: Mindon makes the secret, shows it as a QR code to scan with any authenticator app (Aegis, 2FAS, 1Password, Google Authenticator…), and asks for one code to confirm. You don't create or paste any key yourself. You get 10 one-time recovery codes; the secret is stored encrypted with the hub key.

Locked out, or lost your phone? On the server:

```sh
docker exec mindon mindon reset-password admin               # prints a temporary password
docker exec mindon mindon reset-password --disable-2fa admin # also turns off 2FA
```

### Monitors, notifications and status pages

- **Down means "N failed checks in a row"** (Retries, default 3). While confirming, checks run every Retry interval (default 20 s), so a site that goes down is reported within interval + (retries − 1) × retry interval, never later than interval × retries. You get one message when it goes down and one when it's back, with how long it was down.
- **Maintenance windows** pause notifications for the monitors they cover; checks keep running and maintenance time doesn't count against uptime.
- **Push monitors** give you a URL such as `https://mindon.example.com/push/abc123`. Call it from your job (`curl -fsS -m 10 --retry 3 <url>`); no call within the interval means down. Add `?status=down&msg=…` to report a failure yourself.
- **Domain expiry** uses public RDAP (rdap.org), so it needs internet access; everything else works offline.
- **Custom domains for status pages:** set the domain on the page, point DNS at your reverse proxy and forward it to Mindon with the original `Host` header. Mindon serves that page on `/`.

### Image updates

- **How it decides:** the agent reports which image each container was created from (`nginx:1.27`) and that image's digest. The hub asks the registry for the digest the tag points to now (a `HEAD` request, which Docker Hub doesn't count as a pull). Different means an update. So `latest` and `1.27` get updates; `1.27.3` only if it was re-pushed.
- **Skip a container** with the label `mindon.updates=false`. Pinned digests and images you built yourself can't be checked and say so.
- **Private registries:** Settings → Updates → Add registry (`ghcr.io`, `registry.lan:5000`, …) with a user and a token that can read. Docker Hub works without one; adding yours raises its rate limit. An HTTP-only registry on your network needs "Plain HTTP".
- **Updating** uses the container's pull and recreate action, so it needs container actions turned on for that server and an admin. Compose users can also run `docker compose pull && docker compose up -d` as usual; the badge clears either way.
- **Agents before 0.6.0** don't report digests: their containers are listed as "can't check" with a note to update the agent.

### Start page

- Open **Start**, then **Edit**: add the suggested services with one click, or add tiles yourself. Link a tile to a container and a monitor to get its live status.
- **Homepage labels** (`homepage.name`, `.href`, `.description`, `.icon`, `.group`) are read too, so a stack already labelled for Homepage needs nothing new.
- **Public view:** admins can make the page public at `/home`, or give it its own host name (point it at Mindon like a status page domain). Visitors see the tiles marked public, with up or down only.

### API, Prometheus and badges

- **API keys:** Settings → API → New key. Send it as `Authorization: Bearer mdk_…`. A key has a role (viewer, editor, admin) capped at yours, an optional expiry, and can't change accounts, users or keys. The full API is described in OpenAPI 3.1 at `/api/openapi.json`.
- **Prometheus:**

  ```yaml
  scrape_configs:
    - job_name: mindon
      authorization:
        credentials: mdk_your_viewer_key
      static_configs:
        - targets: ["mindon.example.com:443"]
      scheme: https
  ```

- **Badges** work for published status pages and the monitors on them:
  `/api/public/badge/<page>` (overall), `/api/public/badge/<page>/<monitor id>` (status), add `?type=uptime&window=24h` or `?type=latency`, and `&label=…` to rename it.

### Backups and restore

A backup is one compressed SQLite file with everything except stored logs. Secrets inside stay encrypted, so **also keep `secret.key`** (or your `MINDON_SECRET`). Restoring checks the file, keeps the current database as `mindon.db.before-restore-<time>`, and restarts the hub in place. From the command line:

```bash
curl -H "Authorization: Bearer mdk_admin_key" -o mindon.db.gz https://mindon.example.com/api/backups/download
```

### Running on a VPS

1. **Don't publish port 8090 to the internet.** Docker's published ports bypass `ufw` and most host firewalls. With a reverse proxy on the same host, publish it on localhost only: `ports: ["127.0.0.1:8090:8090"]`. With the proxy in the same Docker network, remove `ports` entirely.
2. **Use HTTPS** through Caddy, Traefik or Nginx (below). Remote agents refuse plain `ws://` anyway.
3. **Create the admin right away** with the setup code from `docker logs mindon`.
4. **Turn on two-factor sign-in** under Settings → Account.
5. **Rate limits:** sign-ins are limited per address (10 per 5 minutes) and per account (30 per 15 minutes). Mindon takes the visitor's address from `X-Forwarded-For` only when the request comes from a private or loopback address, i.e. your proxy. If something else can reach the hub from a private address, list your proxy explicitly: `MINDON_TRUSTED_PROXIES=172.18.0.0/16`.
6. **Back up** `secret.key` together with the database (Settings → Backups).

Monitors refuse link-local addresses (`169.254.0.0/16`, `fe80::/10`) and other cloud metadata endpoints, so an editor can't use a monitor to read your VPS provider's instance credentials.

### Open to the internet (without a VPN)

Mindon is built to sit on a public address behind a reverse proxy: everything except status pages, badges, the start page's public view, push URLs and agent connections needs a signed-in account; sign-ins are rate limited per address and per account; sessions are `HttpOnly` cookies with CSRF tokens; and the first admin needs the setup code from the log. What protects you most is still in your hands:

- **Turn on two-factor sign-in** for every admin, and use long passwords.
- **Keep container actions off** on servers where you don't need them, or set `MINDON_DISABLE_ACTIONS=true` / `DISABLE_ACTIONS=true`. An admin account can open a shell in your containers; the hub can also read the Docker socket, which on Linux is as good as root on that host.
- **Behind Cloudflare,** set `MINDON_TRUSTED_PROXIES=cloudflare`. Otherwise the hub sees Cloudflare's address instead of the visitor's, so rate limits and the audit log are per Cloudflare edge rather than per visitor. Use SSL mode **Full (strict)**, and if WAF or bot rules challenge visitors, skip them for `/agent/connect` and `/push/*` (agents and cron jobs can't solve a challenge).
- **CrowdSec or fail2ban:** every refused sign-in is one log line, `level=WARN msg="sign-in failed" ip=… login=… reason=…`, in `docker logs mindon`. Ban on that `ip`; behind Cloudflare, ban at Cloudflare (CrowdSec's Cloudflare bouncer), since your server only ever sees Cloudflare's addresses.
- **Want it private after all?** Put Cloudflare Access (or any sign-in proxy) in front, with a bypass for `/agent/connect`, `/push/*` and, if you publish them, `/status/*`, `/home` and `/api/public/*`.

### HTTPS and reverse proxies

Run Mindon behind Caddy, Traefik or Nginx for HTTPS; agents refuse plain `ws://` unless `INSECURE=true` is set. Make sure WebSocket upgrades pass through.

Caddy:

```
mindon.example.com {
	reverse_proxy mindon:8090
}
```

Nginx:

```nginx
location / {
    proxy_pass http://127.0.0.1:8090;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
}
```

Traefik needs no special settings; WebSockets work out of the box.

## FAQ

**Does it need the internet?** No. Fonts and scripts are bundled, there is no telemetry, and agents only talk to your hub.

**Is the Docker socket safe to mount?** Anything that can talk to the Docker socket can control Docker; mounting it `:ro` does not change that (it only stops the file itself being replaced). Mindon therefore keeps container actions and shells **off** until an admin turns them on for a server, allows them only to admins, writes every one to the audit log, and never stops, restarts or removes its own container. If you never want actions on a machine, set `DISABLE_ACTIONS=true` on its agent (`MINDON_DISABLE_ACTIONS=true` for the hub's own host): the agent then refuses them even if the hub asks.

**Podman?** Point `MINDON_DOCKER_SOCKET` / `DOCKER_SOCKET` at Podman's Docker-compatible socket.

**How much does it use?** Measured on a 4-core VM: the hub idles at about 46 MiB of RAM with the local host and one remote agent, the agent at about 5 MiB. The hub image is about 39 MB and the agent image about 11 MB. Stored logs take roughly 160 bytes per line on disk, including the search index.

**How do I remove a server?** Server page → ⋯ → Remove server. This revokes its agent key immediately.

**What if a host's disks don't show inside the container?** The image reports `/` by default. Mount the host root read-only (`/:/hostfs:ro`) and set `HOST_ROOT=/hostfs` to see every filesystem.

## Development

Requirements: Go 1.27+, Node 22+.

```bash
make            # build web app + hub + agent into ./bin
make test       # Go tests (race detector) + web typecheck and unit tests
make e2e        # Playwright flows against a freshly started hub
make demo       # hub with fake data on :8090
make dev        # Vite dev server with hot reload, proxying to the hub on :8090
make docker     # build the hub image
```

Layout: `cmd/hub` and `cmd/agent` are the two binaries; `internal/agent` holds the collectors shared by the remote agent and the hub's built-in agent; `internal/hub/*` is the hub (store, API, gateway, ingest, live updates); `web/` is the React app that gets embedded into the hub binary. Design decisions are recorded in [docs/decisions.md](docs/decisions.md).

## Roadmap

1. ✅ Hub, local agent, remote agents, live metrics
2. ✅ Logs: live tail, search, optional storage with retention, log alerts, container actions and shell
3. ✅ Uptime checks, notifications (Discord, Telegram, ntfy, Gotify, Slack, email, webhooks, web push and more), public status pages
4. ✅ Alert rules and incidents: one timeline that links metrics, container events, logs and checks, with a likely cause
5. ✅ Polish: roles, 2FA, single sign-on, API keys and OpenAPI, backups, Prometheus endpoint, badges, agent self-update, phone layouts and PWA
6. ✅ Image updates (replacing What's Up Docker, Diun or Watchtower's checks) and a start page (replacing Homepage, Homarr or Heimdall)

## License

MIT. The bundled app icons come from [Simple Icons](https://simpleicons.org) (CC0); the brands and logos belong to their owners and are shown only to label links to their apps.
