import { describe, expect, it } from "vitest"
import { moveTarget, pageFromHash, pickPage, type DashboardPage } from "./dashboard-pages"

const p = (id: string, position: number): DashboardPage => ({ id, name: id, position, isDefault: false })

describe("pages", () => {
  it("reads the page from the hash", () => {
    expect(pageFromHash("#/status/rack")).toBe("rack")
    expect(pageFromHash("#/status/rack/")).toBe("rack")
    expect(pageFromHash("#/status/a%20b")).toBe("a b")
    expect(pageFromHash("#/status")).toBeNull()
    expect(pageFromHash("#/status/")).toBeNull()
    expect(pageFromHash("#/")).toBeNull()
    expect(pageFromHash("#/rules/3")).toBeNull()
  })
  it("picks the first page by position and names a missing one", () => {
    const pages = [p("home", 1), p("rack", 0)]
    expect(pickPage(null, "rack")).toEqual({ id: null, missing: null })
    expect(pickPage([], null)).toEqual({ id: "home", missing: null })
    expect(pickPage(pages, null)).toEqual({ id: "rack", missing: null })
    expect(pickPage(pages, "home")).toEqual({ id: "home", missing: null })
    expect(pickPage(pages, "gone")).toEqual({ id: "rack", missing: "gone" })
  })
  it("moves within the ends only", () => {
    const pages = [p("a", 0), p("b", 1), p("c", 2)]
    expect(moveTarget(pages, "b", -1)).toBe(0)
    expect(moveTarget(pages, "b", 1)).toBe(2)
    expect(moveTarget(pages, "a", -1)).toBeNull()
    expect(moveTarget(pages, "c", 1)).toBeNull()
    expect(moveTarget(pages, "x", 1)).toBeNull()
  })
})
