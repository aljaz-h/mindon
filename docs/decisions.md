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

## Phase 2

**Agents stream logs; the hub never touches remote sockets.** The hub sends `logs.subscribe` (container, since, tail, follow) and the agent answers with `logs.chunk` batches (every 100 ms, or 500 lines, or 256 KB). Browser tails, stored-log followers and pattern alerts all use the same stream. The built-in local agent is wired to the same relay in-process, so local and remote containers behave identically.

**ANSI colour codes are stripped in the agent.** Colours would need a terminal renderer in every row and break search and level detection. The shell (xterm.js) still shows colours.

**Level detection order.** A JSON or logfmt `level` field wins, then a leading word (`ERROR`, `[warn]`, `E0102`, Postgres `LOG:`/`ERROR:`), then stderr counts as error. Unlabelled stderr as "error" over-reports for apps that log everything to stderr, but those almost always prefix a level, which wins; and the spec lists stderr as a signal.

**Stack traces are grouped in the browser, not the agent.** Continuation lines (indented, `at …`, `Caused by`, Python `Traceback` bodies) within 2 seconds on the same stream join the previous entry. Doing it in the browser keeps stored lines one-per-line for search and keeps the agent simple.

**Stored logs: one SQLite file per UTC day with a contentless FTS5 index.** `logs/YYYY-MM-DD.db` holds `lines(container_id, ts, stream, level, msg)` and `lines_fts(msg, tags)`. The FTS table stores no copy of the text (`content=''`), which roughly halves disk use. `tags` holds `c<containerId> l<levelRank>` tokens so container and level filters run inside the index; without them a rare word in one container made SQLite scan the container index and run FTS per row (minutes). Words are prefix-matched. Retention deletes whole files, which is instant and returns disk space without `VACUUM`. Measured: 5 M lines over 7 days, 792 MB, searches 2–181 ms.

**Retention and the daily cap are global, storage is per server and per container.** The spec says "per server/container"; we made the switch per server with a per-container override (inherit / always / never), and kept one retention and one daily size cap for the whole hub, because separate retention per container means separate files or per-row deletes, which loses the "delete a whole day" property. When the day's cap is reached, further lines that day are dropped and a single event says so.

**Regex search over stored logs scans with a time budget.** Regexes can't use the FTS index. The hub scans newest-first and stops after 3 seconds or the result limit, and the UI says the result is partial. Plain words use the index.

**Followers resume, never duplicate.** A stored/alerted container is followed by a hub-side stream that restarts from the last stored timestamp + 1 ms (at most one hour back) after a restart, reconnect or hub reboot. Pattern alerts ignore lines older than their window so a resume can't fire a burst of stale matches.

**Pattern alerts create events, not notifications, in Phase 2.** Notifications (Discord, ntfy, …) arrive with Phase 3; the alert already records `last_fired_at` and respects a cooldown so Phase 3 can send exactly one message per firing.

**Container actions are gated three times.** (1) Per-server switch, off by default, admin-only to change. (2) Admin role on every request; every attempt, allowed or refused, goes to `audit_log`. (3) The agent can refuse everything with `DISABLE_ACTIONS` and always refuses to stop, restart or remove the container it runs in (detected from `/proc/self/mountinfo` or the container hostname). `:ro` on the Docker socket is not a security boundary, so the README says so plainly.

**"Pull and recreate" only recreates when the image changed.** It pulls, compares image IDs, and if different: clones the container's config, host config and networks, renames the old container to `name-mindon-old`, creates and starts the new one, then removes the old. On any failure the old container is renamed back and restarted. Compose labels are kept, so `docker compose` still recognises the container.

**Shells run `bash`, falling back to `sh`, as the container's default user.** The browser talks binary WebSocket frames to the hub, which relays `exec.*` messages to the agent, which hijacks Docker's exec stream. Resize is a JSON text frame. Shell sessions are audited at open; keystrokes are not recorded.

