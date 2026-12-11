-- Rule mute (DECISIONS 2026-12-08). A muted rule keeps evaluating, but the
-- paging channels get none of its problems' events until muted_until_ms.
-- muted_until_ms is 0 for no mute. mute_set_ms is when the pending mute was
-- set; it stays non-zero until the "was muted" notice for the end of the
-- mute (or of an early unmute) has been queued.
ALTER TABLE rules ADD COLUMN muted_until_ms INTEGER NOT NULL DEFAULT 0;
ALTER TABLE rules ADD COLUMN muted_by TEXT NOT NULL DEFAULT '';
ALTER TABLE rules ADD COLUMN mute_set_ms INTEGER NOT NULL DEFAULT 0;
