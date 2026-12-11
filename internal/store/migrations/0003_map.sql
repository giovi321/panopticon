-- M3: the map. Nodes gain map fields; links carry the dependencies; folds
-- record which child fingerprints are folded into which root-cause problem.
ALTER TABLE nodes ADD COLUMN origin TEXT NOT NULL DEFAULT 'reported';
ALTER TABLE nodes ADD COLUMN doc TEXT NOT NULL DEFAULT '';
ALTER TABLE nodes ADD COLUMN tags TEXT NOT NULL DEFAULT '[]';
ALTER TABLE nodes ADD COLUMN address TEXT NOT NULL DEFAULT '';
ALTER TABLE nodes ADD COLUMN pos_x REAL;
ALTER TABLE nodes ADD COLUMN pos_y REAL;

-- A link from from_node to to_node means from_node depends on to_node.
CREATE TABLE links (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,
  from_node      TEXT NOT NULL,
  to_node        TEXT NOT NULL,
  type           TEXT NOT NULL,
  failure_passes INTEGER NOT NULL,
  note           TEXT NOT NULL DEFAULT '',
  origin         TEXT NOT NULL DEFAULT 'manual'
);

CREATE UNIQUE INDEX links_unique ON links (from_node, to_node, type);

-- Keys of everything the outage-dependencies import has created or claimed,
-- so a re-run never recreates what was edited or deleted since.
CREATE TABLE map_imported (
  key TEXT PRIMARY KEY,
  at  TEXT NOT NULL
);

CREATE TABLE folds (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  problem_id  INTEGER NOT NULL REFERENCES problems (id) ON DELETE CASCADE,
  fingerprint TEXT NOT NULL,
  rule_id     INTEGER NOT NULL,
  node        TEXT NOT NULL,
  item_key    TEXT NOT NULL DEFAULT '',
  name        TEXT NOT NULL,
  title       TEXT NOT NULL,
  at          TEXT NOT NULL,
  ended       TEXT NOT NULL DEFAULT ''
);

-- One active fold per child fingerprint.
CREATE UNIQUE INDEX folds_one_active ON folds (fingerprint) WHERE ended = '';
CREATE INDEX folds_problem ON folds (problem_id, id);
