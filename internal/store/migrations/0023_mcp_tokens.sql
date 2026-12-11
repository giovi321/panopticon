-- Bearer tokens for the MCP server under /mcp (Lane C, phase 1). Only the
-- SHA-256 of the token is stored; prefix is the first characters of the
-- token, kept for display. A revoked token keeps its row so the audit still
-- shows the name.
CREATE TABLE mcp_tokens (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  name         TEXT NOT NULL UNIQUE,
  hash         TEXT NOT NULL UNIQUE,
  prefix       TEXT NOT NULL,
  created_at   TEXT NOT NULL,
  created_by   TEXT NOT NULL DEFAULT '',
  last_used_at TEXT NOT NULL DEFAULT '',
  revoked_at   TEXT NOT NULL DEFAULT ''
);
