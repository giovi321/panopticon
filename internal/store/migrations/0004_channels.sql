-- M4: channels, the delivery outbox and the vault issue notes.

-- Per-rule routing (JSON object: event kind to channel ids, '' for the
-- defaults) and which problems get a vault issue note.
ALTER TABLE rules ADD COLUMN routes TEXT NOT NULL DEFAULT '';
ALTER TABLE rules ADD COLUMN track TEXT NOT NULL DEFAULT 'lasting';

-- One delivery per event and channel. The dispatcher creates them from the
-- events table, behind the cursor kept in meta (outbox_cursor); a worker per
-- channel sends them. Times are Unix milliseconds so they compare as numbers.
CREATE TABLE deliveries (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  problem_id INTEGER NOT NULL REFERENCES problems (id) ON DELETE CASCADE,
  event_id   INTEGER NOT NULL,
  channel    TEXT NOT NULL,
  kind       TEXT NOT NULL,
  status     TEXT NOT NULL DEFAULT 'pending', -- pending, sent, failed
  attempts   INTEGER NOT NULL DEFAULT 0,
  created_ms INTEGER NOT NULL,
  next_ms    INTEGER NOT NULL,
  done_ms    INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX deliveries_unique ON deliveries (event_id, channel, kind);
CREATE INDEX deliveries_due ON deliveries (channel, status, next_ms);
CREATE INDEX deliveries_problem ON deliveries (problem_id, id);

CREATE TABLE delivery_attempts (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  delivery_id INTEGER NOT NULL REFERENCES deliveries (id) ON DELETE CASCADE,
  at_ms       INTEGER NOT NULL,
  ok          INTEGER NOT NULL,
  error       TEXT NOT NULL DEFAULT ''
);

CREATE INDEX delivery_attempts_delivery ON delivery_attempts (delivery_id, id);

-- Problems that get a vault issue note, and since when. reopen_of names the
-- tracked problem of the same fingerprint whose note a reopen appends to.
CREATE TABLE tracked (
  problem_id  INTEGER PRIMARY KEY REFERENCES problems (id) ON DELETE CASCADE,
  fingerprint TEXT NOT NULL,
  at          TEXT NOT NULL,
  reason      TEXT NOT NULL,
  reopen_of   INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX tracked_fingerprint ON tracked (fingerprint);

-- The note file of each tracked problem; a reopen shares the file.
CREATE TABLE vault_notes (
  problem_id INTEGER PRIMARY KEY,
  number     INTEGER NOT NULL,
  file       TEXT NOT NULL
);

CREATE INDEX vault_notes_file ON vault_notes (file);

-- Thread lines per note file: own = 1 for lines Panopticon wrote (kept to
-- write a lost line again), own = 0 for lines read back and consumed. key is
-- a hash of the normalised line and its occurrence among equal lines.
CREATE TABLE vault_lines (
  file TEXT NOT NULL,
  key  TEXT NOT NULL,
  own  INTEGER NOT NULL,
  seq  INTEGER NOT NULL,
  text TEXT NOT NULL,
  PRIMARY KEY (file, key)
);
