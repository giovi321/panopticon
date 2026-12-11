import { describe, expect, it } from "vitest"
import { countWords, figure } from "@/dashboard/cards/stat"
import { fixedAxis } from "@/lib/cards"
import type { DashboardData } from "@/dashboard/registry"

const data = (issues: { severity: string; title: string }[], hosts: { state: string; name: string }[]) =>
  ({
    tick: 0,
    hosts: { data: hosts, error: null },
    issues: { data: issues.map((p, i) => ({ id: i, state: "open", node: "n", ...p })), error: null },
    rules: { data: [], error: null },
    light: { data: null, error: null },
  }) as unknown as DashboardData

describe("zeros", () => {
  it("drops zero parts of a count line", () => {
    expect(countWords([[0, "critical"], [3, "warning"]], true)).toBe("3 warning")
    expect(countWords([[0, "critical"], [3, "warning"]], false)).toBe("0 critical, 3 warning")
    expect(countWords([[2, "critical"], [3, "warning"]], true)).toBe("2 critical, 3 warning")
  })
  it("marks a zero on a quiet metric, only when asked", () => {
    const d = data([], [{ state: "up", name: "a" }])
    expect(figure("issues.critical", d)?.quiet).toBe(true)
    expect(figure("issues.critical", d, false)?.quiet).toBeUndefined()
    expect(figure("hosts.down", d)?.quiet).toBe(true)
    // Hosts up is never quiet, and a non-zero figure is not.
    expect(figure("hosts.total", d)?.quiet).toBeUndefined()
    expect(figure("hosts.down", data([], [{ state: "down", name: "a" }]))?.quiet).toBeUndefined()
  })
  it("writes the issue line without zero parts", () => {
    const d = data([{ severity: "warning", title: "x" }, { severity: "warning", title: "y" }], [])
    expect(figure("issues.open", d)?.context).toBe("2 warning")
  })
})

describe("fixed axis", () => {
  it("reads the bounds and drops an inverted pair", () => {
    expect(fixedAxis({ yMin: 0, yMax: 50 })).toEqual({ yMin: 0, yMax: 50 })
    expect(fixedAxis({ yMax: 50 })).toEqual({ yMin: null, yMax: 50 })
    expect(fixedAxis({ yMin: "a" })).toEqual({ yMin: null, yMax: null })
    expect(fixedAxis({ yMin: 60, yMax: 50 })).toEqual({ yMin: null, yMax: null })
  })
})
