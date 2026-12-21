-- The verdict of a SMART review before any raise for an array partner. A
-- partner's review reads this, not the final verdict, so two mirrored drives
-- cannot keep raising each other. Empty for reviews stored before it existed.
ALTER TABLE smart_reviews ADD COLUMN base_verdict TEXT NOT NULL DEFAULT '';
