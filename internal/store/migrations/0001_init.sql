CREATE TABLE nodes (
  id              TEXT PRIMARY KEY,
  name            TEXT NOT NULL DEFAULT '',
  kind            TEXT NOT NULL DEFAULT '',
  parent          TEXT NOT NULL DEFAULT '',
  source          TEXT NOT NULL DEFAULT '',
  availability    TEXT NOT NULL DEFAULT '',
  availability_at TEXT NOT NULL DEFAULT '',
  last_seen       TEXT NOT NULL DEFAULT ''
);

CREATE TABLE items (
  id     TEXT PRIMARY KEY,
  node   TEXT NOT NULL,
  key    TEXT NOT NULL,
  name   TEXT NOT NULL DEFAULT '',
  unit   TEXT NOT NULL DEFAULT '',
  kind   TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL DEFAULT '',
  value  TEXT NOT NULL DEFAULT '',
  num    REAL,
  seen   TEXT NOT NULL DEFAULT ''
);

CREATE INDEX items_node ON items (node);
