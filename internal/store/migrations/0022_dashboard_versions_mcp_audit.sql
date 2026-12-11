-- Dashboard layout versions and the audit of the MCP write tools.
--
-- dashboard_versions: every apply of a layout (the web save, a reset, an MCP
-- tool, a rollback) stores a numbered version, n counting up per dashboard.
-- The code keeps the newest DashboardVersionKeep (100) per dashboard. source
-- is web or mcp; actor is the signed-in user or the name of the token.
CREATE TABLE dashboard_versions (
  dashboard TEXT NOT NULL,
  n         INTEGER NOT NULL,
  at        TEXT NOT NULL,
  actor     TEXT NOT NULL,
  source    TEXT NOT NULL CHECK (source IN ('web', 'mcp')),
  note      TEXT NOT NULL DEFAULT '',
  name      TEXT NOT NULL,
  layout    TEXT NOT NULL,
  PRIMARY KEY (dashboard, n)
);

-- mcp_audit: one row per call of an MCP write tool, failed calls included.
-- arguments is the call's JSON input, cut to 8 KiB by the code; it never
-- carries a secret because no write tool takes one. The code keeps the
-- newest MCPAuditKeep (5000) rows.
CREATE TABLE mcp_audit (
  id        INTEGER PRIMARY KEY AUTOINCREMENT,
  at        TEXT NOT NULL,
  actor     TEXT NOT NULL,
  tool      TEXT NOT NULL,
  arguments TEXT NOT NULL DEFAULT '',
  outcome   TEXT NOT NULL CHECK (outcome IN ('ok', 'error')),
  error     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX mcp_audit_at ON mcp_audit (id DESC);