**The live view keeps at most 20,000 entries per pane.** Older entries are dropped (trimmed to 16,000 in one go to avoid per-line array shifts). Rendering is virtualised with `@tanstack/react-virtual`; at 1,000 lines/s the e2e test measures 60 fps with about 50 rows in the DOM. xterm.js is loaded only when a shell opens, so it adds nothing to the main bundle.

**Logs page URL holds the panes** (`/logs?c=12,15`), so a split view can be bookmarked or shared within the team.

## Phase 3

**"Retries" means failed checks in a row before "down".** A monitor at interval 60 s with 3 retries is *pending* after the first failure, checked again every retry interval (default 20 s, never longer than the interval), and *down* on the third failure in a row. Worst-case detection is interval + (retries − 1) × retry interval, which is within the spec's interval × retries. One successful check resets the count.

**One message per change, not per check.** `monitors.notified` records whether a "down" message went out. Down sends once and sets it; further failed checks send nothing; the first success after a notified down sends one "back up" (with how long it was down) and clears it. A monitor that recovers while still pending sends nothing. Restarts keep the column, so a hub restart in the middle of an outage doesn't send a second "down". Each channel gets up to three attempts (now, +5 s, +30 s); every attempt's outcome is in `notification_log` and on the monitor page.

**Maintenance pauses notifications, not checks.** Results inside a window are stored as `maint` (status "maintenance") and count neither as up nor as down in uptime percentages. Windows can repeat daily or weekly and apply to all or selected monitors.

**Jittered scheduling.** Each monitor runs in its own goroutine; the first check waits a random 0–min(interval, 10 s) so a restart doesn't fire every check at once, and every later delay gets ±5 % jitter. HTTP checks use a fresh transport with keep-alives off, so every check measures a full connection and nothing idles between checks.

**Push monitors are checked by absence.** `/push/{token}` (GET or POST, no session, outside `/api`) records an up check, or a down one with `?status=down&msg=…`. Every interval without a push counts as a failed check, so retries apply to heartbeats too. The token is 128 random bits, shown only to editors.

**Domain expiry uses RDAP via rdap.org.** WHOIS has no standard format; RDAP is JSON with an `expiration` event. Results are cached for 12 hours per domain. This is the only check that needs internet access; it fails with a clear message when offline.

