-- A rule selector takes a list of node kinds and a list of node tags
-- (DECISIONS 2026-12-08). Both are JSON arrays of strings. The old single
-- sel_kind is copied into sel_kinds and no longer read; existing rules keep
-- selecting exactly what they selected.
ALTER TABLE rules ADD COLUMN sel_kinds TEXT NOT NULL DEFAULT '[]';
ALTER TABLE rules ADD COLUMN sel_tags  TEXT NOT NULL DEFAULT '[]';
UPDATE rules SET sel_kinds = json_array(sel_kind) WHERE sel_kind <> '';
