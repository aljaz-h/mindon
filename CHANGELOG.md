# Changelog

## 0.10.0 (2026-12-22): push notifications, disk health, GPUs, tidier logs

### Added
- **Push notifications** on phones and desktops, without another app: Settings → Notifications → Turn on, on each device. Messages are encrypted from the hub to the device. Needs HTTPS; on an iPhone, add Mindon to the Home Screen first.
- **More notification services** through one URL (shoutrrr): Pushover, Matrix, Teams, Signal, Mattermost, Rocket.Chat, Zulip, Google Chat, Home Assistant, Opsgenie, PagerDuty, Bark, Twilio, Pushbullet and others.
- **Disk health** (SMART) for SATA and NVMe drives: healthy, wearing out or failing and why, temperature, life used, hours. Off by default because it needs raw access to the disks; see "Disk health and GPUs" in the README. A new built-in alert rule fires when a drive is failing or wearing out.
- **NVIDIA GPUs:** usage, memory, temperature and power charts, and alert rules on GPU temperature and memory. In Docker, use the new `-nvidia` image tags.
- **App colours in live logs:** lines keep the colours the app wrote. Can be turned off in the view options.

### Security
- **Single sign-on checks the ID token's signature** with the provider's published keys (or the client secret, for providers that sign with it; it then has to be at least 32 characters). Unsigned tokens are refused.

### Accessibility
- Every main page is checked against WCAG 2.1 AA with axe-core in the tests, and what it found is fixed.

### Fixed
- **Container CPU is a share of the server, 0-100%,** as it was labelled. It was shown the way Docker counts it (100% = one core), so on a server with several cores the Docker CPU chart could add up to far more than the server's own CPU. History is converted on the first start. **If you made an alert rule on container CPU, check its threshold:** 80% now means 80% of the whole server, not of one core.
- Log levels written the Serilog way (`[INF]`, `[WRN]`, `[22:14:02 ERR]`: Sonarr, Radarr, Jellyfin and others) are recognised instead of "Unknown". Stored lines keep the level they were saved with.
- Agent versions no longer read "vv0.9.0".
- CPU charts never draw an axis above 100%.
- Settings no longer scrolls sideways on phones.

### Changed
- **Log pane:** one ⋮ menu holds everything for the container, including Restart, Stop, Shell, Pull & recreate and Remove. "All stored logs" and "Jump to a time" moved into the time range menu, replacing the separate Live / Stored switch.
- Filtering by level says so in words, with a "show all" link. Copy, download, pin and clear confirm with a short message.
- The single-key log shortcuts (P, D, C, I) can be turned off in Settings → Log viewer.
- **Server page:** the time range, layout and ⋯ buttons stay at the top right.
- **Containers, one table:** the image sits under the name, and Health and Ports are hidden when no container has them, so it fits without scrolling.
- Phones: a compact dashboard summary, a shorter log header and level buttons in one scrolling row.

## 0.9.0 (2026-12-19): one dashboard, server controls, a fuller log viewer

### Added
- **Dashboard.** Overview and Start are one page now: the summary, your **Services** tiles (edit them in place, suggestions included), servers, monitors and recent events. `/start` links land there.
- **Server ⋯ menu:** Alerts, Edit (name and tags), **Pause**/Resume, Copy name, Copy host and Delete. A paused server's agent stays connected, but nothing it sends is stored, it isn't shown as live, and alert rules skip it (what fired for it resolves).
- **Chart layout** per browser (the sliders button): all charts or one per **tab**, two columns or **full width**. The time range is a dropdown.
- **Log pane ⋮ menu** with shortcuts: Search (Ctrl F), Pin (P), Clear (Ctrl Shift L), Download (D), Copy logs (C), Copy a link, and **Inspect** (I): the container's `docker inspect`, admins only, with environment values that look like secrets masked by the agent before they leave the host.
- **Pinned containers** at the top of the Logs list.
- **Time range and filters** next to Following:
  - **Time range:** Live, the last 15 minutes, hour, 6 hours or 24 hours, or a custom range (from stored logs when kept).
  - **Streams:** stdout, stderr or both.
  - **Levels:** several at once.
  - The level buttons work the same way: click one to see only it, click more to add them.
