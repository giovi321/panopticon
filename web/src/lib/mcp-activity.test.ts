import { describe, expect, it } from "vitest"
import { prettyArguments, summary, wasCut } from "@/lib/mcp-activity"

describe("MCP activity helpers", () => {
  it("indents arguments that parse", () => {
    expect(prettyArguments('{"id":3,"for":"2h"}')).toBe('{\n  "id": 3,\n  "for": "2h"\n}')
  })
  it("keeps text that does not parse, such as a cut value", () => {
    const cut = '{"layout":{"cards":[...(cut)'
    expect(prettyArguments(cut)).toBe(cut)
    expect(wasCut(cut)).toBe(true)
    expect(wasCut('{"id":1}')).toBe(false)
  })
  it("says so when there are no arguments", () => {
    expect(prettyArguments("")).toBe("No arguments")
    expect(summary("")).toBe("no arguments")
  })
  it("shortens a long line to the limit", () => {
    const s = summary('{"layout":' + "x".repeat(200) + "}", 40)
    expect(s.length).toBe(40)
    expect(s.endsWith("…")).toBe(true)
  })
})
