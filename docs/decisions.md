# Decisions

Choices made where the spec left room, following its rule: pick the simpler option that keeps "one app, zero config" true.

## Phase 1

**Go module path is `github.com/aljaz-h/mindon`.** Images are `ghcr.io/aljaz-h/mindon` and `ghcr.io/aljaz-h/mindon-agent`; release binaries come from `github.com/aljaz-h/mindon/releases`. If the repository moves, change `go.mod`, these names and `internal/hub/api/enroll.go` in one sweep.

**Small Docker API client instead of the official SDK.** `internal/dockerapi` covers the six endpoints Mindon needs (`/info`, `/containers/json`, inspect, one-shot stats, events). The official SDK pulls in a large dependency tree (OpenTelemetry, gRPC types) and would have blown the agent's 30 MB image and 15 MB RAM targets. Unversioned API paths work with current Docker and Podman's compatible socket.

**Container identity is `(system, name)`, not the Docker ID.** `docker compose up` recreates containers with new IDs; keying on the name keeps one container's history continuous across updates. Containers that disappear are marked `removed` and their rows pruned after 7 days.

**Container CPU is shown the `docker stats` way** (100% = one core), so a busy container can read higher than the host percentage. This matches what users see in Docker, Beszel and the mockups.

**A "crash loop" is a running container that restarted in the last 15 minutes**, or one Docker reports as `restarting`. Docker shows crash-looping containers as `running` most of the time, so state alone misses them.

**Migrations are embedded SQL files with a tiny runner** instead of goose: one less dependency, same behaviour (ordered, recorded in `schema_migrations`, each in a transaction).

**Two SQLite pools on one file:** a single-connection writer and a small read-only pool. WAL lets reads proceed during writes; one writer avoids `SQLITE_BUSY` storms.

**Chart ranges up to 24 h read the raw table** (grouped into 1- or 2-minute buckets), so charts include the newest samples without waiting for a rollup. 7 d and 30 d read the 1-minute and 1-hour tables and fill the not-yet-rolled-up tail from the finer table.

**Rollups re-aggregate the last 15 minutes** on every run because agents may replay up to 10 minutes of buffered samples after a reconnect. `INSERT OR REPLACE` keeps it idempotent.

**Enrollment creates a "pending" server immediately.** The dialog can then wait for exactly that server to come online. Cancelling the dialog deletes it; pending servers whose token expired are pruned hourly.

**The agent key is issued only after the agent's `hello`**, in the same transaction that marks the token used, so a token is never burned by a connection that fails before it starts.

**CSRF:** writes need the per-session `X-CSRF-Token`; setup and login (which happen before a session exists) are protected by requiring `Content-Type: application/json`, which browsers cannot send cross-site without a CORS preflight that the hub never grants. Cookies are `SameSite=Lax`, `HttpOnly`, and `Secure` when the request arrived over HTTPS (directly or via `X-Forwarded-Proto`).

**`style-src 'unsafe-inline'` in the CSP.** Radix dialogs and uPlot set inline styles. Scripts stay `'self'` only.

**Host metrics inside a container** come from the mounted `/host/proc` and `/host/sys` (`HOST_PROC`/`HOST_SYS`, which gopsutil honours). Network counters are read from `/host/proc/1/net/dev` so they reflect the host's network namespace, not the container's. The host name, OS and kernel come from the Docker daemon's `/info` because the container's own `/etc` describes Alpine. If the paths are not mounted, the agent falls back to its own view instead of failing.

**Disk usage inside a container** covers `/` unless the host root is mounted and `HOST_ROOT` points at it; we did not add a `/:/hostfs` mount to the default compose file to keep the default footprint and permissions small.

**Hub reconnect noise:** when the hub restarts, every agent reconnects. Those reconnects within 90 seconds of hub start do not create "agent reconnected" events.

**Phases not built yet are visible but honest.** The sidebar shows Logs, Monitors, Incidents and Status pages with a "soon" tag, and the overview's Monitors and Log errors cards say they are coming, rather than hiding the layout from the mockups.

**testcontainers-go was not added.** The Docker integration test talks to the real socket when present (CI runners have one) and skips otherwise; this avoids a heavy dependency and image pulls in tests.

**Container actions are not in the UI yet.** The mockup's Logs / Restart buttons belong to Phase 2; the containers table's ⋯ menu offers copy actions for now.

**License: MIT**, like Beszel, Dozzle and Uptime Kuma. Change before the first public release if you prefer AGPL.