- **Fatal and Trace levels** (FATAL, panic, critical; TRACE; pino 60 and 10) besides Error, Warn, Info, Debug and Unknown. Stored logs written earlier read the same.
- **Container history:** when a container has been replaced (compose up, an update), a count next to its name lists every container that had the name, with its id, image, state and age. Picking an earlier one shows its stored logs.
- The log header shows CPU against the server's cores and memory against the container's limit or the server's RAM.

### Changed
- The sidebar ends in one row: who's signed in (with Sign out) and a settings cog.
- The pause button in a log pane reads **Following** / **Paused**; "Live" is the time range.

## 0.8.0 (2026-12-18): detailed charts, a richer log viewer, one settings page

### Added
- **Charts with axes and a tooltip.** Every chart has a value axis and a time axis. Hovering (or dragging a finger) shows the time and every series' value, sorted, with a total; with many containers the tooltip spreads over columns and stays on screen.
- **Per-container charts on each server page:** Docker CPU, memory and network I/O, every container stacked with the busiest on top, filterable by name (`GET /api/systems/{id}/container-metrics`).
- **Memory shows cache and buffers** stacked on used memory, disk I/O is split into read and write, network into received and sent, and **every filesystem gets its own usage chart**.
- **More charts behind ⋯** on CPU, Disk I/O and Network, in a side panel with its own time range:
  - CPU: time per state (user, system, I/O wait, steal, IRQ, softIRQ, nice, guests, idle), all cores together, and each core on its own.
  - Disks: read and write, utilization, I/O time, queue depth and average wait, per disk.
  - Network: download and upload per interface, and the cumulative totals.
  Agents 0.8 send these each sample; the hub stores one point a minute and one an hour (`GET /api/systems/{id}/detail`, migration 0009). Older agents keep working without them.
- **Docker version and Docker's disk use** (images, build cache, containers' own files, and what pruning would free), refreshed every 15 minutes.
- **Logs page:**
  - Clicking a server's name shows its **summary**: CPU and memory over the last hour with average and peak, disks, Docker's disk use and what's reclaimable, and its containers.
  - **Hovering a container** shows its last hour of CPU and memory, its status, when it was created, its uptime, and "Open beside".
  - **Live stats** above the lines: network and disk rates, CPU and memory with the last hour as bars.
  - **Health badges** on container icons (healthy, unhealthy, starting).
  - **Line options**: level as a word or a dot, stdout/stderr labels, 12- or 24-hour time, date formats, font size, soft wrap, compact rows, highlight errors, fold repeated lines, readable JSON.
  - **Ctrl+F (⌘F) searches the logs** instead of the page (can be turned off).
  - Container list options: show stopped containers, group by stack, app icons.
- **An account menu** at the bottom of the navigation (and in the phone menu): who's signed in, your account settings, and **Sign out**, which before was only on the Account settings card and in ⌘K.
- **App icons** for containers from the bundled set (matched by the image's own name or the container's name, never fetched).
- **Containers page:** Health and Ports columns, and a **One table** layout with a Server column, an Updated column and sortable columns.
- **One settings page with a grouped menu:** *You* (Account, Log viewer, API keys), *This hub* (Security, Users, Notifications, Log storage, Image updates, Backups, Agents, Audit log), and About.
  - **Security** shows who can get in and what they can do: login, two-factor use (and admins without it), single sign-on, container actions per server (with switches), trusted proxies, `/metrics`, API keys, published status pages and where the encryption key comes from (`GET /api/security`).
  - **Log viewer** holds every display option with a live preview.

### Fixed
- **The live log view dropped lines** that shared a millisecond with the line before them across two chunks, or stderr lines arriving just behind stdout. Every line is kept now; only a resumed stream skips what it already has.
- **A replaced container (compose up, an update) is followed within seconds** in an open log pane; before, it could take half a minute or more.

