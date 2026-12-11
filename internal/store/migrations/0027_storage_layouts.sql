-- Storage layouts: one row per node that reports its disk layout. payload is
-- the latest agent report as received; last_complete (with last_complete_at)
-- is the latest complete report, '' when there is none; members_left is a JSON
-- array of the array members that dropped out and are still unresolved. All
-- times are UTC RFC 3339 text. The database must be backed up before 0027 is
-- deployed: a downgrade needs that pre-0027 backup.
CREATE TABLE storage_layouts (
    node             TEXT NOT NULL PRIMARY KEY,
    payload          TEXT NOT NULL,
    received_at      TEXT NOT NULL,
    complete         INTEGER NOT NULL,
    last_complete    TEXT NOT NULL DEFAULT '',
    last_complete_at TEXT NOT NULL DEFAULT '',
    members_left     TEXT NOT NULL DEFAULT '[]'
);
