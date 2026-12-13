-- Local accounts: users, server-side sessions and the sign-in audit log.
-- Times are text in a fixed UTC format, so they sort and compare as text.

-- password_hash is a PHC string, empty for an OIDC user. No plaintext is ever stored.
CREATE TABLE users (
  id                   INTEGER PRIMARY KEY,
  username             TEXT NOT NULL UNIQUE COLLATE NOCASE,
  source               TEXT NOT NULL DEFAULT 'local' CHECK (source IN ('local', 'oidc')),
  password_hash        TEXT NOT NULL DEFAULT '',
  role                 TEXT NOT NULL DEFAULT 'viewer' CHECK (role IN ('admin', 'viewer')),
  disabled             INTEGER NOT NULL DEFAULT 0,
  must_change_password INTEGER NOT NULL DEFAULT 0,
  created_at           TEXT NOT NULL DEFAULT '',
  created_by           TEXT NOT NULL DEFAULT '',
  updated_at           TEXT NOT NULL DEFAULT '',
  password_changed_at  TEXT NOT NULL DEFAULT '',
  last_sign_in_at      TEXT NOT NULL DEFAULT '',
  last_sign_in_method  TEXT NOT NULL DEFAULT '',
  failed_count         INTEGER NOT NULL DEFAULT 0,
  locked_until         TEXT NOT NULL DEFAULT ''
);

-- id_hash is the SHA-256 of the session id; the id itself is never stored.
CREATE TABLE sessions (
  id_hash      TEXT PRIMARY KEY,
  user         TEXT NOT NULL COLLATE NOCASE,
  method       TEXT NOT NULL CHECK (method IN ('local', 'env', 'oidc')),
  created_at   TEXT NOT NULL,
  last_seen_at TEXT NOT NULL,
  expires_at   TEXT NOT NULL,
  remote       TEXT NOT NULL DEFAULT '',
  user_agent   TEXT NOT NULL DEFAULT '',
  revoked_at   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX sessions_user ON sessions (user);

-- Sign-in and account events. detail never holds a secret or a password.
CREATE TABLE auth_events (
  id      INTEGER PRIMARY KEY,
  at      TEXT NOT NULL,
  event   TEXT NOT NULL,
  actor   TEXT NOT NULL DEFAULT '',
  subject TEXT NOT NULL DEFAULT '',
  method  TEXT NOT NULL DEFAULT '',
  remote  TEXT NOT NULL DEFAULT '',
  outcome TEXT NOT NULL DEFAULT '',
  detail  TEXT NOT NULL DEFAULT ''
);
CREATE INDEX auth_events_at ON auth_events (at);
