# Changelog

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
