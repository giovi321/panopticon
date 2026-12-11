-- Own rolling history of item values, the fallback source of "test against
-- last 7 days" when Home Assistant's recorder is not configured, not
-- reachable or has no entity for an item (DECISIONS 2026-12-07).

-- One row per item that ever had a value recorded. The id keeps the history
-- rows small.
CREATE TABLE history_series (
  id   INTEGER PRIMARY KEY,
  item TEXT NOT NULL UNIQUE
);

-- A value change, or an unchanged value sampled at most once per
-- history.sample_every. t is Unix seconds; v is NULL when the item had no
-- numeric value. Pruned per series by primary key, so no index on t.
CREATE TABLE history (
  series INTEGER NOT NULL,
  t      INTEGER NOT NULL,
  v      REAL,
  PRIMARY KEY (series, t)
) WITHOUT ROWID;
