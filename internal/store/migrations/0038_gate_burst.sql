-- Burst cap and flood guard (decisions 359 to 378). deliveries.status gains
-- 'capped' (over the burst cap, waiting for the window's follow-up),
-- 'flooded' (over the flood ceiling, waiting for the hour's summary) and
-- 'covered' (final: listed in another page or in a summary notice, or a
-- silent recovery of a covered issue).
ALTER TABLE deliveries ADD COLUMN covered_by INTEGER NOT NULL DEFAULT 0;     -- delivery id of the page that listed it
ALTER TABLE deliveries ADD COLUMN covered_notice INTEGER NOT NULL DEFAULT 0; -- notice id of the summary that listed it
CREATE INDEX deliveries_sent_done ON deliveries (channel, done_ms) WHERE status = 'sent';
CREATE INDEX deliveries_waiting ON deliveries (status, next_ms) WHERE status IN ('capped', 'flooded');
