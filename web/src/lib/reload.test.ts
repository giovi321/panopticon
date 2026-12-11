import { describe, expect, it } from "vitest"
import { shouldReload } from "@/lib/reload"

describe("shouldReload", () => {
  it("reloads when the server commit differs", () => expect(shouldReload("a", "b", null)).toBe(true))
  it("keeps the page when the commits match", () => expect(shouldReload("a", "a", null)).toBe(false))
  it("does not reload twice for the same commit", () => expect(shouldReload("a", "b", "b")).toBe(false))
  it("ignores an unknown loaded commit", () => expect(shouldReload("", "b", null)).toBe(false))
  it("ignores an unknown server commit", () => expect(shouldReload("a", "", null)).toBe(false))
})
