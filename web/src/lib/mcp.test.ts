import { describe, expect, it } from "vitest"
import { checkName, registerCommand, type McpToken } from "@/lib/mcp"

const tok = (name: string): McpToken => ({ id: 1, name, prefix: "pnp_abcd", createdAt: "2026-12-09T10:00:00Z", createdBy: "alex" })

describe("mcp tokens", () => {
  it("accepts 1 to 64 characters of letters, digits, space, dot, dash and underscore", () => {
    expect(checkName("claude-code", [])).toBeNull()
    expect(checkName("a_1", [])).toBeNull()
    expect(checkName("a".repeat(64), [])).toBeNull()
    expect(checkName("a".repeat(65), [])).not.toBeNull()
    expect(checkName("Claude Code v1.2", [])).toBeNull()
    expect(checkName("  Padded  ", [])).toBeNull()
    expect(checkName("   ", [])).not.toBeNull()
    expect(checkName("", [])).not.toBeNull()
    expect(checkName("bad/name", [])).not.toBeNull()
  })

  it("refuses a taken name", () => {
    expect(checkName("triage", [tok("triage")])).toMatch(/exists/)
    expect(checkName("TRIAGE", [tok("triage")])).toMatch(/exists/)
  })

  it("builds the registration command with a bearer header", () => {
    expect(registerCommand("https://p.example", "pnp_x")).toBe(
      'claude mcp add --transport http panopticon https://p.example/mcp --header "Authorization: Bearer pnp_x"',
    )
  })
})