### Changed
- The "−24h … now" line under charts is replaced by the time axis.
- The demo has container and detail history, Docker figures and a second filesystem, so every chart has something to show.

## 0.7.1 (2026-12-14): stacks in the log viewer, safer behind Cloudflare

### Added
- **`MINDON_TRUSTED_PROXIES=cloudflare`** for Cloudflare in front of a reverse proxy. The hub then rate limits and audits the visitor's address instead of Cloudflare's edge. A request that skips Cloudflare can't forge its address this way.
- **Failed sign-ins are logged** (`level=WARN msg="sign-in failed" ip=… login=… reason=…`) so CrowdSec or fail2ban can ban repeat guessers. Wrong two-factor codes and rate-limited attempts are logged too.
- **HSTS:** over HTTPS the hub tells browsers to use HTTPS only, for a year.
- README: "Open to the internet (without a VPN)", with what's protected and what to set up.
- The Logs page's container list is grouped by stack too: compose project, `mindon.group` label or shared name prefix, collapsible per server (remembered per browser), busiest containers first. A collapsed stack still shows the container you're reading; searching shows a flat ranked list and also matches stack names.
- Stacks created by Coolify, whose compose projects are generated ids, are titled with Coolify's resource name instead.

### Fixed
- The end-to-end test of signing out and back in no longer races the app's own redirect.

## 0.7.0 (2026-12-13): users with usernames, stack grouping, stored-log fix

### Added
- **Usernames.** Accounts sign in with a username or their email. Email is now optional; existing accounts keep their email as their username, which can be changed in Settings → Account.
- **Users you create choose their own password.** An admin adds a user with a username, an optional email, a name, a role and a starting password. By default that password is temporary: at the first sign-in the person must pick a new one before anything else opens. Admins can edit anyone's username, email and name, and **Set password** (optionally temporary again, optionally turning off two-factor sign-in).
- **Locked out?** `docker exec mindon mindon reset-password USERNAME` prints a temporary password; `--disable-2fa` also turns off two-factor sign-in. Run it without a name to list the accounts.
- **Containers grouped by stack.** On each server, containers are grouped by compose project (or swarm stack, or a `mindon.group=<name>` label you set), with unlabelled containers that share a name prefix (`immich_server`, `immich_redis`) grouped too. Each group shows how many are running and its summed CPU, memory and network, and collapses (remembered per browser). The Updates page uses the same groups.
- `deploy/.env.example` lists the optional settings, with how to generate `MINDON_SECRET`. The hub warns at start when `MINDON_SECRET` is shorter than 32 characters.

### Changed
- The sidebar is split into sections (Infrastructure, Uptime & alerts) with dividers; Updates moved next to Containers.
- Charts follow their column when the window or phone narrows (before, they could only grow), keep their data when they redraw, and can be read by dragging a finger along them.
- Tab bars no longer show scroll arrows, scrollbars are thin and dark throughout, and the Account card's two columns line up.
- Page headers keep their buttons on the right when the subtitle is long.

