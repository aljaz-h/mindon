-- mindon:foreign-keys-off
-- Accounts sign in with a username; email becomes optional. Rebuilt the way
-- SQLite documents (new table, copy, drop, rename) with foreign keys off, so
-- sessions, API keys and recovery codes keep pointing at their users.
CREATE TABLE users_new (
  id                   INTEGER PRIMARY KEY,
  username             TEXT NOT NULL UNIQUE COLLATE NOCASE,
  email                TEXT UNIQUE COLLATE NOCASE,
  name                 TEXT NOT NULL DEFAULT '',
  password_hash        TEXT NOT NULL,
  role                 TEXT NOT NULL DEFAULT 'viewer' CHECK (role IN ('admin','editor','viewer')),
  totp_secret          TEXT,
  created_at           INTEGER NOT NULL,
  totp_enabled         INTEGER NOT NULL DEFAULT 0,
  totp_last_step       INTEGER NOT NULL DEFAULT 0,
  oidc_subject         TEXT,
  last_login_at        INTEGER NOT NULL DEFAULT 0,
  must_change_password INTEGER NOT NULL DEFAULT 0
);
-- Existing accounts keep signing in with their email, which becomes their username.
INSERT INTO users_new (id, username, email, name, password_hash, role, totp_secret, created_at, totp_enabled, totp_last_step, oidc_subject, last_login_at)
  SELECT id, email, email, name, password_hash, role, totp_secret, created_at, totp_enabled, totp_last_step, oidc_subject, last_login_at FROM users;
DROP TABLE users;
ALTER TABLE users_new RENAME TO users;
CREATE UNIQUE INDEX users_oidc ON users(oidc_subject) WHERE oidc_subject IS NOT NULL;
