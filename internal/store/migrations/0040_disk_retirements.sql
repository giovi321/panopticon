-- Disks marked removed by an admin. A row keeps who retired which disk and
-- when, and the disk that replaced it. last_seen is the disk's newest report
-- before it was retired; returned_at is set when it reports again, which ends
-- the retirement.
CREATE TABLE disk_retirements (
  id                 INTEGER PRIMARY KEY AUTOINCREMENT,
  node               TEXT NOT NULL,
  component          TEXT NOT NULL,
  serial             TEXT NOT NULL DEFAULT '',
  device             TEXT NOT NULL DEFAULT '',
  model              TEXT NOT NULL DEFAULT '',
  retired_at         TEXT NOT NULL,
  retired_by         TEXT NOT NULL DEFAULT '',
  replaced_by        TEXT NOT NULL DEFAULT '',
  replaced_by_serial TEXT NOT NULL DEFAULT '',
  replaced_by_device TEXT NOT NULL DEFAULT '',
  note               TEXT NOT NULL DEFAULT '',
  last_seen          TEXT NOT NULL DEFAULT '',
  returned_at        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX disk_retirements_node ON disk_retirements (node, retired_at);