### Fixed
- **Stored logs and log alerts missed lines.** A line printed in the same millisecond as the one before it (bursts, multi-line output, stack traces), or a stderr line arriving just behind stdout, was taken for a repeat and dropped. In a test container printing two lines at a time, only 1 in 20 of the second lines was stored. Now every line is kept, and after a reconnect exactly the lines already stored are skipped. The live log view was not affected.
- A freshly created admin was shown "Set a password" instead of "Change password" until the page was reloaded.
- Migrations that rebuild a table now run with foreign keys off (SQLite's documented procedure) and check them before committing.

## 0.6.0 (2026-12-10): Phase 6, image updates and a start page

### Added
- **Image updates.** Agents now report each container's image reference, image digest and version label. Every 6 hours (Settings → Updates: 1–168 hours, or off; "Check now" on the Updates page and in ⌘K) the hub asks each registry what the tag points to now, with one `HEAD` request per image, at most 2 at a time per registry. That's free on Docker Hub's pull limit.
  - "Update" badges on containers and start page tiles, a sidebar count, and an **Updates** page with versions (`1.124.0 → 1.124.2`) when the image is labelled.
  - **One notification per new image per container**, grouped per check run, never repeated on re-check.
  - **One-click update** through pull and recreate (admins, container actions on). The container's timeline gets "Container web updated: 1.27.3 → 1.27.4", and the incident correlator shows it; "Container X was just updated" is a likely cause when nothing more specific is found.
  - Docker Hub, GHCR, Quay, GitLab, self-hosted registries (token or basic auth), with **private registry credentials** in Settings → Updates, encrypted with the hub secret.
  - Pinned and locally built images are listed as "can't check". The label `mindon.updates=false` skips a container. `MINDON_IMAGE_UPDATES=false` turns the feature off.
- **Start page.** Groups of tiles for the services you run: name, link, description and icon.
  - Each tile links to a container and a monitor, and shows up or down, response time, CPU and memory, an update badge, and red while it's part of an open incident.
  - **Suggestions** from Traefik and Caddy labels, Homepage's `homepage.*` labels and published ports, added with one click and already linked.
  - **Icons that work offline:** 120 bundled app icons (Simple Icons, CC0) with search, the site's own icon fetched once by the hub, an upload, or a coloured letter.
  - Editors edit and viewers view. ⌘K finds services.
  - An optional **public view** at `/home` or on its own host name shows the tiles marked public, with up or down only.
- Demo mode has outdated images to update, a ready start page, and Traefik and Homepage labels for suggestions.

### Changed
- The blocklist for cloud metadata and link-local addresses is now shared (`netguard`) by monitors, registry checks and favicon fetches.
- Monitor suggestions and start page suggestions use one function to find a container's URL.

## 0.5.1 (2026-12-10): automatic releases

### Security
- **Agent binaries rebuilt with the latest Go 1.26 patch.** 0.5.0's standalone agent binaries were built with Go 1.26.0, which has known standard-library vulnerabilities (`net/http`, `crypto/tls`, `crypto/x509`, `net/url` and others). The Docker images were already built with the latest patch. CI and releases now always install the newest Go 1.26 patch and run govulncheck.

### Changed
- **Releases are automatic.** Changing the version in `internal/version/version.go` (with its `CHANGELOG.md` section) on `main` publishes the release once CI passes: the tag, the `:VERSION`, `:MAJOR.MINOR` and `:latest` images, and the agent binaries. Nobody pushes tags by hand.
- **`:edge` images:** every commit on `main` that passes CI is published as `ghcr.io/aljaz-h/mindon:edge` and `mindon-agent:edge`, versioned like `0.5.1+edge.abc1234`. An edge build counts as its base version, so the update notice appears only once a newer release is out.
- README: an **Updating** section (`docker compose pull && docker compose up -d`) and the image tags.

## 0.5.0 (2026-12-10): Phase 5, polish

The first published release: it also includes everything from the earlier phases (0.1.0 to 0.4.0 in CHANGELOG.md), which were never released on their own.

### Added
- **Roles:** admin, editor (monitors, rules, status pages, incidents) and viewer (read-only), enforced on every route. Settings → Users (admins): add people with an initial password, change roles, reset sign-in (new password, 2FA off, sessions ended), remove. The last admin can't be demoted or removed.
- **Account settings:** display name, password change (other sessions signed out), and the role you have.
- **Two-factor sign-in (TOTP):** QR code and setup key, confirm with a code, 10 single-use recovery codes to download or copy, regenerate or turn off with your password. Replayed codes are refused.
- **Single sign-on (OpenID Connect):** `MINDON_OIDC_ISSUER`, `_CLIENT_ID`, `_CLIENT_SECRET`, with PKCE and nonce; links existing users by verified email, optionally creates new ones with `MINDON_OIDC_SIGNUP_ROLE`, optionally hides the password form.
- **API keys:** per user, with a role capped at the owner's, optional expiry, last use, revoke. Use as `Authorization: Bearer mdk_…`; no CSRF token needed.
- **OpenAPI 3.1 spec** at `/api/openapi.json`, generated from the router and the Go types; a test fails if a route is missing from it.
- **Prometheus `/metrics`:** build info, system CPU/memory/load/network/temperature, filesystems, containers (CPU, memory and limit, restarts, state, health), monitors (up, status, latency, uptime 24h/30d, certificate expiry), open incidents. Needs an API key unless `MINDON_METRICS_PUBLIC=true`.
- **Status badges** (SVG) for published status pages and their monitors: status, uptime (24h/30d) or latency, with an optional label.
- **Backups:** download one, restore one (checked, staged, then applied on a restart in place; the old database is kept), and scheduled backups every N hours to a folder or an S3-compatible bucket, keeping the last N, with a history.
- **Update notice:** a daily check for new releases (`MINDON_UPDATE_CHECK=false` to turn off) shown in the sidebar and in Settings → About.
- **Agent self-update** (`agent.update`): Settings → Agents lists each agent's version and updates binary installs with one click; the agent verifies the SHA-256, checks the new binary runs, swaps it and restarts. Agents in containers or with `DISABLE_UPDATE=true` refuse.
- **⌘K actions:** add monitor, server or user; create an API key; back up now or download a backup; sign out; and, for what you type: acknowledge an incident, pause, resume or check a monitor, silence a server for an hour, restart a container (admins).
- **Phone layouts:** a top bar with menu drawer and search, stacked headers, the logs page showing either the list or one pane, readable log rows.
- **PWA manifest** and icons: add Mindon to a phone's home screen.
- **i18n-ready strings:** `t()` with an English catalogue for the shell, sign-in, settings and palette.
- Settings is now tabbed: Account, Users, Notifications, Logs, Backups, Agents, API, Audit log, About (`/settings?tab=…`).

### Security
- **Setup code:** a fresh hub prints a one-time code in its log, and creating the first admin needs it, so someone who reaches a new install before you can't claim it (`MINDON_SETUP_CODE` sets a fixed one).
- **Forwarded addresses can't be spoofed:** `X-Forwarded-For` is believed only from a private or loopback peer (your reverse proxy), or the ranges in `MINDON_TRUSTED_PROXIES`, and read from the right. Before, any client could send a new address with each request and dodge the sign-in limit.
- **Per-account sign-in limit** (30 per 15 minutes) on top of the per-address one, and on two-factor codes per account, so a botnet or a known password can't buy unlimited guesses.
- **Bounded password hashing:** at most one argon2id hash per CPU core runs at once, so a burst of sign-ins can't run the hub out of memory.
- **Monitors can't reach cloud metadata** (`169.254.0.0/16`, `fe80::/10`, AWS IPv6 and Alibaba endpoints), checked on the resolved address, so an editor can't read the VPS's instance credentials through a JSON-path check.
- **Single sign-on requires HTTPS** for the provider and its token endpoint (plain HTTP only to localhost), since the ID token is trusted because of TLS.
- CI runs `govulncheck` and `npm audit` for the shipped dependencies; the compose file and README warn that Docker's published ports bypass `ufw`.

### Verified
- `make e2e`: an admin adds a viewer who turns on 2FA, signs in again with a code (a replayed code is refused); a viewer API key reads `/metrics` and the API but can't write; back up now, download, and "Add monitor" from ⌘K (`e2e/5-polish.spec.ts`), alongside all earlier flows.
- A live restore: download a backup, add a user, restore the backup, restart from the browser: the hub comes back by itself and the user is gone.
- Unit tests: TOTP against the RFC 6238 vectors, drift and replay; roles and the last-admin rule; API key role capping and expiry; SSO against a fake provider (linking by verified email, sign-up, unverified email refused, forged callback refused); SigV4 against AWS's vectors; backup, prune and staged restore; agent update (hash mismatch, older version, wrong URL); OpenAPI route coverage; metrics and badges.

## 0.4.0 (unreleased): Phase 4, rules and incidents

### Added
- **Incidents** (`/incidents`, `g i`): related alerts become one incident: same server, same monitor, or anything within 2 minutes of the incident's last alert. An outage people can see (a monitor going down) names the incident. Severity escalates (warning → critical); everything resolved resolves the incident.
- **Timeline** per incident: from 15 minutes before it started until now, the correlator collects metric threshold crossings (host CPU, memory, disk; container memory against its limit), container events (die with exit code, OOM, restart, health), warning and error log lines with a few lines of context (stack traces grouped), failed and recovered checks, other alerts on the same things, notifications sent or held back and why, and people's notes, acknowledgements and silences. It is rebuilt every 30 s while the incident is open, so late logs and metrics still arrive.
- **Likely cause with evidence:** OOM kill, or exit 137 with memory ≥ 90 % of the limit → "Container X hit its memory limit"; host memory ≥ 95 % with OOM kills → host out of memory; disk ≥ 98 % → disk full; agent disconnected → host offline; exited with an error and not restarted → crashed; TLS or x509 errors → certificate; "no such host" and lookup errors → DNS. Each cause lists what it was based on.
- **Incident screen** per the mockup: source chips (Container, Logs, Metrics, Uptime, Alert, Notify), inline log snippets with "View in logs", the likely-cause card, a memory sparkline with a marker at the start, what was linked automatically (monitor, container, host, with their state now), the alerts grouped, and notifications. Acknowledge, Silence 1h / Unmute, notes, and **Post to status page** (on every page showing the incident's monitor).
- **Red incident banner** on the overview ("API is down · 4m 12s · Linked: … · Open timeline →"), a count on the sidebar, ongoing incidents in ⌘K.
- **Alert rules** (Incidents → Alert rules): a metric, above/below a threshold, held for a "for" duration, on all or specific servers, containers or monitors, as a warning or critical, to chosen or default channels. Server: CPU, memory, fullest disk, temperature, offline. Container: CPU, memory of its limit, crashed (exited with an error after running), restart loop, unhealthy. Monitor: response time, certificate days left. Seven sensible defaults are created on first start.
- **Notifications per incident, not per alert:** one when it opens, one if it escalates to critical (unless acknowledged), one when the outage is over; never one per check or per grouped alert. Messages carry the incident number and a link.
- **Flap detection:** six state changes in 30 minutes mark an alert as flapping and mute it.
- **Silences** for a server (optionally one container), a monitor or a rule, from 1 minute to 30 days, with a reason; **quiet hours** hold back warnings (never critical alerts) during a daily window in your time zone. Held-back messages are noted on the timeline.
- Overview: the Monitors card and summary now show real monitors (the Phase 1 placeholders are gone), and an Incidents summary card.
- Demo mode replays the `api` OOM kill on every start, so the demo always has a live incident with a cause.

### Changed
- Monitor down/up messages now go through incidents: the same "one down, one back up" as before, grouped with what else went wrong.

### Verified
- **Done when:** `make e2e` (with Docker) creates a container that serves HTTP and grows its memory ~0.5 MB/s under a 64 MB limit, starts it through Mindon, monitors it, and lets the kernel kill it. Mindon opens **one** incident whose timeline has the memory climb, the OOM event (exit 137), a `WARN heap usage` log line and the failed check, with the likely cause **"Container mindon-e2e-hog hit its memory limit"**, reachable from the overview banner (`e2e/4-incidents.spec.ts`, 1.4 min).
- Unit tests: grouping, one notification per incident, escalation and acknowledgement, silences, quiet hours (overnight), flapping, "for" durations, stale data, crash detection that ignores old exited containers and `docker stop`, rule removal, adoption of monitors already down, every likely-cause rule, and correlation that doesn't duplicate on re-runs.

## 0.3.0 (unreleased): Phase 3, uptime and notifications

### Added
- **Monitors** (`/monitors`, `g m`): HTTP(S) with accepted status codes, keyword (or its absence), JSON path with expected value, method, headers, body, basic or bearer auth, redirects and TLS options; TCP port; ping (ICMP, v4 and v6); DNS (A, AAAA, CNAME, MX, NS, TXT, custom resolver, expected answer); SSL certificate expiry; domain expiry over RDAP; push/heartbeat URLs (`/push/<token>`, `?status=down&msg=…`); Docker container running or healthy, through the agents.
- Per-monitor interval, retries before down, retry interval while confirming, timeout; ±5 % jitter and a random first delay; one-off **Test** before saving and **Check now** after.
- **History:** every check for 7 days, hourly for 90 days, daily for 400 days; uptime for 24 h and 30 days; response-time charts for 1h, 24h, 7d, 30d and 90d; a strip of the last checks in the list.
- **Groups, tags, filters** and a **maintenance** planner (one-off, daily, weekly; all or selected monitors) that pauses notifications without counting as downtime.
- **Suggestions** from running containers: Traefik `Host()` rules, Caddy labels, published ports and health checks, pre-linked to server and container.
- **Notifications:** Discord, Slack, Telegram, ntfy, Gotify, SMTP email (STARTTLS, TLS or none) and webhooks with Go-template bodies, custom method and headers. Test button per channel, per-monitor channel choice with defaults, retries with backoff, a log of every delivery. Channel settings encrypted with `MINDON_SECRET` and masked in the API. Log pattern alerts now notify the default channels too.
- **Status pages** (`/status-pages`): groups of monitors, 90-day uptime bars, overall state, incident posts (investigating → identified → monitoring → resolved), light/dark/automatic theme, draft preview, public URL `/status/<slug>` and optional custom domain. Targets and error messages are never public.
- Monitor events (`monitor.down`, `monitor.up`) in the events feed; live updates of status, latency and checks over the existing WebSocket.
- Demo mode: twelve monitors with 90 days of history (one down, telling the `api` OOM story), a maintenance window, a disabled Discord channel, a published status page with incidents. Demo checks never touch the network.

### Verified
- **Done when:** `TestDownDetectedOnceAndRecoveryOnce` takes a real HTTP site down with interval 1 s × 3 retries: down detected and notified after 3 s (limit 3 s), exactly one "down" webhook during the outage however many checks fail, and exactly one "back up" ("Back up after 4s") on recovery; maintenance windows suppress both (`go test -race ./internal/hub/monitor`).
- Playwright: create an HTTP monitor against the hub, a push monitor, a webhook channel whose test message is that push (the push monitor turns up), and a published status page viewed signed out with no targets leaked.
- Every check type against local servers (TLS with a self-signed cert, fake DNS and SMTP servers, RDAP stub); unprivileged ping works inside the hub image.
- Hub image 36.6 MB, agent 10.7 MB. Hub in Docker with 30 monitors (26 HTTP at 20 s, ping, TCP, DNS, push): 46 MiB RAM, ~0 % CPU between checks.

## 0.2.0 (unreleased): Phase 2, logs

### Added
- **Logs viewer** (`/logs`, `g l`): containers grouped by server with ranked fuzzy find; live tail of the last 300 lines, then follow; plain and regex search with highlighting (`/` focuses it); level chips with counts; level detection from JSON/logfmt fields, `ERROR`/`WARN`/`[error]`-style prefixes, glog and Postgres formats, and stderr; multi-line stack traces grouped into one entry; expand a line for pretty JSON, stream and full timestamp; pause and resume (scrolling up pauses, "Latest" jumps back); split view with 2–4 panes, kept in the URL; download what's on screen or the stored history as `.log`; timestamps in the browser's time zone.
- **Stored logs**, per server or per container: one SQLite file per day (`/data/logs/YYYY-MM-DD.db`) with `lines(container_id, ts, stream, level, msg)` and an FTS5 index; retention in whole days (default 7) and a per-day size cap (default 500 MB); stored search; **Jump to time** shows the lines around any moment; followers resume after restarts and reconnects without gaps or duplicates.
- **Log pattern alerts:** regex + count within a window, per server and optionally per container, with a cooldown; firings appear in the events feed and on the container's log pane.
- **Container actions:** start, stop, restart, pull & recreate (only when the image changed, with rollback on failure), remove with confirmation, and a browser shell (xterm.js over WebSocket exec). Off by default, enabled per server, admins only, every attempt in the new **audit log** (Settings). Agents can refuse all actions with `DISABLE_ACTIONS=true` (`MINDON_DISABLE_ACTIONS` for the hub's own host) and never act on their own container.
- **Protocol:** hub → agent `logs.subscribe`, `logs.unsubscribe`, `action.run`, `exec.start|input|resize|close`; agent → hub `logs.chunk`, `action.result`, `exec.output|exit`. Agents announce `features` in `hello`, so older agents get a clear "update the agent" message.
- Server detail: Settings card (actions, log storage), a Logs button per container and a per-container "Store logs" choice. ⌘K lists the Logs page and opens any container's logs.
- Demo mode: realistic logs for every container (JSON access logs, Postgres, Redis, stack traces, an OOM-ing `api`), a week of stored history on `nas-01` and an example alert.

### Verified
- **Tailing 1,000 lines/s stays smooth:** Playwright against a container printing 1,000 lines/s for 13 s: 602 frames in 10 s, p95 frame 16.7 ms, max 16.8 ms, no long tasks, 48 rows in the DOM with 13,400 lines buffered.
- **Stored search over 7 days / 5 M lines < 1 s:** 792 MB across 7 day files; common word, all containers 2 ms; rare words, one container 110 ms; word + level, one container 181 ms; no match 3 ms; latest lines 2 ms (`MINDON_LOGBENCH=1 go test ./internal/hub/logstore -run TestSearchBenchmark -v`).
- Images: hub 33.1 MB, agent 10.7 MB. Hub idle RAM in Docker 45 MiB.
- Actions against a real Docker daemon: logs (multiplexed and TTY), start/stop/restart/remove, exec with resize and exit code, pull & recreate onto a new image; the hub refuses to restart its own container.

## 0.1.0 (unreleased): Phase 1, hub, local agent and live metrics

### Added
- **One-binary hub** (`cmd/hub`) with the React app embedded, SQLite (pure Go, WAL) and no other dependencies.
- **First run:** create the admin account, then the dashboard with the hub's own host already listed.
- **Sign-in:** argon2id passwords, httpOnly SameSite cookies with session rotation, CSRF tokens on every write, login rate limiting, strict Content-Security-Policy.
- **Built-in local agent:** host CPU, memory, swap, per-mount disk usage, disk I/O, network, temperatures, load and uptime; per-container CPU, memory, network, block I/O, state, health and restart count; container lifecycle events.
- **Remote agents** (`cmd/agent`): enrollment with single-use tokens (1 hour), permanent per-agent keys stored hashed, outbound WebSocket only, TLS required unless `--insecure`, 15 s heartbeats, reconnect with exponential backoff and jitter, 10 minutes of buffering while disconnected, protocol version check.
- **Add server dialog:** Docker Compose, one-liner (`install.sh`) and systemd snippets generated by the hub, live "waiting → connected" status with detected hardware.
- **Metrics storage:** raw 10 s samples (24 h), 1-minute (7 d) and 1-hour (365 d) rollups with averages and maxima; late samples from reconnecting agents are rolled up too.
- **Screens:** Overview (summary cards, systems table with meters, recent events), Server detail (host facts, six charts with 1h–30d ranges, sortable containers table), Containers (grouped, fuzzy search), Settings, ⌘K palette and `g`-shortcuts.
- **Live updates** over one multiplexed WebSocket per tab.
- **Demo mode** (`make demo`): five fake servers, 43 containers, 30 days of history, "Simulate connect".
- **Deployment:** hub image (32 MB) and agent image (11 MB), `deploy/docker-compose.yml`, `deploy/install.sh`, CI (lint, tests, e2e, image build and size check) and a multi-arch release workflow.

### Verified
- Fresh `docker compose up` → host and containers visible **2.0 s** after creating the admin (target 15 s).
- Second machine visible **2.4 s** after running the copied compose snippet (target 10 s).
- Idle memory: hub ~46 MiB, agent ~5 MiB.
