-- Item keys per integration instance (DECISIONS 2026-12-08). scoped_keys
-- puts the instance id in the item keys the instance writes,
-- "<type prefix>/<id>/<key>" instead of "<type prefix>/<key>". It is set
-- once, when the instance is created, and never changed. The Go step of
-- this migration (keyscope.go) sets it for the instances that exist (the
-- oldest of each type keeps plain keys) and moves the items of the others,
-- with their history, problems, rule selectors, map bindings and dashboard
-- cards.
ALTER TABLE integrations ADD COLUMN scoped_keys INTEGER NOT NULL DEFAULT 0;
