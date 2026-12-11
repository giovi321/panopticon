import { describe, expect, it } from "vitest"
import type { MapData, MapLink, MapNode } from "@/lib/map"
import {
  DIM,
  EMPTY,
  FULL,
  HALF,
  active,
  ancestors,
  decodeHl,
  encodeHl,
  highlightFromHash,
  matches,
  presetCounts,
  shade,
  strength,
  tagLabel,
  tagsOnMap,
  withHighlight,
  withPath,
  type Highlight,
} from "@/lib/highlight"

function node(id: string, over: Partial<MapNode> = {}): MapNode {
  return {
    id,
    name: id,
    kind: "host",
    origin: "manual",
    source: "",
    doc: "",
    tags: [],
    address: "",
    x: null,
    y: null,
    state: "up",
    issues: 0,
    foldedInto: null,
    ...over,
  }
}

let linkId = 0
function link(from: string, to: string, type: MapLink["type"] = "runs_on"): MapLink {
  return { id: ++linkId, from, to, type, failurePasses: true, note: "", origin: "manual" }
}

// A small estate: a UPS powers the host, two VMs run on it, a container and
// a stack run on a VM, a service is watched by another.
const nodes: MapNode[] = [
  node("ups", { kind: "device", tags: ["power"] }),
  node("orion", { name: "ORION", tags: ["path:lan"] }),
  node("vm-a", { kind: "vm", state: "down", issues: 1, tags: ["media"] }),
  node("vm-b", { kind: "vm", state: "stale", tags: ["path:lan"] }),
  node("navidrome", { kind: "container", tags: ["media"], address: "10.0.0.9" }),
  node("arrs", { kind: "stack" as MapNode["kind"], tags: ["media"] }),
  node("watcher", { kind: "service" }),
]
const links: MapLink[] = [
  link("orion", "ups", "powered_by"),
  link("vm-a", "orion"),
  link("vm-b", "orion"),
  link("navidrome", "vm-a"),
  link("arrs", "vm-a"),
  link("navidrome", "watcher", "watches"),
]
const data: MapData = { nodes, links }
const ctx = { maint: new Set(["vm-b"]) }
const hl = (over: Partial<Highlight>): Highlight => ({ ...EMPTY, presets: [], tags: [], ...over })
const ids = (s: Set<string>) => [...s].sort()

describe("presets", () => {
  it("match by kind, state, issues and maintenance", () => {
    expect(ids(matches(hl({ presets: ["hosts"] }), nodes, ctx))).toEqual(["orion"])
    expect(ids(matches(hl({ presets: ["vms"] }), nodes, ctx))).toEqual(["vm-a", "vm-b"])
    expect(ids(matches(hl({ presets: ["containers"] }), nodes, ctx))).toEqual(["navidrome"])
    expect(ids(matches(hl({ presets: ["stacks"] }), nodes, ctx))).toEqual(["arrs"])
    expect(ids(matches(hl({ presets: ["issues"] }), nodes, ctx))).toEqual(["vm-a"])
    expect(ids(matches(hl({ presets: ["down"] }), nodes, ctx))).toEqual(["vm-a"])
    expect(ids(matches(hl({ presets: ["stale"] }), nodes, ctx))).toEqual(["vm-b"])
    expect(ids(matches(hl({ presets: ["maint"] }), nodes, ctx))).toEqual(["vm-b"])
  })

  it("unbound lights nodes nothing binds and no source reports", () => {
    const list = [
      node("isp-fibre", { kind: "network", state: "unknown", unbound: true }),
      node("nextcloud", { kind: "service", bindings: 1, unbound: false }),
      node("orion", { origin: "reported", source: "server-status" }),
      node("old"),
    ]
    expect(ids(matches(hl({ presets: ["unbound"] }), list, ctx))).toEqual(["isp-fibre"])
    expect(presetCounts(list, ctx).unbound).toBe(1)
    expect(encodeHl(hl({ presets: ["unbound", "hosts"] }))).toBe("hosts,unbound")
    expect(decodeHl("unbound,any").presets).toEqual(["unbound"])
  })

  it("count zero for containers and stacks before any are reported", () => {
    const c = presetCounts([node("a"), node("b", { kind: "vm" })], { maint: new Set() })
    expect(c.containers).toBe(0)
    expect(c.stacks).toBe(0)
    expect(c.hosts).toBe(1)
    expect(c.vms).toBe(1)
  })
})

