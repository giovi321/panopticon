// The MCP activity log (GET /api/mcp/audit) and the dashboard layout
// versions (GET /api/dashboards/home/versions): types and the small
// helpers the Settings pages share.

export type AuditEntry = {
  id: number
  at: string
  actor: string
  tool: string
  arguments: string
  outcome: "ok" | "error"
  error?: string
}

export type AuditList = { keep: number; maxArguments: number; entries: AuditEntry[] }

export type LayoutVersion = {
  n: number
  at: string
  actor: string
  source: "web" | "mcp"
  note?: string
  name: string
  cards: number
}

export type VersionList = { keep: number; versions: LayoutVersion[] }

// prettyArguments shows a call's stored arguments as indented JSON when they
// parse; a cut value (the server ends it with "...(cut)") stays as text.
export function prettyArguments(raw: string): string {
  if (!raw) return "No arguments"
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

// wasCut says whether the server cut the stored arguments to its size limit.
export function wasCut(raw: string): boolean {
  return raw.endsWith("...(cut)")
}

// summary is the one line shown for a call before it is expanded: the
// arguments squeezed to one line and shortened.
export function summary(raw: string, max = 90): string {
  const one = raw.replace(/\s+/g, " ").trim()
  if (!one) return "no arguments"
  return one.length > max ? `${one.slice(0, max - 1)}…` : one
}

export const SOURCE_LABEL: Record<string, string> = { web: "Web", mcp: "MCP" }
