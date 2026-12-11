import { describe, expect, it } from "vitest"
import { NO_LEVELS, dialArc, fraction, gaugeScale, levelsFor, toneOf, withFallback } from "@/lib/gauge"
import type { Rule } from "@/lib/rules"

const rule = (over: Partial<Rule>): Rule => ({
  id: 1,
  name: "Disk usage",
  type: "threshold",
  selector: { node: "*", key: "fs_usage/*" },
  raise: "[VALUE] > 90",
  raiseFor: "5m",
  clearFor: "5m",
  severity: "warning",
  enabled: true,
  ...over,
})

describe("gauge levels from rules", () => {
  it("reads the warning and critical levels of the rules that select the item", () => {
    const rules = [
      rule({}),
      rule({ id: 2, name: "Disk full", raise: "[VALUE] >= 97", severity: "critical" }),
      rule({ id: 3, name: "Disk early", raise: "[VALUE] > 85", selector: { node: "ori*", key: "fs_usage/root" } }),
      rule({ id: 4, name: "Memory", selector: { node: "*", key: "memory_used" } }),
    ]
    expect(levelsFor(rules, "orion", "fs_usage/root")).toEqual({ warn: 85, crit: 97, below: false, from: "Disk early" })
    expect(levelsFor(rules, "kestrel", "fs_usage/root")).toEqual({ warn: 90, crit: 97, below: false, from: "Disk usage" })
    expect(levelsFor(rules, "kestrel", "cpu_usage")).toEqual(NO_LEVELS)
  })
  it("skips rules that are off, availability rules and conditions without a level", () => {
    const rules = [
      rule({ enabled: false }),
      rule({ type: "availability" }),
      rule({ raise: "[VALUE] == 1" }),
      rule({ raise: "[VALUE] != true" }),
      rule({ raise: "nonsense" }),
    ]
    expect(levelsFor(rules, "a", "fs_usage/root")).toEqual(NO_LEVELS)
    expect(levelsFor(null, "a", "k")).toEqual(NO_LEVELS)
  })
  it("checks kinds and tags when the node is known", () => {
    const rules = [rule({ selector: { node: "*", key: "fs_usage/*", kinds: ["vm"], tags: ["prod"] } })]
    expect(levelsFor(rules, "a", "fs_usage/root", { id: "a", name: "a", kind: "host", tags: ["prod"] }).warn).toBeNull()
    expect(levelsFor(rules, "a", "fs_usage/root", { id: "a", name: "a", kind: "vm", tags: ["prod"] }).warn).toBe(90)
    expect(levelsFor(rules, "a", "fs_usage/root", { id: "a", name: "a", kind: "vm", tags: [] }).warn).toBeNull()
    expect(levelsFor(rules, "a", "fs_usage/root").warn).toBe(90)
  })
  it("reads rules on low values the other way round", () => {
    const rules = [rule({ name: "Battery low", selector: { node: "*", key: "battery" }, raise: "[VALUE] < 30" }), rule({ name: "Battery empty", selector: { node: "*", key: "battery" }, raise: "[VALUE] <= 10", severity: "critical" })]
    const l = levelsFor(rules, "ups", "battery")
    expect(l).toEqual({ warn: 30, crit: 10, below: true, from: "Battery low" })
    expect(toneOf(50, l)).toBeUndefined()
    expect(toneOf(30, l)).toBe("ochre")
    expect(toneOf(8, l)).toBe("blaze")
  })
})

describe("gauge thresholds", () => {
  const l = { warn: 80, crit: 95, below: false, from: "x" }
  it("marks a value at or past a level", () => {
    expect(toneOf(79.9, l)).toBeUndefined()
    expect(toneOf(80, l)).toBe("ochre")
    expect(toneOf(95, l)).toBe("blaze")
    expect(toneOf(null, l)).toBeUndefined()
    expect(toneOf(100, NO_LEVELS)).toBeUndefined()
  })
  it("falls back to the table's 90 % mark for a percentage no rule watches", () => {
    expect(withFallback(NO_LEVELS, "%")).toEqual({ warn: 90, crit: null, below: false, from: null })
    expect(withFallback(NO_LEVELS, "°C")).toEqual(NO_LEVELS)
    expect(withFallback(l, "%")).toBe(l)
  })
  it("scales the dial", () => {
    expect(gaugeScale(61, NO_LEVELS, "%")).toEqual([0, 100])
    expect(gaugeScale(54, { ...NO_LEVELS, warn: 80 }, "°C")).toEqual([0, 100])
    expect(gaugeScale(3.2, NO_LEVELS, "kW")).toEqual([0, 5])
    expect(gaugeScale(54, NO_LEVELS, "°C", 20, 90)).toEqual([20, 90])
    expect(gaugeScale(54, NO_LEVELS, "°C", null, 10)).toEqual([0, 10])
  })
  it("clamps a value to the dial", () => {
    expect(fraction(50, 0, 100)).toBe(0.5)
    expect(fraction(-5, 0, 100)).toBe(0)
    expect(fraction(120, 0, 100)).toBe(1)
    expect(fraction(1, 5, 5)).toBe(0)
  })
  it("draws the long arc past 180 degrees", () => {
    expect(dialArc(0, 1)).toContain(" 0 1 1 ")
    expect(dialArc(0, 0.5)).toContain(" 0 0 1 ")
    expect(dialArc(0.5, 0.5)).toBe("")
  })
})