describe("held nodes", () => {
  const until = new Date(Date.now() + 3 * 86400e3).toISOString()
  const heldNodes: MapNode[] = [
    node("orion"),
    node("held-warn", { kind: "vm", issues: 1, heldUntil: until }),
    node("held-down", { kind: "vm", state: "down", issues: 1, heldUntil: until }),
  ]
  const heldLinks = [link("held-warn", "orion"), link("held-down", "orion")]
  it("still match the issues and down presets", () => {
    expect(ids(matches(hl({ presets: ["issues"] }), heldNodes, ctx))).toEqual(["held-down", "held-warn"])
    expect(ids(matches(hl({ presets: ["down"] }), heldNodes, ctx))).toEqual(["held-down"])
  })
  it("keep their parents in the chain", () => {
    expect(ids(ancestors(new Set(["held-warn"]), heldLinks))).toEqual(["orion"])
  })
})

describe("all and any", () => {
  it("match all needs every condition", () => {
    expect(ids(matches(hl({ presets: ["vms"], tags: ["media"] }), nodes, ctx))).toEqual(["vm-a"])
    expect(ids(matches(hl({ presets: ["hosts", "vms"] }), nodes, ctx))).toEqual([])
  })
  it("match any needs one", () => {
    expect(ids(matches(hl({ presets: ["hosts", "stale"], any: true }), nodes, ctx))).toEqual(["orion", "vm-b"])
    expect(ids(matches(hl({ presets: ["stacks"], tags: ["power"], any: true }), nodes, ctx))).toEqual(["arrs", "ups"])
  })
  it("lights nothing without a condition, whatever the options", () => {
    const h = hl({ any: true, chain: true, text: "  " })
    expect(active(h)).toBe(false)
    expect(matches(h, nodes, ctx).size).toBe(0)
    const s = shade(h, data, ctx)
    expect(s.on).toBe(false)
    expect([...s.node.values()].every((v) => v === FULL)).toBe(true)
  })
})

describe("text", () => {
  it("matches id, name, kind, address and tags, ignoring case", () => {
    expect(ids(matches(hl({ text: "ORION" }), nodes, ctx))).toEqual(["orion"])
    expect(ids(matches(hl({ text: "contain" }), nodes, ctx))).toEqual(["navidrome"])
    expect(ids(matches(hl({ text: "10.0.0" }), nodes, ctx))).toEqual(["navidrome"])
    expect(ids(matches(hl({ text: "path:" }), nodes, ctx))).toEqual(["orion", "vm-b"])
  })
  it("is one condition next to presets", () => {
    expect(ids(matches(hl({ text: "vm-", presets: ["down"] }), nodes, ctx))).toEqual(["vm-a"])
    expect(ids(matches(hl({ text: "ups", presets: ["down"], any: true }), nodes, ctx))).toEqual(["ups", "vm-a"])
  })
})

describe("ancestors", () => {
  it("follows runs on, powered by and network via up to the root", () => {
    expect(ids(ancestors(new Set(["navidrome"]), links))).toEqual(["orion", "ups", "vm-a"])
  })
  it("leaves out watches and feeds, and the matches themselves", () => {
    expect(ancestors(new Set(["navidrome"]), links).has("watcher")).toBe(false)
    expect(ids(ancestors(new Set(["vm-a", "orion"]), links))).toEqual(["ups"])
  })
  it("ends on a cycle", () => {
    const loop = [link("a", "b"), link("b", "a")]
    expect(ids(ancestors(new Set(["a"]), loop))).toEqual(["b"])
  })
  it("light at half only when the switch is on", () => {
    const off = shade(hl({ presets: ["containers"] }), data, ctx)
    expect(off.node.get("ups")).toBe(DIM)
    const on = shade(hl({ presets: ["containers"], chain: true }), data, ctx)
    expect(on.node.get("navidrome")).toBe(FULL)
    expect(on.node.get("orion")).toBe(HALF)
    expect(on.node.get("ups")).toBe(HALF)
    expect(on.node.get("watcher")).toBe(DIM)
  })
})

