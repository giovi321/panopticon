// MCP tokens (Settings, MCP): the bearer tokens of the /mcp endpoint.

export type McpToken = {
  id: number
  name: string
  prefix: string
  createdAt: string
  createdBy: string
  lastUsedAt?: string
}

// Created is the answer to a creation: the one time the token is shown.
export type Created = McpToken & { token: string }

export const NAME_RE = /^[A-Za-z0-9 ._-]{1,64}$/

// checkName is the issue with a token name, or null when it is fine.
export function checkName(name: string, existing: McpToken[]): string | null {
  name = name.trim()
  if (!name) return "Give the token a name"
  if (!NAME_RE.test(name)) return "Use 1 to 64 characters: letters, digits, space, dot, dash and underscore"
  if (existing.some((t) => t.name.toLowerCase() === name.toLowerCase())) return "A token with that name exists"
  return null
}

// registerCommand is the Claude Code command that registers the server with
// a token. The token is shown as given: the real one right after creation,
// a placeholder otherwise.
export function registerCommand(origin: string, token = "pnp_..."): string {
  return `claude mcp add --transport http panopticon ${origin}/mcp --header "Authorization: Bearer ${token}"`
}

async function answer<T>(r: Response): Promise<T> {
  if (r.ok) return (await r.json()) as T
  let msg = `${r.url.replace(location.origin, "")} answered ${r.status}`
  try {
    const b = (await r.json()) as { error?: string }
    if (b.error) msg = b.error
  } catch {
    // keep the status line
  }
  throw new Error(msg)
}

export function createToken(name: string): Promise<Created> {
  return fetch("/api/mcp/tokens", {
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    body: JSON.stringify({ name }),
  }).then(answer<Created>)
}

export async function deleteToken(id: number): Promise<void> {
  const r = await fetch(`/api/mcp/tokens/${id}`, { method: "DELETE", headers: { Accept: "application/json" } })
  if (!r.ok) await answer<unknown>(r)
}
