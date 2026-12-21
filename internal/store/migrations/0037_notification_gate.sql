-- Notification gate. deliveries.status gains 'gated' (waiting for the gate)
-- and 'held' (the gate held it). gate_until_ms is the fail-open deadline of a
-- gated row; gate_decision_id names the decision that settled it.
ALTER TABLE deliveries ADD COLUMN gate_until_ms INTEGER NOT NULL DEFAULT 0;
ALTER TABLE deliveries ADD COLUMN gate_decision_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX deliveries_gate ON deliveries (status, gate_until_ms) WHERE status IN ('gated', 'held');

ALTER TABLE rules ADD COLUMN gate TEXT NOT NULL DEFAULT 'ai'; -- ai, always, never

-- One row per gate decision on one event. channels is a JSON array of the
-- channel ids the decision covers. source: ai, rule, fail-open, cap, paused,
-- follow, late_review, max_hold, released. run_id is shared by the decisions
-- of one AI request and is empty when no request was made; the daily run
-- budget counts distinct run ids. applied is 0 for a decision that moved no
-- delivery (the timeout release came first); it is then no gate state.
CREATE TABLE gate_decisions (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  event_id    INTEGER NOT NULL,
  issue_id    INTEGER NOT NULL,
  rule_id     INTEGER NOT NULL DEFAULT 0,
  channels    TEXT NOT NULL DEFAULT '[]',
  decision    TEXT NOT NULL,             -- notify, hold, attach
  reason      TEXT NOT NULL DEFAULT '',
  confidence  TEXT NOT NULL DEFAULT '',
  source      TEXT NOT NULL,
  target      TEXT NOT NULL DEFAULT '',
  model       TEXT NOT NULL DEFAULT '',
  cost_usd    REAL NOT NULL DEFAULT 0,
  latency_ms  INTEGER NOT NULL DEFAULT 0,
  attach_to   INTEGER NOT NULL DEFAULT 0,
  group_key   TEXT NOT NULL DEFAULT '',
  supersedes  INTEGER NOT NULL DEFAULT 0, -- the hold a late page or release replaces
  run_id      TEXT NOT NULL DEFAULT '',
  applied     INTEGER NOT NULL DEFAULT 1,
  created_ms  INTEGER NOT NULL
);
CREATE INDEX gate_decisions_issue ON gate_decisions (issue_id, id);
CREATE INDEX gate_decisions_created ON gate_decisions (created_ms);
CREATE INDEX gate_decisions_rule ON gate_decisions (rule_id, created_ms);

-- Feedback on a decision: from the owner (ui, telegram, mcp) or from the late
-- review (origin ai_review).
CREATE TABLE gate_feedback (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  decision_id INTEGER NOT NULL REFERENCES gate_decisions (id) ON DELETE CASCADE,
  verdict     TEXT NOT NULL,             -- missed, ok_hold, noise, useful
  origin      TEXT NOT NULL,             -- owner, ai_review
  actor       TEXT NOT NULL DEFAULT '',
  via         TEXT NOT NULL DEFAULT '',  -- ui, telegram, mcp, late_review
  note        TEXT NOT NULL DEFAULT '',
  created_ms  INTEGER NOT NULL
);
CREATE INDEX gate_feedback_decision ON gate_feedback (decision_id);

-- A Telegram button: the opaque token in callback_data keys this row; nothing
-- in the callback data itself is trusted.
CREATE TABLE telegram_actions (
  token        TEXT PRIMARY KEY,
  action       TEXT NOT NULL,   -- ack, snooze, useful, noise, page_me, all_fine, gate_off, test
  channel      TEXT NOT NULL,
  issue_id     INTEGER NOT NULL DEFAULT 0,
  decision_id  INTEGER NOT NULL DEFAULT 0,
  delivery_id  INTEGER NOT NULL DEFAULT 0,
  notice_id    INTEGER NOT NULL DEFAULT 0,
  data         TEXT NOT NULL DEFAULT '', -- all_fine: JSON list of decision ids
  one_shot     INTEGER NOT NULL DEFAULT 0,
  created_ms   INTEGER NOT NULL,
  expires_ms   INTEGER NOT NULL,
  used_ms      INTEGER NOT NULL DEFAULT 0,
  used_by      TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX telegram_actions_message ON telegram_actions (channel, delivery_id, notice_id, action, decision_id);

-- What a gate notice lists (summary: decision ids and refs), as JSON.
ALTER TABLE notices ADD COLUMN data TEXT NOT NULL DEFAULT '';
