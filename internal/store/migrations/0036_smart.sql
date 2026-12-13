-- SMART self-test results from the agents and the reviews of them. A result
-- is stored once: a retained replay hits the unique key. payload holds the
-- smartctl and arrays JSON and is cleared by the retention run; the row stays.

CREATE TABLE smart_tests (
  id              INTEGER PRIMARY KEY AUTOINCREMENT,
  node            TEXT NOT NULL,
  component       TEXT NOT NULL,
  serial          TEXT NOT NULL DEFAULT '',
  device          TEXT NOT NULL DEFAULT '',
  groups          TEXT NOT NULL DEFAULT '[]',
  type            TEXT NOT NULL,
  run_id          TEXT NOT NULL DEFAULT '',
  started_at      TEXT NOT NULL,
  ended_at        TEXT NOT NULL,
  result          TEXT NOT NULL,
  detail          TEXT NOT NULL DEFAULT '',
  lba_first_error INTEGER,
  power_on_hours  INTEGER,
  retries         INTEGER NOT NULL DEFAULT 0,
  report_lost     INTEGER NOT NULL DEFAULT 0,
  payload         TEXT,
  received_at     TEXT NOT NULL,
  UNIQUE (node, component, type, started_at)
);
CREATE INDEX smart_tests_component_ended ON smart_tests (component, ended_at);

CREATE TABLE smart_reviews (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  test_id     INTEGER,
  node        TEXT NOT NULL,
  component   TEXT NOT NULL,
  trigger     TEXT NOT NULL,
  target      TEXT NOT NULL DEFAULT '',
  state       TEXT NOT NULL DEFAULT 'pending',
  verdict     TEXT,
  confidence  TEXT NOT NULL DEFAULT '',
  summary     TEXT NOT NULL DEFAULT '',
  reasons     TEXT NOT NULL DEFAULT '[]',
  array_risk  TEXT NOT NULL DEFAULT '',
  actions     TEXT NOT NULL DEFAULT '[]',
  raw_text    TEXT NOT NULL DEFAULT '',
  cost_usd    REAL NOT NULL DEFAULT 0,
  tokens      INTEGER NOT NULL DEFAULT 0,
  attempts    INTEGER NOT NULL DEFAULT 0,
  not_before  TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL,
  finished_at TEXT NOT NULL DEFAULT '',
  score       INTEGER
);
CREATE UNIQUE INDEX smart_reviews_test ON smart_reviews (test_id) WHERE test_id IS NOT NULL;
CREATE INDEX smart_reviews_component_created ON smart_reviews (component, created_at);
CREATE INDEX smart_reviews_state ON smart_reviews (state, created_at);
