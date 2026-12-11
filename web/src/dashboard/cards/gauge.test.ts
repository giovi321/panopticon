import { describe, expect, it } from "vitest"
import { resolved } from "@/dashboard/cards/gauge"
import { newGaugeItem } from "@/lib/cards"
import type { RuleItem } from "@/lib/rules"

const item = (node: string, num: number): RuleItem => ({ id: `${node}/cpu_usage`, node, key: "cpu_usage", name: "CPU usage", unit: "%", kind: "number", value: String(num), num })

describe("resolved", () => {
  it("reads the value of the gauge's own node", () => {
    const items = [item("n2", 90), item("n1", 12)]
    expect(resolved(newGaugeItem("n1", "cpu_usage"), items, null).value).toBe(12)
    expect(resolved(newGaugeItem("n2", "cpu_usage"), items, null).value).toBe(90)
  })
  it("has no value for a node that does not report the key", () => {
    expect(resolved(newGaugeItem("n3", "cpu_usage"), [item("n1", 12)], null).value).toBeNull()
  })
})

describe("normalizeCard", () => {
  it("drops the card-level node of an old gauge card and keeps each gauge's node", async () => {
    await import("@/dashboard/cards")
    const { normalizeCard } = await import("@/dashboard/registry")
    const card = { id: "g", type: "gauge", x: 0, y: 0, w: 5, h: 3, css: "", settings: { node: "orion", gauges: [{ key: "cpu_usage" }, { key: "memory_used" }] } }
    const out = normalizeCard(card as never)
    expect(out.settings.node).toBeUndefined()
    expect((out.settings.gauges as { node: string; key: string }[]).map((g) => `${g.node}/${g.key}`)).toEqual(["orion/cpu_usage", "orion/memory_used"])
  })
})
