# Mindon: notes for coding agents

Mindon is a self-hosted monitoring app replacing Beszel (metrics), Dozzle (Docker logs) and Uptime Kuma (uptime) with one app where everything is linked. Rule #1: **one container to install**, zero config, works offline.

## Status

Phase 1 (hub, local agent, remote agents, live metrics), Phase 2 (logs, stored search, log alerts, container actions and shell), Phase 3 (monitors, notifications, status pages), Phase 4 (alert rules, incidents, correlation) and Phase 5 (roles, 2FA, SSO, API keys, OpenAPI, /metrics, badges, backups, updates, mobile, PWA, i18n) are done. See `CHANGELOG.md`. Work one phase at a time; finish each completely (code, tests, docs, Docker image, CHANGELOG entry), check the phase's "done when", then stop and summarise.

## Commands

- `make` build web + hub + agent into `./bin`
- `make test` Go tests with `-race` + web typecheck and Vitest
- `make e2e` Playwright flows against a fresh hub (`scripts/e2e.sh`)
- `make lint` gofmt + go vet
- `make demo` hub with fake data; sign in with `demo@mindon.local` / `mindon-demo`
- Releasing: bump `Version` in `internal/version/version.go` and add its `## X.Y.Z (date): …` section to `CHANGELOG.md`, then push to `main`; CI (`ci.yml` → `publish.yml`) tags, releases and pushes the images once every check passes. Never push tags by hand. Every other push to `main` publishes the `:edge` images.
- Use `./cmd/... ./internal/... ./deploy ./web` rather than `./...` (keeps `web/node_modules` out of Go tooling)

## Layout

- `cmd/hub`, `cmd/agent`: entry points
- `internal/agent`: collectors shared by the remote agent and the hub's built-in local agent; `client.go` is the remote agent's connection
- `internal/dockerapi`: small Docker Engine API client (no official SDK, see `docs/decisions.md`)
- `internal/protocol`: agent ↔ hub envelope `{v, type, id, ts, payload}` and message types
- `internal/hub/store`: SQLite, embedded migrations in `migrations/NNNN_name.sql` (add new files, never edit applied ones), rollups, retention
- `internal/hub/ingest`: agent messages → store + in-memory snapshots + live broadcasts
- `internal/hub/gateway`: `/agent/connect` WebSocket
- `internal/hub/api`: REST, browser WebSocket (`/api/ws`), sessions/CSRF, static app
- `internal/hub/live`: pub/sub to browser tabs (global + per-topic)
- `internal/hub/relay`: routes hub → agent requests (log streams, actions, exec) to whichever link serves a system: remote gateway, in-process local agent, or demo
- `internal/hub/logs`: log followers (storage + pattern alerts), retention settings; `internal/hub/logstore`: per-day SQLite + FTS5 files
- `internal/logparse`: level detection shared by hub and tests
- `internal/hub/monitor`: check types (`checks.go`), monitor config, and the engine (one goroutine per monitor, retries, maintenance, one notification per state change)
- `internal/hub/rules`: threshold rules evaluated every 10 s over ingest snapshots and monitor state (pending → firing → resolved), default rules, monitor down/up hook
- `internal/hub/incidents`: alert manager (grouping, silences, quiet hours, flapping, one notification per incident), correlator (timeline from 15 min before) and likely-cause rules
- `internal/hub/notify`: notification channels (Discord, Slack, Telegram, ntfy, Gotify, SMTP, webhook) and the async notifier with retries
- `internal/hub/auth`: password hashing, TOTP and recovery codes; `internal/hub/api/oidc.go` is single sign-on, `accounts.go` users, 2FA and API keys
- `internal/hub/api/openapi.go`: route table + reflected schemas for `/api/openapi.json`; `openapi_test.go` fails when a route is missing, so add new routes there
- `internal/hub/backup`: snapshots (`VACUUM INTO`), folder/S3 targets (own SigV4), schedule, staged restore applied at start
- `internal/hub/update`: daily GitHub release check and agent binary lookup; `internal/agent/update.go` is the agent side of `agent.update`
- `internal/hub/secretbox`: AES-GCM sealing of stored secrets with `MINDON_SECRET`
- `internal/hub/demo`: fake systems for `--demo` (monitors answered by `FakeCheck`, never the network)
- `web/src/i18n`: `t()` and the English catalogue (`en.ts`); use it for new UI strings
- `web/`: React 19 + TS + Vite + Tailwind v4 + TanStack Router/Query + uPlot + cmdk + Radix; built into `web/dist` and embedded via `web/embed.go`

## Conventions

