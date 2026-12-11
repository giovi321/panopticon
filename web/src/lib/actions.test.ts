import { describe, expect, it } from "vitest"
import { checkBody, draftKey, groupState, limitValue, meterRange, needsOwnDialog, parseDur, routeLine, savedText, saveSteps, scopeChoices, wasText, withLimitValue } from "@/lib/actions"
import type { IssueRule, Limits } from "@/lib/issues"

const rule = (o: Partial<IssueRule> = {}): IssueRule => ({
  id: 3,
  type: "threshold",
  numeric: true,
  matched: 14,
  itemsOnNode: 1,
  unit: "%",
  ruleLimits: { raise: "[VALUE] > 90", raiseFor: "10m", clear: "[VALUE] < 80", clearFor: "10m" },
  ...o,
})

describe("groupState", () => {
  it("names each state", () => {
    expect(groupState({ id: 3, deleted: true })).toBe("deleted")
    expect(groupState(rule({ informational: true }))).toBe("informational")
    expect(groupState(rule({ type: "availability", numeric: false }))).toBe("durations")
    expect(groupState(rule({ numeric: false }))).toBe("condition")
    expect(groupState(rule())).toBe("editable")
  })
})

describe("meterRange", () => {
  it("uses 0 to 100 for percent", () => expect(meterRange("%", [90, 80, 91])).toEqual({ min: 0, max: 100 }))
  it("widens for a spike", () => {
    const r = meterRange("", [90, 80, 400])
    expect(r.min).toBe(0)
    expect(r.max).toBeGreaterThanOrEqual(400)
  })
  it("handles negatives", () => {
    const r = meterRange("°C", [-5, -10, -2])
    expect(r.max).toBe(0)
    expect(r.min).toBeLessThanOrEqual(-10)
  })
  it("never returns NaN", () => {
    const r = meterRange("", [NaN, 0])
    expect(Number.isFinite(r.min) && Number.isFinite(r.max) && r.max > r.min).toBe(true)
  })
})

describe("limits as numbers", () => {
  it("reads and writes the value", () => {
    expect(limitValue("[VALUE] > 90")).toBe(90)
    expect(limitValue("[VALUE] == true")).toBe(1)
    expect(limitValue(undefined)).toBeNull()
    expect(withLimitValue("[VALUE] >= 90", 95)).toBe("[VALUE] >= 95")
    expect(wasText("[VALUE] > 95", "[VALUE] > 90")).toBe("(was 90)")
    expect(wasText("[VALUE] > 90", "[VALUE] > 90")).toBeNull()
  })
})

describe("routeLine", () => {
  const routes = { raised: ["telegram", "mqtt", "vault"], worse: ["telegram", "mqtt", "vault"], reminder: ["mqtt", "vault"], recovered: ["mqtt", "vault"] }
  it("groups kinds by channels", () => {
    expect(routeLine(routes)).toBe("raised and worse to telegram, mqtt and vault; reminders daily and recovered to mqtt and vault")
  })
  it("adds the digest", () => {
    expect(routeLine(routes, "daily 08:00")).toBe(
      "raised and worse to telegram, mqtt and vault; reminders daily and recovered to mqtt and vault; paging channels once a day at 08:00",
    )
  })
})

describe("scopeChoices", () => {
  it("offers two choices for one item", () => {
    const c = scopeChoices(rule(), "orion", "Memory")
    expect(c.map((x) => x.label)).toEqual(["Every node", "Only orion"])
    expect(c[0].hint).toBe("The rule matches all 14 nodes.")
    expect(c[1].hint).toBe("Keeps 90% everywhere else. Adds a per-node limit to the rule.")
  })
  it("offers the item for several", () => {
    const c = scopeChoices(rule({ itemsOnNode: 3 }), "orion", "fs_usage/root")
    expect(c.map((x) => x.label)).toEqual(["Every node", "Only orion", "Only fs_usage/root on orion"])
  })
  it("words a node that has its own limit", () => {
    const c = scopeChoices(rule({ own: { node: "orion" } }), "orion", "Memory")
    expect(c[1].hint).toBe("Changes orion's own limit.")
  })
})

const orig: Limits = { raise: "[VALUE] > 90", raiseFor: "10m", clear: "[VALUE] < 80", clearFor: "10m" }
const at = (raise: string): Limits => ({ ...orig, raise })
const none = { ruleLimits: orig, own: null }
const nodeWide = { ruleLimits: orig, own: {} }
const keyedOwn = { ruleLimits: orig, own: { key: "fs_usage/root" } }
const O = "/api/rules/3/overrides/orion"

