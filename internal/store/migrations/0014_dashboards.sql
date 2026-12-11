-- Status dashboards (DECISIONS 2026-12-08). One dashboard for now ("home");
-- the table takes several. layout is a JSON document: {"version": 1,
-- "cards": [{"id", "type", "x", "y", "w", "h", "settings", "css"}], "css"}.
-- A dashboard without a row shows the default layout; reset deletes the row.
CREATE TABLE dashboards (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  layout     TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
