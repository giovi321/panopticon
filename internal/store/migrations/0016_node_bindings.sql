-- Map node bindings (DECISIONS 2026-12-08): a map node follows one or more
-- source entities, each a typed reference "<provider>:<id>" such as
-- agent:orion, item:orion/fs_usage/root, unit:orion/nextcloud.service,
-- probe:nextcloud/https or docker:orion.nextcloud.
--
-- An integration object (integration:<instance>/<ext>) is never stored
-- here: where it is bound stays in integration_bindings, the one record of
-- that. A row with state 'dismissed' records a suggestion the owner turned
-- down, so it is not offered again; it binds nothing.
CREATE TABLE node_bindings (
  node_id    TEXT NOT NULL,
  ref        TEXT NOT NULL,
  state      TEXT NOT NULL DEFAULT 'bound',
  created_at TEXT NOT NULL,
  created_by TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (node_id, ref)
);

CREATE INDEX node_bindings_ref ON node_bindings (ref);
