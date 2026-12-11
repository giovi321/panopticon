-- Stack light (DECISIONS 2026-12-08).

-- When the owner last acknowledged the problem: opened its page or took a
-- decision on it. Empty until then. A lamp blinks while the problem's last
-- raise or worsening is newer than this.
ALTER TABLE problems ADD COLUMN acknowledged_at TEXT NOT NULL DEFAULT '';

-- Settings edited in the UI, one JSON document per key (for example
-- "stacklight"). Generic: other screens add their own keys.
CREATE TABLE settings (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
