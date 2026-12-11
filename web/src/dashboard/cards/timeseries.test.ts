import { describe, expect, it } from "vitest"
import type { Rule } from "@/lib/rules"
import type { Series } from "@/lib/series"
import { chartLimit, orderLines } from "@/dashboard/cards/timeseries"

const ser = (node: string): Series => ({ item: `${node}/cpu`, node, key: "cpu", source: "own", points: [] })
const rule = (over: Partial<Rule>): Rule => ({
  id: 1,
  name: "CPU high",
  type: "threshold",
  selector: { node: "*", key: "cpu" },
  raise: "[VALUE] > 90",
  raiseFor: "5m",
  clearFor: "5m",
  severity: "warning",
  enabled: true,
  ...over,
})

describe("time series lines", () => {
  it("draws the ink node first and keeps the others' styles by their place in the list", () => {
    const names = new Map([["b", "B"]])
    const lines = orderLines([ser("a"), ser("b"), ser("c")], ["a", "b", "c"], "b", names)
    expect(lines.map((l) => [l.series.node, l.style, l.name])).toEqual([
      ["b", 0, "B"],
      ["a", 1, "a"],
      ["c", 2, "c"],
    ])
    // Dropping a's series (no history) does not repaint c.
    const fewer = orderLines([ser("b"), ser("c")], ["a", "b", "c"], "b", names)
    expect(fewer.find((l) => l.series.node === "c")!.style).toBe(2)
  })
  it("takes the lowest warning level of the rules on the chart's nodes", () => {
    const rules = [rule({}), rule({ id: 2, name: "Media CPU", selector: { node: "media", key: "cpu" }, raise: "[VALUE] > 80" })]
    expect(chartLimit(rules, ["srv"], "cpu", [])).toEqual({ value: 90, rule: "CPU high" })
    expect(chartLimit(rules, ["srv", "media"], "cpu", [])).toEqual({ value: 80, rule: "Media CPU" })
    expect(chartLimit(rules, ["srv"], "mem", [])).toBeNull()
    expect(chartLimit(null, ["srv"], "cpu", [])).toBeNull()
  })
})
