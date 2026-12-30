CREATE TABLE folders (
  id         INTEGER PRIMARY KEY,
  screen     TEXT NOT NULL CHECK (screen IN ('checks', 'rules')),
  parent_id  INTEGER REFERENCES folders(id) ON DELETE CASCADE,
  name       TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
  position   INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  UNIQUE (screen, parent_id, name)
);
CREATE TABLE folder_items (
  screen    TEXT NOT NULL CHECK (screen IN ('checks', 'rules')),
  item_ref  TEXT NOT NULL,          -- checks: "node/id"; rules: the rule id as text
  folder_id INTEGER NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
  PRIMARY KEY (screen, item_ref)
);
CREATE INDEX folder_items_folder ON folder_items(folder_id);
