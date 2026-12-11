-- M5: agent triage.

-- When a rule's problems go to the triage targets: on_open, on_request or off.
ALTER TABLE rules ADD COLUMN triage TEXT NOT NULL DEFAULT 'on_request';

-- Spend per triage target and day (UTC, YYYY-MM-DD), for the daily caps.
CREATE TABLE triage_spend (
  day    TEXT NOT NULL,
  target TEXT NOT NULL,
  usd    REAL NOT NULL DEFAULT 0,
  runs   INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (day, target)
);