describe("strength", () => {
  it("full for a match, a quarter for the rest", () => {
    expect(strength({ id: "a", state: "up" }, new Set(["a"]), new Set())).toBe(FULL)
    expect(strength({ id: "b", state: "up" }, new Set(["a"]), new Set())).toBe(DIM)
    expect(strength({ id: "b", state: "unknown" }, new Set(["a"]), new Set())).toBe(DIM)
  })
  it("never dims down or stale below half", () => {
    expect(strength({ id: "b", state: "down" }, new Set(["a"]), new Set())).toBe(HALF)
    expect(strength({ id: "b", state: "stale" }, new Set(["a"]), new Set())).toBe(HALF)
    expect(strength({ id: "a", state: "down" }, new Set(["a"]), new Set())).toBe(FULL)
  })
  it("dims a link with its weaker end", () => {
    const s = shade(hl({ presets: ["containers"] }), data, ctx)
    const by = (from: string, to: string) => s.link.get(links.find((l) => l.from === from && l.to === to)!.id)
    expect(by("navidrome", "vm-a")).toBe(HALF) // vm-a is down: held at half
    expect(by("orion", "ups")).toBe(DIM)
    const c = shade(hl({ presets: ["containers"], chain: true }), data, ctx)
    expect(c.link.get(links.find((l) => l.from === "orion")!.id)).toBe(HALF)
  })
})

describe("tags", () => {
  it("lists every tag once, sorted, and labels plain ones", () => {
    expect(tagsOnMap(nodes)).toEqual(["media", "path:lan", "power"])
    expect(tagLabel("media")).toBe("tag:media")
    expect(tagLabel("probe:none")).toBe("probe:none")
  })
})

describe("hash", () => {
  it("round-trips every field", () => {
    const h = hl({ presets: ["stacks", "down"], tags: ["media", "a,b&c", "probe:none"], text: "next cloud,1", any: true, chain: true })
    const back = decodeHl(encodeHl(h))
    expect(back).toEqual({ ...h, presets: ["stacks", "down"] })
    const hash = withHighlight("#/map", h)
    expect(hash.startsWith("#/map?hl=stacks,down,tag:media,")).toBe(true)
    expect(highlightFromHash(hash)).toEqual(back)
  })
  it("writes presets in a fixed order and drops an empty highlight", () => {
    expect(encodeHl(hl({ presets: ["down", "hosts"] }))).toBe("hosts,down")
    expect(withHighlight("#/map?hl=hosts", EMPTY)).toBe("#/map")
  })
  it("keeps the path and other parameters", () => {
    const h = hl({ presets: ["vms"] })
    expect(withHighlight("#/map/node/orion", h)).toBe("#/map/node/orion?hl=vms")
    expect(withHighlight("#/map?x=1&hl=down", h)).toBe("#/map?hl=vms&x=1")
    expect(withPath("#/map?hl=vms", "#/map/link/3")).toBe("#/map/link/3?hl=vms")
    expect(withPath("#/map/node/a", "#/map")).toBe("#/map")
    expect(highlightFromHash("#/map/node/orion?hl=vms").presets).toEqual(["vms"])
  })
  it("parses defensively", () => {
    expect(decodeHl(null)).toEqual(EMPTY)
    expect(decodeHl("")).toEqual(EMPTY)
    expect(highlightFromHash("#/map?hl=issues,down").presets).toEqual(["issues", "down"])
    expect(highlightFromHash("#/map?hl=problems").presets).toEqual([])
    expect(highlightFromHash("#/map")).toEqual(EMPTY)
    expect(highlightFromHash("#/map?")).toEqual(EMPTY)
    const h = decodeHl("bogus,hosts,hosts,tag:%E0%A4%A,q:%ZZ,tag:,any,CHAIN,,tag:ok")
    expect(h.presets).toEqual(["hosts"])
    expect(h.tags).toEqual(["ok"])
    expect(h.text).toBe("")
    expect(h.any).toBe(true)
    expect(h.chain).toBe(false)
    expect(decodeHl("tag:" + "x".repeat(65)).tags).toEqual([])
    expect(decodeHl("q:" + "y".repeat(500)).text.length).toBe(200)
    expect(() => decodeHl("hosts,".repeat(10000))).not.toThrow()
  })
})
