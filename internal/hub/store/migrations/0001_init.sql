-- Phase 1 schema. All timestamps are unix milliseconds.

CREATE TABLE users (
  id            INTEGER PRIMARY KEY,
  email         TEXT NOT NULL UNIQUE COLLATE NOCASE,
  name          TEXT NOT NULL DEFAULT '',
  password_hash TEXT NOT NULL,
  role          TEXT NOT NULL DEFAULT 'viewer' CHECK (role IN ('admin','editor','viewer')),
  totp_secret   TEXT,
  created_at    INTEGER NOT NULL
);

CREATE TABLE sessions (
  token_hash   TEXT PRIMARY KEY,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  csrf         TEXT NOT NULL,
  ip           TEXT NOT NULL DEFAULT '',
  user_agent   TEXT NOT NULL DEFAULT '',
  created_at   INTEGER NOT NULL,
  expires_at   INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL
);
CREATE INDEX sessions_user ON sessions(user_id);

CREATE TABLE systems (
  id             TEXT PRIMARY KEY,
  name           TEXT NOT NULL,
  tags           TEXT NOT NULL DEFAULT '',
  agent_key_hash TEXT UNIQUE,
  is_local       INTEGER NOT NULL DEFAULT 0,
  hostname       TEXT NOT NULL DEFAULT '',
  os             TEXT NOT NULL DEFAULT '',
  kernel         TEXT NOT NULL DEFAULT '',
  arch           TEXT NOT NULL DEFAULT '',
  cpu_model      TEXT NOT NULL DEFAULT '',
  cores          INTEGER NOT NULL DEFAULT 0,
  ram_bytes      INTEGER NOT NULL DEFAULT 0,
  ip             TEXT NOT NULL DEFAULT '',
  agent_version  TEXT NOT NULL DEFAULT '',
  has_docker     INTEGER NOT NULL DEFAULT 0,
  boot_time      INTEGER NOT NULL DEFAULT 0,
  status         TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','online','offline')),
  last_seen_at   INTEGER NOT NULL DEFAULT 0,
  created_at     INTEGER NOT NULL
);

CREATE TABLE enrollment_tokens (
  token_hash TEXT PRIMARY KEY,
  system_id  TEXT NOT NULL REFERENCES systems(id) ON DELETE CASCADE,
  created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
  expires_at INTEGER NOT NULL,
  used_at    INTEGER,
  created_at INTEGER NOT NULL
);

CREATE TABLE containers (
  id            INTEGER PRIMARY KEY,
  system_id     TEXT NOT NULL REFERENCES systems(id) ON DELETE CASCADE,
  docker_id     TEXT NOT NULL,
  name          TEXT NOT NULL,
  image         TEXT NOT NULL DEFAULT '',
  state         TEXT NOT NULL DEFAULT '',
  status        TEXT NOT NULL DEFAULT '',
  health        TEXT NOT NULL DEFAULT '',
  restart_count INTEGER NOT NULL DEFAULT 0,
  created       INTEGER NOT NULL DEFAULT 0,
  started_at    INTEGER NOT NULL DEFAULT 0,
  labels_json   TEXT NOT NULL DEFAULT '{}',
  ports_json    TEXT NOT NULL DEFAULT '[]',
  last_seen_at  INTEGER NOT NULL,
  created_at    INTEGER NOT NULL,
  UNIQUE (system_id, name)
);

CREATE TABLE disks (
  system_id    TEXT NOT NULL REFERENCES systems(id) ON DELETE CASCADE,
  device       TEXT NOT NULL,
  mount        TEXT NOT NULL,
  fs_type      TEXT NOT NULL DEFAULT '',
  total        INTEGER NOT NULL,
  used         INTEGER NOT NULL,
  smart_status TEXT NOT NULL DEFAULT '',
  smart_json   TEXT NOT NULL DEFAULT '',
  updated_at   INTEGER NOT NULL,
  PRIMARY KEY (system_id, device)
);