**Ping uses unprivileged ICMP first.** It tries `udp4` ICMP sockets (allowed when `net.ipv4.ping_group_range` includes the user, as in Docker's default), then raw sockets. If neither is allowed the check says so instead of pretending the host is down.

**Notification channel settings are encrypted, monitor auth is not.** Channel configs (webhook URLs carry their own secret, bot tokens, SMTP passwords) are sealed with AES-256-GCM using a key derived from `MINDON_SECRET` (`/data/secret.key`, generated on first run) and only ever returned masked. Monitor auth fields (basic password, bearer token, headers) are stored in plain JSON because every check needs them and they are usually low-value health-check credentials; they are masked for viewers. Phase 5's DB export will encrypt both.

**Masked secrets round-trip.** The API returns `••••••` for set secrets. Saving a form that still holds the placeholder keeps the stored value, so editing a channel's name doesn't require retyping its token.

**Webhook bodies are Go templates.** `{{json .Title}}` quotes safely; the default body is a flat JSON object. Templates are parsed when saved, so a typo is an error in the dialog, not a silent failure at 3 a.m.

**Log alerts go to default channels.** Phase 2's pattern alerts now also notify every channel marked "default" (kind `log_alert`), once per firing thanks to the existing cooldown.

**Status pages never show targets or messages.** The public JSON contains page title, description, theme, groups, monitor names, current status, 90 daily bars and incidents from the last 30 days, nothing else. Unpublished pages are visible only to signed-in users (preview). Responses are cacheable for 30 s.

**Custom domains without a second listener.** A page can claim a domain; when a request's `Host` matches a published page's domain, the hub injects `<meta name="mindon-status" content="slug">` into `index.html` and the app renders that page on every path, without the sign-in screen. TLS is the reverse proxy's job, like for the app itself.

**Suggestions are heuristics, never automatic.** From running containers: Traefik `Host()` rules (https when the router has TLS or a cert resolver or a `websecure`-like entrypoint), Caddy `caddy`/`caddy_N` labels, published TCP ports (HTTP for common web ports, TCP otherwise; databases stay TCP), and a Docker "healthy" check for containers with a health check. Anything already monitored is left out. Nothing is created until someone clicks Add, and every suggestion is pre-linked to its server and container so Phase 4 can correlate outages.

**Demo mode answers checks itself.** Demo monitors get 90 days of generated history and `Checker.Fake` answers their live checks, so `make demo` never reaches the network; the API monitor stays down to tell the OOM story; the demo's Discord channel is disabled.

## Phase 4

**Alerts and incidents are separate.** An *alert* is one condition on one subject (rule × server, container or monitor), firing or resolved. An *incident* groups alerts and owns the timeline, the likely cause and every notification. Monitor down/up became alerts too (rule 0), so Phase 3's "one down, one back up" still holds and now also covers what went wrong around it.

**Grouping is deliberately simple.** A new alert joins an open incident if it is on the same server, the same monitor, the same subject as one of its alerts, or arrives within 2 minutes of the incident's last alert. Otherwise it opens a new incident. When a monitor alert joins, the incident is renamed after it ("API is down"), because that's what people notice.

**Notifications follow the incident.** One on open, one on escalation to critical (not after an acknowledgement), one when it's over: when the root monitor recovers, or when every alert has resolved. Muted by silences, flapping, an incident silence, or quiet hours (warnings only); each skip is written to the timeline with its reason so "why didn't I get paged" has an answer. Recipients are the union of each alert's monitor or rule channels, defaults when a rule has none.

**Rules are evaluated from memory every 10 s.** Ingest snapshots (host metrics, container list) and monitor state are already in memory, so evaluating rules costs nothing on the database. A condition must hold for the whole "for" time; any false reading resets it. Stale data (no host sample for 2 minutes, server offline) neither fires nor resolves, so an offline server raises one "offline" alert instead of resolving all its others. Alerts whose rule was deleted or disabled, or whose subject disappeared, are resolved.

**"Crashed" needs to have run.** A container counts as crashed when it is exited with a non-zero code other than 143/130 (`docker stop`, Ctrl-C) *and* the hub saw it running since it started. Otherwise every old one-shot container would page on upgrade. The code comes from Docker's status line ("Exited (137) …").

**Monitors already down are adopted quietly.** After an upgrade or with seeded data, a monitor that has been down for over a minute without an alert gets one without a notification (it was already sent by Phase 3). Monitors that just went down are left to the engine so the two never race.

**The correlator owns its own timeline entries.** Entries it writes have kinds starting `c.` and are replaced on every run (every 30 s while open, and right after each alert), so values that change, like a memory peak, don't pile up. Alert, notification and user entries are append-only. Logs come from the agent (Docker keeps the logs of stopped containers) and fall back to stored logs; only warnings and errors are kept, at most 4 error groups and 6 in all, each with two lines of context.

**A memory climb below the threshold still counts after an OOM kill.** Metrics arrive every 10 s and the kernel often kills a container between two samples, at a recorded 60–80 %. If the container was OOM-killed, a rise of at least 15 points is reported as the climb.

**Likely causes are rules, most specific first,** and every one lists its evidence: memory limit (OOM kill, or exit 137 with memory ≥ 90 % of the limit), host out of memory, disk full (≥ 98 %), host offline, crashed (non-zero exit, not restarted), certificate (TLS/x509 errors), DNS (lookup errors). No cause is better than a guess, so anything else says "No clear cause".

**Flapping:** six changes of the same alert in 30 minutes. The alert still shows on the incident; it just stops notifying until it calms down.

**Quiet hours hold back warnings, never critical alerts,** in an IANA time zone (`time/tzdata` is embedded because the image has no zoneinfo), with windows that cross midnight.

**Retention:** resolved incidents and alerts are kept 90 days.


## Phase 5

**Three roles, checked on the server.** Admin (everything), editor (monitors, rules, status pages, incidents, silences), viewer (read-only). The UI hides what a role can't do, but every write route has its own role check. There is always at least one admin: demoting or removing the last one is refused.

**TOTP is RFC 6238 with the usual settings** (SHA-1, 6 digits, 30 s, ±1 step for clock drift), because that is what every authenticator app supports. A used step is remembered per user so a code can't be replayed. Login with 2FA is two calls: the password returns a short-lived ticket (5 minutes, 5 tries), the code redeems it. Recovery codes are 10 single-use codes, stored as SHA-256 hashes; turning 2FA off or making new codes needs the password (or, for SSO users, a current code).

**Single sign-on is OIDC authorization code with PKCE, and nothing more.** Discovery, a state cookie with nonce and PKCE verifier, and the code exchange are ours; go-oidc verifies the ID token (signature against the provider's JWKS, issuer, audience, expiry) and the nonce is compared after it. Until 0.10 the signature wasn't checked, which OIDC Core 3.1.3.7 allows for a token that comes straight from the token endpoint over TLS; checking it costs one library and removes the argument. HS256 is accepted only with the client secret, because Authentik signs that way when no signing key is chosen; the token's algorithm decides between the two kinds of key, so a public key can't pass as a shared secret. go-oidc's own discovery isn't used: it insists the issuer matches to the last slash, and people leave that slash out. Users are matched by `iss|sub`, or on first sign-in by a *verified* email; new people get an account only if `MINDON_OIDC_SIGNUP_ROLE` is set. SSO sign-ins skip Mindon's own 2FA: the provider is responsible for that. Hiding the password form is cosmetic (`/?password=1`), so a broken provider never locks the admin out.

**API keys are bearer tokens with a role.** `mdk_` + 32 random bytes, stored as SHA-256, shown once. A key's role is the lower of its own and its owner's (demoting a user lowers their keys), it may expire, and it can't touch accounts, users, keys, restores or restarts, so a leaked key can't make itself permanent. Keys skip CSRF (no cookie, nothing to forge).

**The OpenAPI spec is generated from a route table, and a test keeps them equal.** Every chi route must appear in the table and every table entry must exist in the router; request and response schemas come from the Go types by reflection. Hand-written specs drift; this one can't.

**`/metrics` needs a key unless you say otherwise.** Host names, container names and monitor URLs are useful to an attacker, so the endpoint is behind an API key by default; `MINDON_METRICS_PUBLIC=true` is for a trusted network. Metrics come from the in-memory snapshots, so a scrape never touches the database except for uptime.

**Badges only for monitors on a published status page.** A badge is a public URL; limiting it to what a public page already shows means it never leaks a private monitor.

**Backups are `VACUUM INTO`, gzipped.** It produces a consistent copy while the hub keeps writing, without stopping anything. Stored logs are left out (they're big, per-day files, and easy to lose) and so is `secret.key`, which belongs in a different place than the data it protects. Scheduled backups go to a folder or an S3-compatible bucket and prune only files named `mindon-*.db.gz`, so pointing it at a shared folder is safe.

**S3 with a hand-written SigV4 signer** (~150 lines, tested against AWS's published vectors) instead of the AWS SDK, which would add several MB to the image for three calls (PUT, LIST, DELETE).

**Restore is staged, then applied at start.** An uploaded backup is checked (it must be a Mindon database whose migrations this version knows) and saved as `restore-pending.db`; on the next start, before the store opens, the current database is moved aside as `mindon.db.before-restore-<time>` and the backup takes its place. "Restart now" re-executes the hub binary in place (`exec`), so it works the same in Docker, systemd or a terminal, and nothing runs against a half-replaced database.

**Update notices are a daily GitHub request, quiet on failure.** Mindon is meant to work offline, so a failed check is not an error, and `MINDON_UPDATE_CHECK=false` turns it off. Demo mode never checks.

**Agent self-update is narrow on purpose.** The hub sends a URL and a SHA-256 from the release's `SHA256SUMS`; the agent accepts only this project's GitHub release URLs, only newer versions, checks the hash, runs the new binary's `-version`, swaps it atomically and exits for systemd to restart it. Agents in a container refuse (the image is the unit of update there), as does any agent with `DISABLE_UPDATE=true`. The hub only offers it to agents that advertise the `update` feature.

**PWA without a service worker.** A manifest and icons make "Add to home screen" open Mindon full-screen. A service worker would cache the app shell, but stale assets after an upgrade and a cached login page cost more than offline access to a monitoring tool, which needs the hub anyway.

**i18n is a tiny `t()` with an English catalogue,** not a library: keys grouped by screen, `{name}` placeholders, plurals via `Intl.PluralRules`. The shell, sign-in, settings, palette and every new screen use it; older screens move over as they are touched. Adding a language is one catalogue file and `addCatalog`.

**Phones get one pane at a time.** Below 768 px the sidebar becomes a drawer behind a top bar with search, the logs page shows either the container list or one log pane, and log rows put time and level above the message.

## Security review before 0.5.0

**A setup code instead of "first visitor wins".** A hub with no users prints a random code (60 bits) to its log, and `/api/setup` needs it. Reading `docker logs` proves access to the server, which is exactly who should become admin, and it costs one copy-paste. Binding to localhost by default was the alternative, but it breaks the "open http://server:8090" first run on a home network.

**Which `X-Forwarded-For` to believe.** By default, any loopback or private peer is a trusted proxy, and the header is walked from the right, skipping trusted hops. That works unconfigured behind Caddy, Traefik or Nginx on the same host or Docker network. It is not airtight: with Docker's userland proxy, direct visitors can appear to come from the bridge gateway (a private address). So `MINDON_TRUSTED_PROXIES` narrows it, and the per-account limit (30 per 15 minutes, also on 2FA codes) bounds guessing whatever the address. The account limit can lock the real owner out for 15 minutes while an attack is going on; that's the price of bounding guesses.

**Monitors may reach private networks, but not metadata services.** Checking internal services is the point of a monitor, so RFC 1918 addresses stay allowed. Link-local addresses and known metadata IPs are refused in the dialer's `Control` hook, after DNS resolution, so a hostname pointing there doesn't get around it. Admins still have container shells, so this protects against editors, not admins.

## Go toolchain in CI and releases

Workflows install the latest Go 1.27 patch (`go-version: "1.27"`, `check-latest: true`) instead of the `go 1.27.0` line in `go.mod`. The `go` line is the minimum language version; building release binaries with it left 14 standard-library vulnerabilities in the 0.5.0 agent binaries that govulncheck flagged. Docker images already used the `golang:…-alpine` tag, the latest patch.

## Releases come from the version file, not from tags

Pushing to `main` runs CI; once every job passes, a `plan` job reads `internal/version/version.go`. If `vVERSION` isn't tagged yet, `publish.yml` releases it: GitHub release and tag (created by the workflow), agent binaries, and images tagged `VERSION`, `MAJOR.MINOR`, `latest` and `edge`. Otherwise it only pushes `edge`, built as `VERSION+edge.SHA`. The update check ignores `+…` build metadata, so an edge build doesn't nag about the release it's built from. Releases still exist (rather than images only) because the update notice, agent self-update and `install.sh` read them, and pinned version tags are how you roll back. Images are the recommended way to install and update. A missing CHANGELOG section fails the plan before anything is pushed.

## Phase 6

**An update is a digest the container doesn't have.** The agent reports the reference a container was created with (`Config.Image`, not the resolved image name) and the image's `RepoDigests`; the hub asks the registry what the tag points to now. If that digest isn't among the local repo digests for the same repository, there's an update. Comparing version labels or tags was the alternative, but most images have no version label and tags like `latest` or `1.27` move without changing name. Digests work for every image and answer "is there something newer to pull for this tag", which is what a person wants to know.

**HEAD only, one per image, a few at a time.** A `HEAD` on the manifest (with the index and manifest `Accept` types) returns `Docker-Content-Digest` and doesn't count against Docker Hub's pull limit. Containers sharing a reference share one request; at most 2 run per registry and 6 overall. GET-and-hash is the fallback only for registries that leave the header out. The version label is read from the image config only when an update is found, to keep the request count down.

**Pinned and locally built images are "can't check", never "up to date".** Saying a container is current when nobody asked a registry would be the one wrong answer worth avoiding. Errors keep the last known digest and are shown with the registry's reason.

**One grouped notification per check run, once per digest per container.** `update_notified` holds the digest a container was last notified about, so re-checks stay quiet and a newer push notifies again. A run that finds six updates sends one message listing them instead of six.

**Token realms must be HTTPS.** The registry's `WWW-Authenticate` names where to get a token; sending saved credentials to an `http://` realm (or one on a link-local or metadata address, refused by the shared `netguard` dialer) would leak them. Only registries marked "Plain HTTP" may use HTTP realms.

**`/api/image-updates`, not `/api/updates`.** `/api/updates` already means "a new Mindon release", and changing it would break API users.

**Start page tiles link to things Mindon already knows.** A tile stores a URL plus an optional container (system + name, which survives recreation, unlike the container id) and monitor. Its status is derived in the browser from data the app already streams, so the start page costs no extra polling. The public view gets only up, down or nothing, computed on the hub, so visitors never see containers, metrics or incident titles.

**Suggestions reuse the monitor heuristics, plus Homepage labels.** Traefik `Host()` rules, Caddy labels and published ports produce the URL the same way as monitor suggestions (one shared function); `homepage.*` labels take precedence when present, so a stack labelled for Homepage moves over unchanged.

**Icons: a curated Simple Icons subset, generated at build time.** 120 icons of common self-hosted apps (CC0), about 160 KB, in a chunk loaded only by the start page and icon picker. Bundling the whole set (3,000+ icons, several MB) would bloat the app for little gain; dashboard-icons and similar sets aren't CC0. Missing apps get a fetched favicon, an upload or a letter tile.

**Favicons are fetched by the hub once and stored.** The browser never loads icons from other hosts, so the page renders offline and visitors' browsers don't contact internal services. The fetch uses the `netguard` dialer, at most 3 redirects and 256 KB, and skips TLS verification because homelab services often use self-signed certificates and the result is only an image that is checked by content sniffing. Icons are stored by content hash and served with `Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; sandbox`, so an uploaded SVG can't run script even if opened directly.

## Usernames, optional email, temporary passwords

Accounts are identified by a username; email became optional because self-hosters often create accounts for family or teammates who have no reason to give one. Sign-in accepts either (`username = ? OR email = ?`, preferring the username match). Migration 0007 copies each existing email into the username, so nobody's sign-in changes. SQLite can't drop `NOT NULL` from a column, so the `users` table is rebuilt with foreign keys off, as SQLite documents; the migrator turns them off only for files marked `-- mindon:foreign-keys-off` and runs `foreign_key_check` before committing.

A password set by someone else (an admin creating or resetting an account, or `reset-password` on the command line) is temporary by default: `must_change_password` makes the API answer 403 to everything except `me`, logout and changing the password, and the app shows only the "Choose a new password" screen. API keys are not affected: they are created by the person themselves. The new password must differ from the temporary one. The CLI exists because a single-admin install has nobody else to reset a lost password or phone.

## Stack grouping on the Containers and Updates pages

Groups come from labels the user already has (`com.docker.compose.project`, the swarm and podman-compose equivalents), with `mindon.group` as an explicit override. Unlabelled containers whose names share a first word of 3+ characters (`immich_server`, `immich_redis`) are grouped too, marked "by name", because `docker run`-style setups are common. A compose project with a single container gets no heading (it would add a header per container) unless named with `mindon.group`. Grouping is per server, done in the browser from labels the agent already sends, so no protocol or API change was needed.

## Cloudflare as a trusted proxy (opt-in)

Behind Cloudflare → reverse proxy → hub, X-Forwarded-For reads `visitor, cloudflare-edge` and the proxy's own address is the peer. With only private addresses trusted, the edge address became the "client", so login limits were per Cloudflare edge: weaker per-visitor limits, and anyone on the same edge could exhaust them for everyone. `MINDON_TRUSTED_PROXIES=cloudflare` adds Cloudflare's published ranges (plus private ones) to the hops skipped from the right. Someone reaching the origin directly can't forge an address: their own address is the rightmost untrusted hop. It stays opt-in because traffic sent through a Cloudflare Worker also leaves from Cloudflare's ranges, with an X-Forwarded-For the sender chooses. That only affects the per-address limit; the per-account limit (30 tries per 15 minutes) still holds. The ranges are embedded rather than fetched, so the hub keeps working offline; they've been unchanged for years.

Failed sign-ins are logged at WARN in one fixed shape so CrowdSec or fail2ban can act on them, with the same reason whether or not the account exists.

## Charts: stacked containers, cache memory

The per-container charts read every container of a server in one query, bucketed so a range has at most about 300 points (15 s for 1 hour, 5 minutes for 24 hours, an hour for 7 days); 80 containers stay a response of a few hundred kilobytes. They are refetched every 30–60 seconds rather than patched live like the host charts. Containers are stacked smallest at the bottom, so the busiest sit on top in the warmest colours.

"Cache / buffers" is defined as available minus free memory, so used (total minus available) plus cache plus free equals the total, and the stacked chart never exceeds the machine's memory. It is a new optional field (`memCache`), so older agents keep working and the chart then shows used memory alone.

App icons for containers match the image's own name and then the container's name, never the registry path's owner: `lscr.io/linuxserver/sonarr` would otherwise show LinuxServer's logo on every *arr app.

## Detail series as rows, one a minute

CPU states and cores, per-disk I/O, filesystems and interfaces differ per machine, so they are stored as (system, key, minute, value) rows rather than columns: a new series needs no migration. The agent sends them with every 10-second sample; the hub averages each minute in memory (counters and filesystem sizes keep their last value) and writes once a minute, so a host with 8 cores, 2 disks and 2 interfaces adds about 40 rows a minute instead of 240. Minutes are kept as long as the 1-minute tables, hours as long as the 1-hour ones. Live updates to browsers leave the detail map out; the detail panel fetches it when opened.

`docker system df` can take seconds on a busy host, so the agent runs it in the background at most every 15 minutes, never inside a sample, and asks only for images, containers and the build cache (sizing volumes can take minutes).

## Following replaced containers

A container recreated under the same name keeps its row (and so its log pane), but gets a new Docker id the hub learns from the next sample. The browser retries an ended stream every few seconds while the container shows as running, instead of backing off to 30 seconds, so the pane picks the new container up within one sample.

## Pausing a server

Pause drops a server's samples at the hub instead of telling the agent to stop: the connection stays up, so resuming is instant and needs nothing on the server, and the agent's actions and logs keep working. The live view is cleared on pause so nothing stale is shown or alerted on, and alert rules leave paused servers out entirely, which resolves what had fired for them.

## Fatal and trace without rewriting stored logs

Stored lines keep their level as a number, and 1–4 already meant debug–error. Fatal and trace became 5 and 6 instead of renumbering, so day files written before keep their meaning; "at least" comparisons use a separate severity order (trace < debug < … < error < fatal), and stored searches filter by explicit sets of numbers.

## Inspect masks secrets on the agent

`docker inspect` is useful mostly for mounts, networks, labels and the restart policy, but it also carries every environment variable. The agent replaces values of variables whose names look secret (password, token, key, secret, credential, auth, …) before answering, so they never reach the hub or a browser. Inspect is read-only, so it works with container actions off; it is admin-only and audited.

## Container history

The containers table keeps one row per name, so a replaced container keeps its log pane and history. Each Docker id seen under a name is recorded once (one insert-if-new per sample); when a new id appears the older ones are marked removed with the time they were last seen. Docker deletes a removed container's logs, so an earlier container's logs come from the log store, read for its lifetime.

## Container CPU is stored as a share of the server

Agents send container CPU as Docker counts it (100 = one core) and always have, so the hub converts: ingest divides by the core count from the server's hello. Doing it in the hub means older agents are right too. Migration 0011 converts history with each server's current core count; servers whose core count is unknown are left alone. Alert thresholds on container CPU are not rewritten, because one rule can cover servers with different core counts; the changelog says to check them.

## Web push

The push channel has no settings: it sends to every device someone turned on, so a person adds a phone without an admin editing a channel. The first device an admin turns on also creates the channel. Turning a device on sends it a message at once and keeps it only if that worked. A send fails only when no device got it, because a retry would repeat it on the ones that did. Devices the push service reports gone are deleted.

Endpoints come from any signed-in person, so they are treated as hostile: https only, public addresses only (checked on the resolved address, at connect), no redirects, and the answer is never shown. The VAPID contact is the project's URL, never the admin's address. The keys are sealed with the hub's secret; if that changes, new ones are made and devices have to be turned on again, because a subscription is tied to its key.

## More services through shoutrrr

The seven built-in channels stay as they are: they have forms and richer messages. Everything else is one "More services" channel holding a shoutrrr URL, stored sealed like other secrets. It is the maintained fork (nicholas-fedor), since containrrr's stopped in 2023; it needs Go 1.27 and adds about 6.5 MB to the hub binary. The title goes in the text, because services without a title field would drop it. Its errors can quote the URL, so the URL and its parts are masked before they are logged or shown.

## Disk health is opt-in

Reading SMART data takes the disk devices and `SYS_RAWIO` / `SYS_ADMIN`, far more than anything else the agent does, so it is off unless asked for and the default compose file doesn't change. smart.go reads it without smartctl, which keeps the image static. It is read every 30 minutes in the background; a disk in standby is asked only for its power state, so it isn't spun up. "Failing" is reserved for the drive's own verdict (an attribute past the maker's limit, an NVMe critical warning); bad sectors and 90% of rated life are "wearing out". A disk that can't be read is shown as such and never counts as healthy.

## GPUs through nvidia-smi

go-nvml needs cgo, and the agent is one static binary, so the agent runs `nvidia-smi` instead, every 15 seconds in the background and only when it exists. It is a glibc program the NVIDIA runtime puts into the container, which neither `scratch` nor Alpine can run, so there are `-nvidia` tags of both images on a distroless glibc base. The normal images stay as small as they were.

## Log colours

Lines are stored, searched, matched and downloaded as plain text; colours travel next to the text, only on live tails and only for lines that have them. The agent passes on colour and style codes and drops every other escape sequence. fancy-ansi turns them into React elements, never HTML, with a palette readable on our background. Search hits replace the colours, so a match is always visible.

## Accessibility checks

axe-core runs against every main page in the end-to-end tests (WCAG 2.1 A and AA). It finds contrast, labels and roles; it can't judge whether the order or the words make sense.
