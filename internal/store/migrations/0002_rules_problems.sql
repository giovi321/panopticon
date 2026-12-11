CREATE TABLE rules (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  name        TEXT NOT NULL,
  type        TEXT NOT NULL DEFAULT 'threshold',
  sel_node    TEXT NOT NULL DEFAULT '*',
  sel_key     TEXT NOT NULL DEFAULT '',
  sel_kind    TEXT NOT NULL DEFAULT '',
  raise_cond  TEXT NOT NULL DEFAULT '',
  raise_for   TEXT NOT NULL DEFAULT '',
  clear_cond  TEXT NOT NULL DEFAULT '',
  clear_for   TEXT NOT NULL DEFAULT '',
  worse_cond  TEXT NOT NULL DEFAULT '',
  worse_for   TEXT NOT NULL DEFAULT '',
  stale_after TEXT NOT NULL DEFAULT '',
  severity    TEXT NOT NULL DEFAULT 'warning',
  enabled     INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE problems (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  fingerprint   TEXT NOT NULL,
  rule_id       INTEGER NOT NULL,
  node          TEXT NOT NULL,
  item_key      TEXT NOT NULL DEFAULT '',
  root          TEXT NOT NULL DEFAULT '',
  title         TEXT NOT NULL,
  state         TEXT NOT NULL,
  severity      TEXT NOT NULL,
  opened        TEXT NOT NULL,
  resolved      TEXT NOT NULL DEFAULT '',
  snoozed_until TEXT NOT NULL DEFAULT '',
  reminded      TEXT NOT NULL DEFAULT ''
);

-- One open, snoozed or ignored problem per fingerprint.
CREATE UNIQUE INDEX problems_one_active ON problems (fingerprint) WHERE state <> 'resolved';
CREATE INDEX problems_node ON problems (node);

CREATE TABLE events (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  problem_id INTEGER NOT NULL REFERENCES problems (id) ON DELETE CASCADE,
  at         TEXT NOT NULL,
  kind       TEXT NOT NULL,
  actor      TEXT NOT NULL,
  body       TEXT NOT NULL
);

CREATE INDEX events_problem ON events (problem_id, id);

CREATE TABLE meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
