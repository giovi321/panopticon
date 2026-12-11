-- A notice can be about one problem (DECISIONS 2026-12-08, mute end): the
-- delivery then carries that problem and its link. 0 for a notice about none.
ALTER TABLE notices ADD COLUMN problem_id INTEGER NOT NULL DEFAULT 0;
