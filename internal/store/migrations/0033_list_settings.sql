-- List-shaped settings stored in the UI. One table per list, one row per
-- item. config holds the item as JSON; a secret inside it is a reference
-- (secret:NAME, env:NAME or file:NAME), never a value. managed_by is ui for a
-- row saved in Settings.

CREATE TABLE channels_cfg (
  id         TEXT PRIMARY KEY,
  position   INTEGER NOT NULL,
  config     TEXT NOT NULL,
  managed_by TEXT NOT NULL DEFAULT 'ui',
  updated_at TEXT NOT NULL,
  updated_by TEXT NOT NULL
);

CREATE TABLE probe_checks (
  id         TEXT PRIMARY KEY,
  position   INTEGER NOT NULL,
  config     TEXT NOT NULL,
  managed_by TEXT NOT NULL DEFAULT 'ui',
  updated_at TEXT NOT NULL,
  updated_by TEXT NOT NULL
);

CREATE TABLE probe_groups (
  id         TEXT PRIMARY KEY,
  position   INTEGER NOT NULL,
  config     TEXT NOT NULL,
  managed_by TEXT NOT NULL DEFAULT 'ui',
  updated_at TEXT NOT NULL,
  updated_by TEXT NOT NULL
);

CREATE TABLE ingest_senders (
  id         TEXT PRIMARY KEY,
  position   INTEGER NOT NULL,
  config     TEXT NOT NULL,
  managed_by TEXT NOT NULL DEFAULT 'ui',
  updated_at TEXT NOT NULL,
  updated_by TEXT NOT NULL
);