CREATE TABLE metrics_host_raw (
  system_id  TEXT NOT NULL,
  ts         INTEGER NOT NULL,
  cpu        REAL NOT NULL,
  mem_used   INTEGER NOT NULL,
  mem_total  INTEGER NOT NULL,
  swap       INTEGER NOT NULL,
  disk_read  REAL NOT NULL,
  disk_write REAL NOT NULL,
  net_rx     REAL NOT NULL,
  net_tx     REAL NOT NULL,
  temp_max   REAL,
  disk_used  INTEGER NOT NULL,
  disk_total INTEGER NOT NULL,
  gpu_json   TEXT,
  PRIMARY KEY (system_id, ts)
) WITHOUT ROWID;
CREATE INDEX metrics_host_raw_ts ON metrics_host_raw(ts);

-- Rollups: averages plus the max of the values that matter for alerting.
CREATE TABLE metrics_host_1m (
  system_id TEXT NOT NULL, ts INTEGER NOT NULL,
  cpu REAL, cpu_max REAL, mem_used INTEGER, mem_max INTEGER, mem_total INTEGER, swap INTEGER,
  disk_read REAL, disk_write REAL, net_rx REAL, net_tx REAL, temp_max REAL,
  disk_used INTEGER, disk_total INTEGER,
  PRIMARY KEY (system_id, ts)
) WITHOUT ROWID;
CREATE INDEX metrics_host_1m_ts ON metrics_host_1m(ts);

CREATE TABLE metrics_host_1h (
  system_id TEXT NOT NULL, ts INTEGER NOT NULL,
  cpu REAL, cpu_max REAL, mem_used INTEGER, mem_max INTEGER, mem_total INTEGER, swap INTEGER,
  disk_read REAL, disk_write REAL, net_rx REAL, net_tx REAL, temp_max REAL,
  disk_used INTEGER, disk_total INTEGER,
  PRIMARY KEY (system_id, ts)
) WITHOUT ROWID;
CREATE INDEX metrics_host_1h_ts ON metrics_host_1h(ts);

CREATE TABLE metrics_container_raw (
  container_id INTEGER NOT NULL, ts INTEGER NOT NULL,
  cpu REAL NOT NULL, mem INTEGER NOT NULL, mem_limit INTEGER NOT NULL,
  net_rx REAL NOT NULL, net_tx REAL NOT NULL, blk_r REAL NOT NULL, blk_w REAL NOT NULL,
  PRIMARY KEY (container_id, ts)
) WITHOUT ROWID;
CREATE INDEX metrics_container_raw_ts ON metrics_container_raw(ts);

CREATE TABLE metrics_container_1m (
  container_id INTEGER NOT NULL, ts INTEGER NOT NULL,
  cpu REAL, cpu_max REAL, mem INTEGER, mem_max INTEGER, mem_limit INTEGER,
  net_rx REAL, net_tx REAL, blk_r REAL, blk_w REAL,
  PRIMARY KEY (container_id, ts)
) WITHOUT ROWID;
CREATE INDEX metrics_container_1m_ts ON metrics_container_1m(ts);

CREATE TABLE metrics_container_1h (
  container_id INTEGER NOT NULL, ts INTEGER NOT NULL,
  cpu REAL, cpu_max REAL, mem INTEGER, mem_max INTEGER, mem_limit INTEGER,
  net_rx REAL, net_tx REAL, blk_r REAL, blk_w REAL,
  PRIMARY KEY (container_id, ts)
) WITHOUT ROWID;
CREATE INDEX metrics_container_1h_ts ON metrics_container_1h(ts);

-- Feed of things that happened (agent connects, container events, ...).
CREATE TABLE events (
  id           INTEGER PRIMARY KEY,
  ts           INTEGER NOT NULL,
  system_id    TEXT,
  container_id INTEGER,
  source       TEXT NOT NULL,
  kind         TEXT NOT NULL,
  severity     TEXT NOT NULL DEFAULT 'info' CHECK (severity IN ('info','ok','warn','bad')),
  text         TEXT NOT NULL,
  ref_json     TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX events_ts ON events(ts);
CREATE INDEX events_system ON events(system_id, ts);

CREATE TABLE kv (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
