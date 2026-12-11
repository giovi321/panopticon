import { describe, expect, it } from "vitest"
import { boundElsewhere, entitiesURL, flatOptions, isNotReported, itemValue, reasonText, refsAfter, stateLabel, whereText, type Binding } from "@/lib/bindings"

const b = (ref: string): Binding => ({
  ref,
  provider: ref.split(":")[0],
  kind: "host",
  label: ref,
  state: "up",
  items: [],
  providerLabel: "Agent hosts",
  missing: false,
  stored: "node",
})

describe("bindings helpers", () => {
  it("adds and removes refs once, keeping the order", () => {
    const cur = [b("agent:a"), b("unit:a/x.service")]
    expect(refsAfter(cur, "probe:m/tcp")).toEqual(["agent:a", "unit:a/x.service", "probe:m/tcp"])
    expect(refsAfter(cur, "agent:a")).toEqual(["agent:a", "unit:a/x.service"])
    expect(refsAfter(cur, undefined, "agent:a")).toEqual(["unit:a/x.service"])
    expect(refsAfter([], undefined, "agent:a")).toEqual([])
  })

  it("builds the picker URL", () => {
    expect(entitiesURL("  nextcloud.service ")).toBe("/api/bindings/entities?limit=8&q=nextcloud.service")
    expect(entitiesURL("", 20)).toBe("/api/bindings/entities?limit=20")
  })

  it("words reasons, places and values", () => {
    expect(reasonText({ reason: "inbox", providerLabel: "Integrations" })).toMatch(/discovery inbox/)
    expect(reasonText({ reason: "id", providerLabel: "Docker" })).toBe("Its name is this node's id")
    expect(whereText({ group: "orion" }, "Host items")).toBe("Host items · orion")
    expect(whereText({}, "Probes")).toBe("Probes")
    expect(itemValue({ value: "54", unit: "%" })).toBe("54 %")
    expect(itemValue({ value: "" })).toBe("no value yet")
  })

  it("words a unit the agent never reported as not reported", () => {
    expect(isNotReported({ state: "unknown", notReported: true })).toBe(true)
    expect(isNotReported({ state: "unknown" })).toBe(false)
    expect(isNotReported({ state: "down", notReported: true })).toBe(false)
    expect(stateLabel({ state: "unknown", notReported: true })).toBe("not reported")
    expect(stateLabel({ state: "unknown" })).toBe("unknown")
    expect(stateLabel({ state: "down" })).toBe("down")
  })

  it("lists other nodes an entity is bound to and flattens groups", () => {
    expect(boundElsewhere({ boundTo: ["a", "b"] }, "a")).toEqual(["b"])
    expect(boundElsewhere({}, "a")).toEqual([])
    const e = { ref: "agent:a", provider: "agent", kind: "host", label: "a", state: "up" as const }
    expect(flatOptions([{ provider: "agent", label: "Agent hosts", entities: [e], more: 0 }, { provider: "unit", label: "Units", entities: [], more: 0 }])).toEqual([e])
  })
})
