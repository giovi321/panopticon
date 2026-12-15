import { describe, expect, it } from "vitest"
import { addTokens, durationSeconds, joinDuration, splitDuration, stepNumber, tokens, unitOf } from "@/lib/setting-controls"

describe("setting controls", () => {
  it("reads durations in whole seconds", () => {
    expect(durationSeconds("2h15m")).toBe(8100)
    expect(durationSeconds("90s")).toBe(90)
    expect(durationSeconds("7d")).toBe(604800)
    expect(durationSeconds("0")).toBe(0)
    expect(durationSeconds("500ms")).toBeNull()
    expect(durationSeconds("5 minutes")).toBeNull()
    expect(durationSeconds("")).toBeNull()
  })
  it("shows the largest exact unit and writes days as hours", () => {
    expect(splitDuration(7200)).toEqual({ n: 2, unit: "h" })
    expect(splitDuration(8100)).toEqual({ n: 135, unit: "m" })
    expect(splitDuration(604800)).toEqual({ n: 7, unit: "d" })
    expect(splitDuration(0, "h")).toEqual({ n: 0, unit: "h" })
    expect(joinDuration(7, "d")).toBe("168h")
    expect(joinDuration(30, "s")).toBe("30s")
  })
  it("steps numbers within bounds", () => {
    expect(stepNumber("2", -1, 1)).toBe("1")
    expect(stepNumber("1", -1, 1)).toBe("1")
    expect(stepNumber("", 1, 0)).toBe("1")
    expect(stepNumber("4.5", 1, 0, undefined, true)).toBe("5.5")
  })
  it("names the unit in a label's brackets", () => {
    expect(unitOf("Keep notices for (days)")).toBe("days")
    expect(unitOf("Delivery attempts")).toBeNull()
  })
  it("splits and adds list entries without duplicates", () => {
    expect(tokens(" a, b ,, c")).toEqual(["a", "b", "c"])
    expect(addTokens(["a"], "b, a, c")).toEqual(["a", "b", "c"])
  })
})