describe("saveSteps", () => {
  it("puts the node limit", () => {
    expect(saveSteps(3, "orion", { kind: "node" }, at("[VALUE] > 95"), orig, false, none)).toEqual([{ method: "PUT", url: O, body: { raise: "[VALUE] > 95" } }])
  })
  it("patches when switched to every node", () => {
    expect(saveSteps(3, "orion", { kind: "every" }, at("[VALUE] > 95"), orig, false, none)).toEqual([{ method: "PATCH", url: "/api/rules/3", body: { raise: "[VALUE] > 95" } }])
  })
  it("I1: also removes the own limit first, with its key, then patches", () => {
    expect(saveSteps(3, "orion", { kind: "every" }, at("[VALUE] > 95"), orig, true, keyedOwn)).toEqual([
      { method: "DELETE", url: `${O}?key=fs_usage%2Froot` },
      { method: "PATCH", url: "/api/rules/3", body: { raise: "[VALUE] > 95" } },
    ])
  })
  it("F: every node with no edit and alsoRemoveOwn is only the DELETE", () => {
    expect(saveSteps(3, "orion", { kind: "every" }, orig, orig, true, nodeWide)).toEqual([{ method: "DELETE", url: O }])
    expect(saveSteps(3, "orion", { kind: "every" }, orig, orig, false, nodeWide)).toEqual([])
  })
  it("A: a node put carries the fields that differ from the rule and from what was in force", () => {
    const inForce = at("[VALUE] > 95")
    const d: Limits = { ...inForce, clearFor: "5m" }
    expect(saveSteps(3, "orion", { kind: "node" }, d, inForce, false, nodeWide)[0].body).toEqual({ raise: "[VALUE] > 95", clearFor: "5m" })
  })
  it("sends the key for an item", () => {
    expect(saveSteps(3, "orion", { kind: "item", key: "fs_usage/root" }, at("[VALUE] > 95"), orig, false, none)[0].body).toEqual({ key: "fs_usage/root", raise: "[VALUE] > 95" })
  })
  it("sends nothing when nothing changed", () => {
    expect(saveSteps(3, "orion", { kind: "node" }, orig, orig, false, none)).toEqual([])
    expect(saveSteps(3, "orion", { kind: "item", key: "k" }, orig, orig, false, nodeWide)).toEqual([])
  })
  it("B: node scope back at the rule removes a node-wide own limit", () => {
    expect(saveSteps(3, "orion", { kind: "node" }, orig, at("[VALUE] > 95"), false, nodeWide)).toEqual([{ method: "DELETE", url: O }])
  })
  it("C: item scope over a node-wide limit puts explicit rule values", () => {
    expect(saveSteps(3, "orion", { kind: "item", key: "k" }, orig, at("[VALUE] > 95"), false, nodeWide)).toEqual([
      { method: "PUT", url: O, body: { key: "k", raise: "[VALUE] > 90" } },
    ])
  })
  it("C: a keyed own limit set back to 90 is a put of the item", () => {
    expect(saveSteps(3, "orion", { kind: "item", key: "fs_usage/root" }, orig, at("[VALUE] > 97"), false, keyedOwn)).toEqual([
      { method: "PUT", url: O, body: { key: "fs_usage/root", raise: "[VALUE] > 90" } },
    ])
  })
  it("node scope with a keyed own limit never deletes it", () => {
    expect(saveSteps(3, "orion", { kind: "node" }, orig, at("[VALUE] > 97"), false, keyedOwn)[0].method).toBe("PUT")
  })
})

describe("checkBody and draftKey", () => {
  const o2: Limits = { raise: "[VALUE] > 90", raiseFor: "10m" }
  const d2: Limits = { raise: "[VALUE] > 95", raiseFor: "10m" }
  const b2 = { ruleLimits: o2, own: null }
  it("builds the bodies", () => {
    expect(checkBody({ kind: "every" }, "orion", d2, o2, "L27", b2)).toEqual({ rule: { raise: "[VALUE] > 95" }, issue: "L27" })
    expect(checkBody({ kind: "item", key: "k" }, "orion", d2, o2, "L27", b2)).toEqual({ override: { node: "orion", key: "k", raise: "[VALUE] > 95" }, issue: "L27" })
  })
  it("removes a node-wide override when the node draft is back at the rule", () => {
    expect(checkBody({ kind: "node" }, "orion", orig, at("[VALUE] > 95"), "L27", nodeWide)).toEqual({ removeOverrides: [{ node: "orion" }], issue: "L27" })
  })
  it("puts explicit rule values for an item over a node-wide limit", () => {
    expect(checkBody({ kind: "item", key: "k" }, "orion", orig, at("[VALUE] > 95"), "L27", nodeWide)).toEqual({
      override: { node: "orion", key: "k", raise: "[VALUE] > 90" },
      issue: "L27",
    })
  })
  it("describes the removal of the own limit on every node", () => {
    expect(checkBody({ kind: "every" }, "orion", d2, o2, "L27", { ruleLimits: o2, own: { key: "k" } }, true)).toEqual({
      rule: { raise: "[VALUE] > 95" },
      removeOverrides: [{ node: "orion", key: "k" }],
      issue: "L27",
    })
  })
  it("F: every node with no edit and alsoRemoveOwn is only removeOverrides", () => {
    expect(checkBody({ kind: "every" }, "orion", orig, orig, "L27", nodeWide, true)).toEqual({ removeOverrides: [{ node: "orion" }], issue: "L27" })
  })
  it("changes the key after another edit", () => {
    expect(draftKey({ kind: "node" }, d2)).not.toBe(draftKey({ kind: "node" }, { ...d2, raise: "[VALUE] > 96" }))
    expect(draftKey({ kind: "node" }, d2)).toBe(draftKey({ kind: "node" }, { ...d2 }))
  })
})

