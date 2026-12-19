-- Paused servers stay connected but their samples are dropped and alert
-- rules skip them.
ALTER TABLE systems ADD COLUMN paused INTEGER NOT NULL DEFAULT 0;

-- Earlier containers that had a container's name: one row per Docker id,
-- so a recreated container's predecessors can still be listed (and their
-- logs read while Docker or the log store still has them).
CREATE TABLE container_instances (
  container_id INTEGER NOT NULL REFERENCES containers(id) ON DELETE CASCADE,
  docker_id    TEXT NOT NULL,
  image        TEXT NOT NULL DEFAULT '',
  state        TEXT NOT NULL DEFAULT '',
  created      INTEGER NOT NULL DEFAULT 0,
  first_seen   INTEGER NOT NULL,
  last_seen    INTEGER NOT NULL,
  PRIMARY KEY (container_id, docker_id)
) WITHOUT ROWID;
