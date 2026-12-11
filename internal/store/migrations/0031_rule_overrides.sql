-- Per-node limits: an override replaces the fields it sets of a rule for one
-- node, or for one item on a node (item_key). Empty means "as the rule".
CREATE TABLE rule_overrides (
    rule_id    INTEGER NOT NULL REFERENCES rules (id) ON DELETE CASCADE,
    node       TEXT NOT NULL,
    item_key   TEXT NOT NULL DEFAULT '',
    raise      TEXT NOT NULL DEFAULT '',
    raise_for  TEXT NOT NULL DEFAULT '',
    clear      TEXT NOT NULL DEFAULT '',
    clear_for  TEXT NOT NULL DEFAULT '',
    worse      TEXT NOT NULL DEFAULT '',
    worse_for  TEXT NOT NULL DEFAULT '',
    set_by     TEXT NOT NULL,
    set_at     TEXT NOT NULL,
    source     TEXT NOT NULL,
    PRIMARY KEY (rule_id, node, item_key)
);
