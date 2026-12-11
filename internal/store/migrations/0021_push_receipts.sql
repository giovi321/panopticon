-- The last pushes received by each push instance (DECISIONS 2026-12-08, push
-- inbox). Bounded per instance by the code (PushReceiptKeep) and removed with
-- the instance. The body is kept only as a truncated preview; neither the
-- bearer token nor any header is stored.
CREATE TABLE push_receipts (
  id       INTEGER PRIMARY KEY AUTOINCREMENT,
  instance TEXT NOT NULL REFERENCES integrations (id) ON DELETE CASCADE,
  at       TEXT NOT NULL,
  sender   TEXT NOT NULL DEFAULT '',
  size     INTEGER NOT NULL DEFAULT 0,
  accepted INTEGER NOT NULL DEFAULT 0,
  error    TEXT NOT NULL DEFAULT '',
  nodes    INTEGER NOT NULL DEFAULT 0,
  links    INTEGER NOT NULL DEFAULT 0,
  items    INTEGER NOT NULL DEFAULT 0,
  complete INTEGER NOT NULL DEFAULT 0,
  waiting  TEXT NOT NULL DEFAULT '[]',
  waiting_n INTEGER NOT NULL DEFAULT 0,
  preview  TEXT NOT NULL DEFAULT ''
);
CREATE INDEX push_receipts_instance ON push_receipts (instance, id DESC);
