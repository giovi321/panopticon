-- Issues, part B: the vault is the issue database. Three changes:
--
-- issue_number_reservations holds the numbers handed out ahead of a note
-- (the reservation tool), so that two writers do not pick the same number.
-- A reservation expires; the row is deleted when it ends.
--
-- vault_notes_number serves the lookup of an issue by its vault number
-- (#<n> in a reference).
--
-- vault_notes.status_written records the frontmatter status Panopticon last
-- wrote to a note, so that it overwrites status only while the note still
-- holds that value and never a value the owner set by hand.
--
-- Times are UTC RFC 3339 text. Back up the database before this migration
-- is deployed. A downgrade needs that backup: older binaries do not know
-- the column and the table.

CREATE TABLE issue_number_reservations (
  number      INTEGER PRIMARY KEY,
  actor       TEXT NOT NULL,
  reserved_at TEXT NOT NULL,
  expires_at  TEXT NOT NULL
);

CREATE INDEX vault_notes_number ON vault_notes (number);

ALTER TABLE vault_notes ADD COLUMN status_written TEXT NOT NULL DEFAULT '';
