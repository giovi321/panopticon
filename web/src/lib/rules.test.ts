import { newRuleKeyFromHash } from "@/lib/rules"
import { describe, expect, it } from "vitest"
import { kindChoices, matchNodes, overrideCount, overrideWords, selectorWords, tagChoices, toggle, type Override, type Rule, type RuleNode } from "./rules"

const nodes: RuleNode[] = [
  { id: "orion", name: "ORION", kind: "host", tags: ["prod"] },
  { id: "pike", name: "PIKE", kind: "vm", tags: ["prod", "db"] },
  { id: "plex", name: "plex", kind: "lxc", tags: null },
  { id: "media", name: "media", kind: "stack" },
]

describe("selector matching", () => {
  it("takes any kind from the list", () => {
    const ids = matchNodes({ node: "*", key: "", kinds: ["host", "vm"] }, nodes).map((n) => n.id)
    expect(ids).toEqual(["orion", "pike"])
  })
  it("takes every kind when the list is empty or missing", () => {
    expect(matchNodes({ node: "*", key: "", kinds: [] }, nodes)).toHaveLength(4)
    expect(matchNodes({ node: "*", key: "" }, nodes)).toHaveLength(4)
  })
  it("needs all the tags, not one", () => {
    expect(matchNodes({ node: "*", key: "", tags: ["prod"] }, nodes)).toHaveLength(2)
    expect(matchNodes({ node: "*", key: "", tags: ["prod", "db"] }, nodes).map((n) => n.id)).toEqual(["pike"])
  })
  it("combines glob, kinds and tags", () => {
    expect(matchNodes({ node: "pi*", key: "", kinds: ["vm"], tags: ["prod"] }, nodes).map((n) => n.id)).toEqual(["pike"])
  })
})

describe("selector editor helpers", () => {
  it("toggles a value in and out", () => {
    expect(toggle(["a"], "b")).toEqual(["a", "b"])
    expect(toggle(["a", "b"], "a")).toEqual(["b"])
  })
  it("offers the known kinds, then other kinds in use or chosen", () => {
    const k = kindChoices([...nodes, { id: "x", name: "x", kind: "odd" }], ["zzz"])
    expect(k.slice(0, 2)).toEqual(["host", "vm"])
    expect(k).toContain("lxc")
    expect(k).toContain("container")
    expect(k).toContain("stack")
    expect(k.slice(-2)).toEqual(["odd", "zzz"])
  })
  it("offers node tags plus chosen ones, sorted", () => {
    expect(tagChoices(nodes, ["gone"])).toEqual(["db", "gone", "prod"])
  })
  it("reads lists for the rule row", () => {
    const w = selectorWords({ type: "availability", selector: { node: "*", key: "", kinds: ["host", "vm"], tags: ["prod"] } })
    expect(w.kinds).toEqual(["host", "vm"])
    expect(w.tags).toEqual(["prod"])
    expect(selectorWords({ type: "threshold", selector: { node: "*", key: "k" } }).kinds).toEqual([])
  })
})

const rule = { raise: "[VALUE] > 90", raiseFor: "5m", clear: "[VALUE] < 80", clearFor: "10m", worse: "", worseFor: "" } as Rule
const ov = (o: Partial<Override>): Override => ({ node: "orion", selected: true, setBy: "alex", setAt: "2026-12-10T09:12:00Z", ...o })

describe("overrideWords", () => {
  it("names a raise-only override against the rule", () => {
    expect(overrideWords(ov({ raise: "[VALUE] > 95" }), rule)).toBe("raise > 95 (rule > 90)")
  })
  it("names a duration-only override", () => {
    expect(overrideWords(ov({ clearFor: "15m" }), rule)).toBe("clear for 15m (rule 10m)")
  })
  it("lists several fields in a fixed order and says when a field has no rule value", () => {
    expect(overrideWords(ov({ clearFor: "15m", raise: "[VALUE] > 95", worse: "[VALUE] > 98" }), rule)).toBe(
      "raise > 95 (rule > 90), clear for 15m (rule 10m), worse > 98 (rule none)",
    )
  })
  it("leaves out fields equal to the rule", () => {
    expect(overrideWords(ov({ raise: "[VALUE] > 90", raiseFor: "2m" }), rule)).toBe("raise for 2m (rule 5m)")
    expect(overrideWords(ov({ raise: "[VALUE] > 90" }), rule)).toBe("as the rule")
  })
})

describe("overrideCount", () => {
  const r = (overrides?: Override[]) => ({ overrides }) as Rule
  it("is null for none", () => {
    expect(overrideCount(r())).toBeNull()
    expect(overrideCount(r([]))).toBeNull()
  })
  it("counts one node", () => {
    expect(overrideCount(r([ov({ raise: "[VALUE] > 95" })]))).toBe("1 node with its own limits")
  })
  it("counts nodes, not overrides", () => {
    expect(overrideCount(r([ov({ raise: "[VALUE] > 95" }), ov({ key: "mem/used", raiseFor: "1m" })]))).toBe("1 node with its own limits")
    expect(overrideCount(r([ov({ raise: "[VALUE] > 95" }), ov({ node: "plex", raiseFor: "1m" })]))).toBe("2 nodes with their own limits")
  })
})

describe("newRuleKeyFromHash", () => {
  it("reads the key of a prefilled new rule", () => {
    expect(newRuleKeyFromHash("#/rules?new=1&key=probe/web/up")).toBe("probe/web/up")
    expect(newRuleKeyFromHash("#/rules?new=1")).toBe("")
  })
  it("is null for any other address", () => {
    for (const h of ["#/rules", "#/rules/3", "#/rules?key=probe/web/up", "#/checks?new=1&key=a"]) expect(newRuleKeyFromHash(h)).toBeNull()
  })
})
