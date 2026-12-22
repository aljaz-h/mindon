-- mindon:foreign-keys-off
-- Phones and browsers that get push notifications. Keys come from the
-- browser and are only good for sending to that one device.
CREATE TABLE push_devices (
  id           INTEGER PRIMARY KEY,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name         TEXT NOT NULL DEFAULT '',
  endpoint     TEXT NOT NULL UNIQUE,
  p256dh       TEXT NOT NULL,
  auth         TEXT NOT NULL,
  created_at   INTEGER NOT NULL,
  last_sent_at INTEGER NOT NULL DEFAULT 0
);
-- Channel types are checked by the hub, not the table, so adding one no
-- longer needs a rebuild.
CREATE TABLE notification_channels_new (
  id         INTEGER PRIMARY KEY,
  name       TEXT NOT NULL,
  type       TEXT NOT NULL,
  config_enc TEXT NOT NULL,
  enabled    INTEGER NOT NULL DEFAULT 1,
  is_default INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);
INSERT INTO notification_channels_new (id, name, type, config_enc, enabled, is_default, created_at)
  SELECT id, name, type, config_enc, enabled, is_default, created_at FROM notification_channels;
DROP TABLE notification_channels;
ALTER TABLE notification_channels_new RENAME TO notification_channels;
