-- AI targets: where the model-backed tasks run, which targets each task uses
-- and in what order, spend per target and task, and the configuration each
-- agent last reported.

-- A target saved in the UI. config holds it as JSON; a secret inside it is a
-- reference, never a value. managed_by is ui for a row saved in Settings.
CREATE TABLE ai_targets (
  id         TEXT PRIMARY KEY,
  position   INTEGER NOT NULL,
  type       TEXT NOT NULL,
  config     TEXT NOT NULL,
  managed_by TEXT NOT NULL DEFAULT 'ui',
  updated_at TEXT NOT NULL,
  updated_by TEXT NOT NULL
);

-- The ordered target list of each task.
CREATE TABLE ai_task_targets (
  task       TEXT NOT NULL,
  position   INTEGER NOT NULL,
  target_id  TEXT NOT NULL,
  managed_by TEXT NOT NULL DEFAULT 'ui',
  PRIMARY KEY (task, position)
);

-- Spend per day (UTC, YYYY-MM-DD), target and task, for the daily caps.
CREATE TABLE ai_spend (
  day        TEXT NOT NULL,
  target_id  TEXT NOT NULL,
  task       TEXT NOT NULL,
  usd        REAL NOT NULL DEFAULT 0,
  runs       INTEGER NOT NULL DEFAULT 0,
  tokens_in  INTEGER NOT NULL DEFAULT 0,
  tokens_out INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (day, target_id, task)
);

INSERT INTO ai_spend (day, target_id, task, usd, runs)
  SELECT day, target, 'triage', usd, runs FROM triage_spend;

DROP TABLE triage_spend;

-- The configuration each node last reported, one row per node.
CREATE TABLE agent_configs (
  node        TEXT PRIMARY KEY,
  version     TEXT NOT NULL,
  received_at TEXT NOT NULL,
  payload     TEXT NOT NULL
);
