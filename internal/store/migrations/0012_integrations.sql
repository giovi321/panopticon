-- Integration instances and the bindings of their external objects to nodes.

-- One row per configured instance. config is the JSON object of the type's
-- fields; secret fields hold references (env:NAME, file:NAME), never values.
-- secret_hosts maps each secret field to the URL host it was saved with.
-- managed_by is 'ui' (edited in Settings) or 'file' (declared under
-- integrations.instances in the config file, read-only in the UI).
CREATE TABLE integrations (
  id            TEXT PRIMARY KEY,
  type          TEXT NOT NULL,
  name          TEXT NOT NULL,
  enabled       INTEGER NOT NULL DEFAULT 1,
  config        TEXT NOT NULL,
  secret_hosts  TEXT NOT NULL DEFAULT '{}',
  schema_ver    INTEGER NOT NULL,
  managed_by    TEXT NOT NULL DEFAULT 'ui',
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL,
  last_ok_at    TEXT NOT NULL DEFAULT '',
  last_error    TEXT NOT NULL DEFAULT '',
  last_error_at TEXT NOT NULL DEFAULT ''
);

-- External object to node. One row per object an instance has reported.
-- state is proposed, active, ignored or gone. proposed_node is the node a
-- proposed object would bind to (an existing node on a name or address
-- match, else the id it would get) and proposal says why: nodeid, name,
-- address or new. scope groups objects for a complete snapshot.
CREATE TABLE integration_bindings (
  instance      TEXT NOT NULL REFERENCES integrations (id) ON DELETE CASCADE,
  ext_id        TEXT NOT NULL,
  node_id       TEXT NOT NULL DEFAULT '',
  state         TEXT NOT NULL,
  ext_name      TEXT NOT NULL DEFAULT '',
  ext_kind      TEXT NOT NULL DEFAULT '',
  scope         TEXT NOT NULL DEFAULT '',
  proposed_node TEXT NOT NULL DEFAULT '',
  proposal      TEXT NOT NULL DEFAULT '',
  first_seen    TEXT NOT NULL,
  last_seen     TEXT NOT NULL,
  gone_since    TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (instance, ext_id)
);

CREATE INDEX integration_bindings_node ON integration_bindings (node_id);
