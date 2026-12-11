import { describe, expect, it } from "vitest"
import { canonicalHash, earlier, localRef, refPath, issueHref, issueRefFromHash, filterFromHash, hashForFilter, isHeld, isInformational, sortIssues, splitInformational, stampText, type Issue } from "./issues"

const p = (id: number, informational?: boolean): Issue => ({
  id,
  title: `p${id}`,
  severity: "warning",
  root: "h",
  children: null,
  opened: "2026-12-08T08:00:00Z",
  triage: "idle",
  ref: `L${id}`,
  events: [],
  informational,
})

describe("informational issues", () => {
  it("reads the flag from the data, not the title", () => {
    expect(isInformational(p(1, true))).toBe(true)
    expect(isInformational(p(2, false))).toBe(false)
    expect(isInformational(p(3))).toBe(false)
    expect({ ...p(4), title: "image update available" }).not.toHaveProperty("informational", true)
  })

  it("splits regular from updates and keeps the order", () => {
    const { regular, updates } = splitInformational([p(1), p(2, true), p(3), p(4, true)])
    expect(regular.map((x) => x.id)).toEqual([1, 3])
    expect(updates.map((x) => x.id)).toEqual([2, 4])
  })

  it("keeps the filter in the hash", () => {
    expect(filterFromHash("#/issues")).toEqual({ updates: false })
    expect(filterFromHash("#/issues?show=updates")).toEqual({ updates: true })
    expect(filterFromHash("#/issues?show=other")).toEqual({ updates: false })
    expect(hashForFilter({ updates: true })).toBe("#/issues?show=updates")
    expect(hashForFilter({ updates: false })).toBe("#/issues")
    expect(filterFromHash(hashForFilter({ updates: true })).updates).toBe(true)
  })
})

describe("held issues", () => {
  const held = (id: number, severity: "critical" | "warning", state: Issue["state"] = "open", heldUntil?: string): Issue => ({ ...p(id), severity, state, heldUntil })
  const FUTURE = "2999-01-01T00:00:00Z"
  it("isHeld needs an open issue and a future hold", () => {
    expect(isHeld(held(1, "critical", "open", FUTURE))).toBe(true)
    expect(isHeld(held(2, "critical", "open", "2000-01-01T00:00:00Z"))).toBe(false)
    expect(isHeld(held(3, "critical", "snoozed", FUTURE))).toBe(false)
    expect(isHeld(held(4, "critical"))).toBe(false)
  })
  it("sorts a held critical after an open warning and before an ignored one", () => {
    const list = [held(1, "critical", "ignored"), held(2, "critical", "open", FUTURE), held(3, "warning")]
    expect(sortIssues(list).map((x) => x.id)).toEqual([3, 2, 1])
  })
  it("ranks critical before warning inside rank 2", () => {
    const list = [held(1, "warning", "open", FUTURE), held(2, "warning", "snoozed"), held(3, "critical", "snoozed"), held(4, "critical", "open", FUTURE)]
    expect(sortIssues(list).map((x) => x.severity)).toEqual(["critical", "critical", "warning", "warning"])
  })
  it("stampText of a held issue starts with held until", () => {
    expect(stampText(held(1, "critical", "open", FUTURE))).toMatch(/^held until /)
  })
})

describe("issue refs in the address", () => {
  it("reads the ref", () => {
    expect(issueRefFromHash("#/issues/L27")).toBe("L27")
    expect(issueRefFromHash("#/issues/256")).toBe("256")
    expect(issueRefFromHash("#/issues")).toBeNull()
    expect(issueRefFromHash("#/problems/27")).toBeNull()
  })
  it("builds the address", () => {
    expect(issueHref("L27")).toBe("#/issues/L27")
    expect(issueHref("#256")).toBe("#/issues/256")
  })
})

describe("issue references", () => {
  const numbered = { ...p(27), ref: "#256", local: "L27" }
  it("refPath drops the hash", () => {
    expect(refPath("#256")).toBe("256")
    expect(refPath("L27")).toBe("L27")
  })
  it("canonicalHash moves L27 to the number and nothing else", () => {
    expect(canonicalHash("L27", numbered)).toBe("#/issues/256")
    expect(canonicalHash("256", numbered)).toBeNull()
    expect(canonicalHash("L27", { ref: "L27", local: "L27" })).toBeNull()
  })
  it("localRef names the row itself, not the number", () => {
    expect(localRef({ id: 4, local: "L4" })).toBe("L4")
    expect(localRef({ id: 9 })).toBe("L9")
    expect(issueHref(localRef({ id: 4, local: "L4" }))).toBe("#/issues/L4")
  })
  it("earlier drops the current row and keeps the newest first", () => {
    const rows = [{ ...p(5), ref: "#256" }, { ...p(27), ref: "#256" }, { ...p(9), ref: "#256" }]
    expect(earlier(rows, rows[1]).map((r) => r.id)).toEqual([9, 5])
  })
})
