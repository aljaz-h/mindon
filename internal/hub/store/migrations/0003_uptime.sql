-- Phase 3: uptime monitors, notifications, maintenance windows, status pages.

CREATE TABLE monitors (
  id                 INTEGER PRIMARY KEY,
  name               TEXT NOT NULL,
  type               TEXT NOT NULL CHECK (type IN ('http','tcp','ping','dns','ssl','domain','push','docker')),
  -- Type-specific settings (URL, host, expected status codes, ...).
  config_json        TEXT NOT NULL DEFAULT '{}',
  interval_sec       INTEGER NOT NULL DEFAULT 60,
  retry_interval_sec INTEGER NOT NULL DEFAULT 20,
  -- Failed checks in a row before the monitor is down.
  retries            INTEGER NOT NULL DEFAULT 3,
  timeout_sec        INTEGER NOT NULL DEFAULT 10,
  enabled            INTEGER NOT NULL DEFAULT 1,
  group_name         TEXT NOT NULL DEFAULT '',
  tags               TEXT NOT NULL DEFAULT '',
  -- Optional link to the server and container the monitor watches.
  system_id          TEXT REFERENCES systems(id) ON DELETE SET NULL,
  container_name     TEXT NOT NULL DEFAULT '',
  push_token         TEXT UNIQUE,
  -- Current state, kept here so a restart resumes without re-notifying.
  status             TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','up','down','maintenance','paused')),
  fail_count         INTEGER NOT NULL DEFAULT 0,
  -- 'down' after a down notification went out, '' otherwise: a recovery
  -- notification is only sent when a down one was.
  notified           TEXT NOT NULL DEFAULT '',
  last_check_at      INTEGER NOT NULL DEFAULT 0,
  last_change_at     INTEGER NOT NULL DEFAULT 0,
  last_latency_ms    REAL,
  last_msg           TEXT NOT NULL DEFAULT '',
  cert_expires_at    INTEGER NOT NULL DEFAULT 0,
  created_at         INTEGER NOT NULL
);

-- Every check, kept 7 days.
CREATE TABLE monitor_checks (
  monitor_id INTEGER NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
  ts         INTEGER NOT NULL,
  ok         INTEGER NOT NULL,
  latency_ms REAL,
  msg        TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (monitor_id, ts)
) WITHOUT ROWID;

-- Hourly and daily counts for uptime percentages, latency history and the
-- 90-day bars on status pages. Updated on every check.
CREATE TABLE monitor_hourly (
  monitor_id  INTEGER NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
  ts          INTEGER NOT NULL, -- start of the hour, unix ms
  up          INTEGER NOT NULL DEFAULT 0,
  down        INTEGER NOT NULL DEFAULT 0,
  maint       INTEGER NOT NULL DEFAULT 0,
  latency_sum REAL NOT NULL DEFAULT 0,
  latency_n   INTEGER NOT NULL DEFAULT 0,
  latency_max REAL NOT NULL DEFAULT 0,
  PRIMARY KEY (monitor_id, ts)
) WITHOUT ROWID;

CREATE TABLE monitor_daily (
  monitor_id  INTEGER NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
  day         TEXT NOT NULL, -- YYYY-MM-DD, UTC
  up          INTEGER NOT NULL DEFAULT 0,
  down        INTEGER NOT NULL DEFAULT 0,
  maint       INTEGER NOT NULL DEFAULT 0,
  latency_sum REAL NOT NULL DEFAULT 0,
  latency_n   INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (monitor_id, day)
) WITHOUT ROWID;

-- Notification channels; config_enc is encrypted with the hub secret.
CREATE TABLE notification_channels (
  id         INTEGER PRIMARY KEY,
  name       TEXT NOT NULL,
  type       TEXT NOT NULL CHECK (type IN ('discord','telegram','ntfy','gotify','slack','email','webhook')),
  config_enc TEXT NOT NULL,
  enabled    INTEGER NOT NULL DEFAULT 1,
  -- Default channels are preselected for new monitors and get log alerts.
  is_default INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);

CREATE TABLE monitor_channels (
  monitor_id INTEGER NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
  channel_id INTEGER NOT NULL REFERENCES notification_channels(id) ON DELETE CASCADE,
  PRIMARY KEY (monitor_id, channel_id)
) WITHOUT ROWID;

-- What was sent where, and whether it worked.
CREATE TABLE notification_log (
  id         INTEGER PRIMARY KEY,
  ts         INTEGER NOT NULL,
  channel_id INTEGER REFERENCES notification_channels(id) ON DELETE SET NULL,
  channel    TEXT NOT NULL DEFAULT '',
  monitor_id INTEGER REFERENCES monitors(id) ON DELETE SET NULL,
  kind       TEXT NOT NULL, -- down, up, test, log_alert
  title      TEXT NOT NULL DEFAULT '',
  ok         INTEGER NOT NULL,
  error      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX notification_log_ts ON notification_log(ts);
CREATE INDEX notification_log_monitor ON notification_log(monitor_id, ts);

-- Checks keep running during maintenance but nothing is sent and the time
-- does not count against uptime.
CREATE TABLE maintenance_windows (
  id          INTEGER PRIMARY KEY,
  name        TEXT NOT NULL,
  starts_at   INTEGER NOT NULL,
  ends_at     INTEGER NOT NULL,
  -- none, daily or weekly: repeats the same window.
  recurrence  TEXT NOT NULL DEFAULT 'none' CHECK (recurrence IN ('none','daily','weekly')),
  -- Monitor ids as JSON; empty means every monitor.
  monitors_json TEXT NOT NULL DEFAULT '[]',
  created_at  INTEGER NOT NULL
);

CREATE TABLE status_pages (
  id            INTEGER PRIMARY KEY,
  slug          TEXT NOT NULL UNIQUE,
  title         TEXT NOT NULL,
  description   TEXT NOT NULL DEFAULT '',
  theme         TEXT NOT NULL DEFAULT 'auto' CHECK (theme IN ('auto','light','dark')),
  custom_domain TEXT UNIQUE,
  published     INTEGER NOT NULL DEFAULT 1,
  -- [{"name": "Website", "monitors": [1, 2]}]
  groups_json   TEXT NOT NULL DEFAULT '[]',
  created_at    INTEGER NOT NULL
);

CREATE TABLE status_incidents (
  id          INTEGER PRIMARY KEY,
  page_id     INTEGER NOT NULL REFERENCES status_pages(id) ON DELETE CASCADE,
  title       TEXT NOT NULL,
  body        TEXT NOT NULL DEFAULT '',
  status      TEXT NOT NULL DEFAULT 'investigating' CHECK (status IN ('investigating','identified','monitoring','resolved')),
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL,
  resolved_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX status_incidents_page ON status_incidents(page_id, created_at);