- Small functions, focused packages, errors wrapped with context, no globals except config.
- Every write endpoint: JSON body, CSRF header (`requireCSRF`), role check where needed.
- Live updates patch the React Query cache in `web/src/lib/live.ts`; no page reloads, skeletons instead of spinners, empty states that say what to do next.
- Record judgement calls in `docs/decisions.md`.

## Remaining phases (from the spec)

**Phase 2, logs (done).** Live tail over WebSocket (first 300 lines + follow), container list grouped by host with fuzzy search, regex and plain search, level detection (JSON `level`, `ERROR`/`WARN`/`[error]` prefixes, stderr), pretty JSON when expanded, grouped multi-line stack traces, split view (2–4 panes), pause/resume, download `.log`, local timestamps. Container actions (start, stop, restart, pull and recreate, remove with confirmation, shell via xterm.js over WS exec): off by default, enabled per server, admins only, audit-logged. Optional log storage per server/container with retention days and per-day size cap: `logs/YYYY-MM-DD.db` with table `lines(container_id, ts, stream, level, msg)` + FTS5 on `msg`; retention deletes whole day files; "jump to time". Log pattern alerts (regex + count in window). Protocol: hub → agent `logs.subscribe`/`logs.unsubscribe` (container, since, tail), `action.run`; agent → hub `logs.chunk`, `action.result`. Done when: tailing 1,000 lines/s stays smooth (virtualised list) and a stored search over 7 days / 5M lines returns in < 1 s. Keyboard: `/` focuses log search, `g l` goes to logs.

**Phase 3, uptime and notifications (done).** Monitor types: HTTP(S) (status codes, keyword, JSON query, headers, body, auth), TCP, ping, DNS, SSL expiry, domain expiry, push/heartbeat URL, Docker container running/healthy. Retries before down, jittered scheduling, per-monitor interval, latency history, maintenance windows, groups and tags. Notifications: Discord, Telegram, ntfy, Gotify, Slack, SMTP email, webhook with templates; test button per channel; configs encrypted with `MINDON_SECRET` (`/data/secret.key`). Public status pages: groups, 90-day uptime bars, incident posts, optional custom domain, light/dark. Auto-suggest monitors from published ports and Traefik/Caddy host labels, pre-linked to the container. Done when: a downed site is detected within interval × retries, one notification is sent (not one per check), and recovery sends one "back up".

**Phase 4, rules and incidents (done).** Threshold rules with "for" duration on all or specific systems/containers/monitors; flap detection; group related alerts within 2 minutes into one incident; silences, acknowledgements, quiet hours. Correlator: on incident open, collect from 15 min before to now for the linked monitor, container and host: metric threshold crossings, container events (die, OOM, restart, health), stored error log lines, alert firings → `incident_events`. Rule-based likely cause with evidence: OOMKilled/exit 137 + memory near limit → memory limit; disk ≥ 98% → disk full; stopped + no restart → crashed; TLS error → certificate; DNS failure → DNS. Incident timeline screen per the mockup (source chips, inline log snippets, likely cause, memory sparkline with marker, linked items, notifications). Red incident banner on the overview. Done when: killing a test container with a memory hog produces one incident with memory climb, OOM event, log line, failed check, and "Container hit its memory limit".

**Phase 5, polish (done).** ⌘K actions, roles (admin/editor/viewer), TOTP 2FA, optional OIDC, API keys, REST API with OpenAPI spec, DB export/import and scheduled backups (folder or S3), Prometheus `/metrics`, status badges, agent self-update (`agent.update`), hub update notice, mobile layouts, PWA manifest, i18n-ready strings.

## Design tokens (dark)

background `#0a0a0b`, sidebar `#0c0c0e`, card `#121214` border `#1f1f24` radius 12px, divider `#1c1c20`, text `#f4f4f5` / muted `#a1a1aa` (never darker for text), accent `#60a5fa` / links `#93c5fd`, ok `#4ade80` warn `#fbbf24` bad `#f87171`. Charts: CPU `#60a5fa`, memory `#f87171` when alerting else `#a78bfa`, disk I/O `#a78bfa`, network `#2dd4bf`, temperature `#fbbf24`. Fonts Inter + JetBrains Mono, self-hosted. Meters: green < 65%, amber 65–85%, red > 85%.

## Targets

Hub < 80 MB RAM idle (5 servers / 50 containers / 30 monitors); agent < 15 MB RAM, < 1% CPU; images < 40 MB (hub) and < 30 MB (agent). Accessibility: real buttons/links, labelled inputs, 4.5:1 contrast, focus rings.
