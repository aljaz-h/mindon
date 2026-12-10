-- Phase 4: alert rules, alerts, incidents and their timelines.

CREATE TABLE alert_rules (
  id             INTEGER PRIMARY KEY,
  name           TEXT NOT NULL,
  scope          TEXT NOT NULL CHECK (scope IN ('system','container','monitor')),
  system_id      TEXT NOT NULL DEFAULT '',   -- '' = every system
  container_name TEXT NOT NULL DEFAULT '',   -- '' = every container
  monitor_id     INTEGER NOT NULL DEFAULT 0, -- 0 = every monitor
  metric         TEXT NOT NULL,
  operator       TEXT NOT NULL DEFAULT '>' CHECK (operator IN ('>','<')),
  threshold      REAL NOT NULL DEFAULT 0,
  for_sec        INTEGER NOT NULL DEFAULT 0,
  severity       TEXT NOT NULL DEFAULT 'warn' CHECK (severity IN ('warn','bad')),
  enabled        INTEGER NOT NULL DEFAULT 1,
  channels_json  TEXT NOT NULL DEFAULT '[]', -- empty = the default channels
  builtin        TEXT NOT NULL DEFAULT '',   -- key of a default rule
  created_at     INTEGER NOT NULL
);

CREATE TABLE incidents (
  id                INTEGER PRIMARY KEY,
  title             TEXT NOT NULL,
  status            TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','acknowledged','resolved')),
  severity          TEXT NOT NULL DEFAULT 'warn' CHECK (severity IN ('warn','bad')),
  started_at        INTEGER NOT NULL,
  updated_at        INTEGER NOT NULL,
  resolved_at       INTEGER NOT NULL DEFAULT 0,
  acked_by          TEXT NOT NULL DEFAULT '',
  acked_at          INTEGER NOT NULL DEFAULT 0,
  silenced_until    INTEGER NOT NULL DEFAULT 0,
  root_monitor_id   INTEGER NOT NULL DEFAULT 0,
  system_id         TEXT NOT NULL DEFAULT '',
  container_name    TEXT NOT NULL DEFAULT '',
  summary           TEXT NOT NULL DEFAULT '',
  likely_cause      TEXT NOT NULL DEFAULT '',
  cause_detail      TEXT NOT NULL DEFAULT '',
  cause_evidence    TEXT NOT NULL DEFAULT '[]',
  notified_severity TEXT NOT NULL DEFAULT '',
  last_alert_at     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX incidents_status ON incidents(status, started_at);
CREATE INDEX incidents_started ON incidents(started_at);

CREATE TABLE alerts (
  id             INTEGER PRIMARY KEY,
  rule_id        INTEGER REFERENCES alert_rules(id) ON DELETE SET NULL,
  rule_name      TEXT NOT NULL DEFAULT '',
  subject        TEXT NOT NULL, -- system:<id>, container:<system>/<name>, monitor:<id>
  system_id      TEXT NOT NULL DEFAULT '',
  container_name TEXT NOT NULL DEFAULT '',
  monitor_id     INTEGER NOT NULL DEFAULT 0,
  severity       TEXT NOT NULL CHECK (severity IN ('warn','bad')),
  state          TEXT NOT NULL CHECK (state IN ('firing','resolved')),
  started_at     INTEGER NOT NULL,
  resolved_at    INTEGER NOT NULL DEFAULT 0,
  value          REAL,
  text           TEXT NOT NULL,
  flapping       INTEGER NOT NULL DEFAULT 0,
  silenced       INTEGER NOT NULL DEFAULT 0,
  incident_id    INTEGER REFERENCES incidents(id) ON DELETE SET NULL
);
CREATE INDEX alerts_state ON alerts(state);
CREATE INDEX alerts_incident ON alerts(incident_id);
CREATE INDEX alerts_started ON alerts(started_at);

CREATE TABLE incident_events (
  id          INTEGER PRIMARY KEY,
  incident_id INTEGER NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
  ts          INTEGER NOT NULL,
  source      TEXT NOT NULL CHECK (source IN ('metrics','container','logs','uptime','alert','user','notify')),
  kind        TEXT NOT NULL,
  text        TEXT NOT NULL,
  detail      TEXT NOT NULL DEFAULT '', -- e.g. log lines shown under the entry
  ref_json    TEXT NOT NULL DEFAULT '{}',
  UNIQUE (incident_id, source, kind, ts, text)
);
CREATE INDEX incident_events_incident ON incident_events(incident_id, ts);

CREATE TABLE silences (
  id             INTEGER PRIMARY KEY,
  system_id      TEXT NOT NULL DEFAULT '',
  container_name TEXT NOT NULL DEFAULT '',
  monitor_id     INTEGER NOT NULL DEFAULT 0,
  rule_id        INTEGER NOT NULL DEFAULT 0,
  starts_at      INTEGER NOT NULL,
  ends_at        INTEGER NOT NULL,
  reason         TEXT NOT NULL DEFAULT '',
  created_by     TEXT NOT NULL DEFAULT '',
  created_at     INTEGER NOT NULL
);

ALTER TABLE notification_log ADD COLUMN incident_id INTEGER;
CREATE INDEX notification_log_incident ON notification_log(incident_id);