describe("needsOwnDialog", () => {
  it("asks only for every node while this issue has its own limit", () => {
    expect(needsOwnDialog(rule({ own: { node: "orion" } }), { kind: "every" })).toBe(true)
    expect(needsOwnDialog(rule({ own: null }), { kind: "every" })).toBe(false)
    expect(needsOwnDialog(rule({ own: null, nodeOverride: true }), { kind: "every" })).toBe(false)
    expect(needsOwnDialog(rule({ own: { node: "orion" } }), { kind: "node" })).toBe(false)
  })
})

describe("scopeChoices with a keyed own limit", () => {
  it("always offers the item and rewords both hints", () => {
    const c = scopeChoices(rule({ own: { node: "orion", key: "fs_usage/root" } }), "orion", "fs_usage/root")
    expect(c.map((x) => x.label)).toEqual(["Every node", "Only orion", "Only fs_usage/root on orion"])
    expect(c[1].hint).toBe("fs_usage/root keeps its own limit; sets orion's limit for its other items.")
    expect(c[2].hint).toBe("Changes fs_usage/root's own limit on orion.")
  })
})

describe("parseDur", () => {
  it("reads unit words, singular and plural", () => {
    expect(parseDur("10 minutes")).toBe("10m")
    expect(parseDur("10 minute")).toBe("10m")
    expect(parseDur("10 min")).toBe("10m")
    expect(parseDur("5 mins")).toBe("5m")
    expect(parseDur("2 hours")).toBe("2h")
    expect(parseDur("1 hour")).toBe("1h")
    expect(parseDur("3 hrs")).toBe("3h")
    expect(parseDur("30 seconds")).toBe("30s")
    expect(parseDur("30 secs")).toBe("30s")
    expect(parseDur("500 milliseconds")).toBe("500ms")
    expect(parseDur("1h 30m")).toBe("1h30m")
    expect(parseDur("10m")).toBe("10m")
  })
  it("rejects what is not a duration", () => {
    expect(parseDur("")).toBeNull()
    expect(parseDur("ten")).toBeNull()
    expect(parseDur("10")).toBeNull()
  })
})

describe("savedText", () => {
  const orig: Limits = { raise: "[VALUE] > 90", raiseFor: "10m", clear: "[VALUE] < 80", clearFor: "10m" }
  const put = [{ method: "PUT" as const, url: "/x" }]
  const patch = [{ method: "PATCH" as const, url: "/x" }]
  it("every node with an own limit kept", () => {
    const d = { ...orig, raise: "[VALUE] > 95" }
    expect(savedText(patch, d, orig, "%", { kind: "every" }, "ORION")).toBe("Saved: rule raise > 95 %; ORION keeps its own limit")
  })
  it("names a keyed own limit as given", () => {
    const d = { ...orig, raise: "[VALUE] > 95" }
    expect(savedText(patch, d, orig, "%", { kind: "every" }, "fs on ORION")).toContain("fs on ORION keeps its own limit")
  })
  it("node DELETE has no keeps clause", () => {
    expect(savedText([{ method: "DELETE", url: "/x" }], orig, orig, "%", { kind: "node" }, "ORION")).toBe("Saved: own limit removed")
  })
  it("node PUT has no keeps clause", () => {
    expect(savedText(put, orig, orig, "%", { kind: "node" }, "ORION")).toBe("Saved: node limit")
  })
  it("item PUT", () => {
    expect(savedText(put, orig, orig, "%", { kind: "item", key: "root" }, "root on ORION")).toBe("Saved: item limit")
  })
  it("every with a clear-only change", () => {
    const d = { ...orig, clear: "[VALUE] < 70" }
    expect(savedText(patch, d, orig, "%", { kind: "every" }, null)).toBe("Saved: rule clear < 70 %")
  })
  it("every with a durations-only change", () => {
    const d = { ...orig, raiseFor: "5m", clearFor: "" }
    expect(savedText(patch, d, orig, "%", { kind: "every" }, null)).toBe("Saved: rule raise for 5 min, clear for none")
  })
})
