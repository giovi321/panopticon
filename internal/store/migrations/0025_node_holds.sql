-- Node holds: one row per map node whose paging is paused until a time. The
-- end time and the set time are UTC RFC 3339 text. The source is the surface
-- that set the hold.
CREATE TABLE node_holds (
    node   TEXT NOT NULL PRIMARY KEY,
    until  TEXT NOT NULL,
    note   TEXT NOT NULL DEFAULT '',
    set_by TEXT NOT NULL DEFAULT '',
    set_at TEXT NOT NULL,
    source TEXT NOT NULL CHECK (source IN ('web', 'mcp', 'triage'))
);
