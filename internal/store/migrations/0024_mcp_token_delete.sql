-- MCP tokens are deleted, not revoked. Rows revoked under 0023 go, so their
-- names can be used again; the MCP audit keeps the actor name as plain text.
-- The revoked_at column stays unused (older SQLite cannot drop it). Names are
-- unique without regard to case.
DELETE FROM mcp_tokens WHERE revoked_at <> '';
CREATE UNIQUE INDEX mcp_tokens_name_nocase ON mcp_tokens (name COLLATE NOCASE);
