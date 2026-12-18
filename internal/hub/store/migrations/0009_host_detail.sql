-- Detail series behind the CPU, disk and network detail charts, one row per
-- key ("cpu|user", "disk|sda|util", "net|eth0|rxTotal", ...): averaged per
-- minute by the hub, rolled up per hour.
CREATE TABLE metrics_detail_1m (
  system_id TEXT NOT NULL,
  key       TEXT NOT NULL,
  ts        INTEGER NOT NULL,
  value     REAL NOT NULL,
  PRIMARY KEY (system_id, key, ts)
) WITHOUT ROWID;
CREATE INDEX metrics_detail_1m_ts ON metrics_detail_1m(ts);

CREATE TABLE metrics_detail_1h (
  system_id TEXT NOT NULL,
  key       TEXT NOT NULL,
  ts        INTEGER NOT NULL,
  value     REAL NOT NULL,
  PRIMARY KEY (system_id, key, ts)
) WITHOUT ROWID;
CREATE INDEX metrics_detail_1h_ts ON metrics_detail_1h(ts);

ALTER TABLE systems ADD COLUMN docker_version TEXT NOT NULL DEFAULT '';
