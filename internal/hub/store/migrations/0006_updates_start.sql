-- Phase 6: image updates and the start page.

-- What agents report about each container's image.
ALTER TABLE containers ADD COLUMN image_ref         TEXT NOT NULL DEFAULT '';
ALTER TABLE containers ADD COLUMN image_id          TEXT NOT NULL DEFAULT '';
ALTER TABLE containers ADD COLUMN repo_digests_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE containers ADD COLUMN image_version     TEXT NOT NULL DEFAULT '';
-- The registry digest the last "update available" message was sent for, so
-- each new digest is announced once per container.
ALTER TABLE containers ADD COLUMN update_notified   TEXT NOT NULL DEFAULT '';

-- The registry's answer per image reference, shared by every container
-- using it. ref is normalised (registry-1.docker.io/library/nginx:1.27).
CREATE TABLE image_checks (
  ref             TEXT PRIMARY KEY,
  digest          TEXT NOT NULL DEFAULT '',
  version         TEXT NOT NULL DEFAULT '',
  version_digest  TEXT NOT NULL DEFAULT '',
  checked_at      INTEGER NOT NULL DEFAULT 0,
  changed_at      INTEGER NOT NULL DEFAULT 0,
  error           TEXT NOT NULL DEFAULT ''
);

-- Credentials for private registries; secret is sealed with MINDON_SECRET.
CREATE TABLE registries (
  id         INTEGER PRIMARY KEY,
  host       TEXT NOT NULL UNIQUE,
  username   TEXT NOT NULL DEFAULT '',
  secret     TEXT NOT NULL DEFAULT '',
  insecure   INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);

CREATE TABLE start_groups (
  id       INTEGER PRIMARY KEY,
  name     TEXT NOT NULL,
  position INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE start_tiles (
  id             INTEGER PRIMARY KEY,
  group_id       INTEGER REFERENCES start_groups(id) ON DELETE SET NULL,
  name           TEXT NOT NULL,
  url            TEXT NOT NULL,
  description    TEXT NOT NULL DEFAULT '',
  -- icon: "" (letter tile), "si:<slug>" (bundled), "img:<sha256>" (stored)
  icon           TEXT NOT NULL DEFAULT '',
  position       INTEGER NOT NULL DEFAULT 0,
  system_id      TEXT REFERENCES systems(id) ON DELETE SET NULL,
  container_name TEXT NOT NULL DEFAULT '',
  monitor_id     INTEGER REFERENCES monitors(id) ON DELETE SET NULL,
  public         INTEGER NOT NULL DEFAULT 1,
  created_at     INTEGER NOT NULL
);
CREATE INDEX start_tiles_group ON start_tiles(group_id, position);

-- Uploaded and fetched icons, addressed by content hash.
CREATE TABLE start_icons (
  id         TEXT PRIMARY KEY,
  mime       TEXT NOT NULL,
  data       BLOB NOT NULL,
  created_at INTEGER NOT NULL
);
