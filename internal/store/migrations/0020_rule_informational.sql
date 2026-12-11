-- Informational rules (DECISIONS 2026-12-08). A problem of an informational
-- rule is listed apart, lights no stack light lamp and counts in no open
-- figure. The image update rule is the one such rule; it is found by what it
-- selects (the container update item), not by its name, which the owner may
-- have changed.
ALTER TABLE rules ADD COLUMN informational INTEGER NOT NULL DEFAULT 0;
UPDATE rules SET informational = 1 WHERE sel_key = 'container/update_available';
