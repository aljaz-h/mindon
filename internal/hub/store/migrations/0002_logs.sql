-- Phase 2: logs, container actions, audit log, log pattern alerts.

-- Container actions and shells are off until an admin enables them per server.
ALTER TABLE systems ADD COLUMN actions_enabled INTEGER NOT NULL DEFAULT 0;
-- Store logs of every container on this server (containers can override).
ALTER TABLE systems ADD COLUMN log_storage INTEGER NOT NULL DEFAULT 0;
-- What the agent said it supports: logs, actions, exec (comma separated).
ALTER TABLE systems ADD COLUMN agent_features TEXT NOT NULL DEFAULT '';

ALTER TABLE containers ADD COLUMN log_storage TEXT NOT NULL DEFAULT 'inherit' CHECK (log_storage IN ('inherit','on','off'));

CREATE TABLE audit_log (
  id         INTEGER PRIMARY KEY,
  ts         INTEGER NOT NULL,
  user_id    INTEGER,
  user_email TEXT NOT NULL DEFAULT '',
  ip         TEXT NOT NULL DEFAULT '',
  action     TEXT NOT NULL,
  target     TEXT NOT NULL DEFAULT '',
  detail     TEXT NOT NULL DEFAULT '',
  ok         INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX audit_log_ts ON audit_log(ts);

-- Fire when a pattern matches at least threshold times within window_sec.
CREATE TABLE log_alerts (
  id             INTEGER PRIMARY KEY,
  name           TEXT NOT NULL,
  system_id      TEXT REFERENCES systems(id) ON DELETE CASCADE,
  container_name TEXT NOT NULL DEFAULT '',
  pattern        TEXT NOT NULL,
  threshold      INTEGER NOT NULL DEFAULT 1,
  window_sec     INTEGER NOT NULL DEFAULT 300,
  cooldown_sec   INTEGER NOT NULL DEFAULT 900,
  enabled        INTEGER NOT NULL DEFAULT 1,
  last_fired_at  INTEGER NOT NULL DEFAULT 0,
  created_at     INTEGER NOT NULL
);
