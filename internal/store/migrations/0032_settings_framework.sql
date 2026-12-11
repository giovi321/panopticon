-- Settings framework: who last stored a setting, encrypted secrets, and an
-- audit of every change. Existing document keys (for example "stacklight")
-- stay as they are.

ALTER TABLE settings ADD COLUMN updated_by TEXT NOT NULL DEFAULT '';

-- Secrets sealed by the secrets package; the store only holds the bytes.
CREATE TABLE secrets (
  name       TEXT PRIMARY KEY,
  ciphertext BLOB NOT NULL,
  nonce      BLOB NOT NULL,
  key_id     BLOB NOT NULL,
  updated_at TEXT NOT NULL,
  updated_by TEXT NOT NULL
);

-- One row per changed key. Secret rows record set, replaced or cleared in
-- new, never a value.
CREATE TABLE settings_audit (
  id    INTEGER PRIMARY KEY,
  at    TEXT NOT NULL,
  actor TEXT NOT NULL,
  via   TEXT NOT NULL CHECK (via IN ('ui', 'api', 'import', 'cli')),
  key   TEXT NOT NULL,
  old   TEXT,
  new   TEXT,
  note  TEXT NOT NULL DEFAULT ''
);
CREATE INDEX settings_audit_at ON settings_audit (at);
