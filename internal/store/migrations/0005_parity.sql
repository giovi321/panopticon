-- M6: parity with the n8n alerting. Maintenance windows, notices (the
-- maintenance and digest messages that belong to no single problem), the
-- digest queue, the rule's digest option and the ingest markers of items.

-- A maintenance window. scope is "all", "node:<glob>", "kind:<kind>" or
-- "tag:<tag>". ended_ms is set when the window was ended early. Times are
-- Unix milliseconds. started and summarized record that the start notice
-- and the summary were queued, so a restart sends neither twice.
CREATE TABLE maintenance (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  scope       TEXT NOT NULL,
  from_ms     INTEGER NOT NULL,
  until_ms    INTEGER NOT NULL,
  ended_ms    INTEGER NOT NULL DEFAULT 0,
  reason      TEXT NOT NULL DEFAULT '',
  created_by  TEXT NOT NULL DEFAULT '',
  source      TEXT NOT NULL DEFAULT 'api', -- api or switch
  created_ms  INTEGER NOT NULL,
  started     INTEGER NOT NULL DEFAULT 0,
  summarized  INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX maintenance_until ON maintenance (until_ms);

-- A notice is one message to one channel that is not an event of a problem:
-- maintenance started, maintenance summary, daily digest. Sent and retried
-- like deliveries.
CREATE TABLE notices (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  channel    TEXT NOT NULL,
  kind       TEXT NOT NULL,
  title      TEXT NOT NULL,
  body       TEXT NOT NULL,
  ref        TEXT NOT NULL DEFAULT '', -- maintenance:<id>, digest:<rule>:<due>
  status     TEXT NOT NULL DEFAULT 'pending',
  attempts   INTEGER NOT NULL DEFAULT 0,
  created_ms INTEGER NOT NULL,
  next_ms    INTEGER NOT NULL,
  done_ms    INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT ''
);

CREATE INDEX notices_due ON notices (channel, status, next_ms);
CREATE UNIQUE INDEX notices_ref ON notices (channel, kind, ref) WHERE ref <> '';

-- Events of digest rules held for a paging channel until the rule's daily
-- time (due_ms). notice_id is set once they went into a digest notice.
CREATE TABLE digest_events (
  id        INTEGER PRIMARY KEY AUTOINCREMENT,
  rule_id   INTEGER NOT NULL,
  channel   TEXT NOT NULL,
  event_id  INTEGER NOT NULL,
  due_ms    INTEGER NOT NULL,
  notice_id INTEGER NOT NULL DEFAULT 0
);

CREATE UNIQUE INDEX digest_events_unique ON digest_events (event_id, channel);
CREATE INDEX digest_events_due ON digest_events (notice_id, due_ms);

-- "daily HH:MM" or ''.
ALTER TABLE rules ADD COLUMN digest TEXT NOT NULL DEFAULT '';

-- Ingest markers: class "delivery_failure" for boot grace, and the nodes an
-- alert names (JSON array) for mixed alerts.
ALTER TABLE items ADD COLUMN class TEXT NOT NULL DEFAULT '';
ALTER TABLE items ADD COLUMN nodes TEXT NOT NULL DEFAULT '';
