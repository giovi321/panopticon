-- Probe check results. check_results holds one row per result and is kept for
-- days; check_rollups folds them per check and hour and is kept for the year;
-- check_changes holds the state changes. t and hour are Unix seconds. quiet
-- marks a result taken while a maintenance window or a node hold covered the
-- node: rollups count it in total and maint, not in ok. check_pauses holds the
-- active pauses; an empty until lasts until the check is resumed.
CREATE TABLE check_results (node TEXT NOT NULL, check_id TEXT NOT NULL, t INTEGER NOT NULL,
  ok INTEGER NOT NULL, latency_ms REAL NOT NULL, err TEXT NOT NULL DEFAULT '', quiet INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (node, check_id, t)) WITHOUT ROWID;
CREATE INDEX check_results_t ON check_results (t);
CREATE TABLE check_rollups (node TEXT NOT NULL, check_id TEXT NOT NULL, hour INTEGER NOT NULL,
  total INTEGER NOT NULL, ok INTEGER NOT NULL, maint INTEGER NOT NULL,
  lat_min REAL NOT NULL, lat_sum REAL NOT NULL, lat_max REAL NOT NULL,
  PRIMARY KEY (node, check_id, hour)) WITHOUT ROWID;
CREATE TABLE check_changes (node TEXT NOT NULL, check_id TEXT NOT NULL, t INTEGER NOT NULL,
  state TEXT NOT NULL, err TEXT NOT NULL DEFAULT '', PRIMARY KEY (node, check_id, t, state)) WITHOUT ROWID;
CREATE INDEX check_changes_t ON check_changes (t);
CREATE TABLE check_pauses (node TEXT NOT NULL, check_id TEXT NOT NULL, until TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT '', set_by TEXT NOT NULL DEFAULT '', set_at TEXT NOT NULL, source TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (node, check_id));
