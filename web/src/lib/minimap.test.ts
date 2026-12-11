import { describe, expect, it } from "vitest"
import type { MapData, MapLink, MapNode } from "@/lib/map"
import { below, bestCols, bounds, crop, depths, gridLayout, linkPath, nodeHref } from "@/lib/minimap"

const node = (id: string): MapNode => ({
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
})
let n = 0
const link = (from: string, to: string, type: MapLink["type"] = "runs_on"): MapLink => ({ id: ++n, from, to, type, failurePasses: true, note: "", origin: "manual" })

// ups powers srv; vm1 and vm2 run on srv; app runs on vm1; probe watches
// srv (not followed); other is alone.
const data: MapData = {
  nodes: ["ups", "srv", "vm1", "vm2", "app", "probe", "other"].map(node),
  links: [link("srv", "ups", "powered_by"), link("vm1", "srv"), link("vm2", "srv"), link("app", "vm1"), link("probe", "srv", "watches")],
}

describe("mini map crop", () => {
  it("keeps a node and what depends on it", () => {
    expect([...below("srv", data)].sort()).toEqual(["app", "srv", "vm1", "vm2"])
    expect([...below("ups", data)].sort()).toEqual(["app", "srv", "ups", "vm1", "vm2"])
  })
  it("keeps the links inside the crop only", () => {
    const c = crop(data, "vm1")
    expect(c.nodes.map((x) => x.id)).toEqual(["vm1", "app"])
    expect(c.links.map((l) => [l.from, l.to])).toEqual([["app", "vm1"]])
  })
  it("shows the whole map without a root or for a root that is gone", () => {
    expect(crop(data, "")).toBe(data)
    expect(crop(data, "gone")).toBe(data)
  })
  it("ends on a cycle", () => {
    const cyc: MapData = { nodes: [node("a"), node("b")], links: [link("a", "b"), link("b", "a")] }
    expect([...below("a", cyc)].sort()).toEqual(["a", "b"])
  })
})

describe("mini map drawing", () => {
  it("boxes the signs with a margin", () => {
    expect(bounds([{ x: 0, y: 0, w: 10, h: 10 }, { x: 20, y: 30, w: 10, h: 10 }], 5)).toEqual({ x: -5, y: -5, w: 40, h: 50 })
    expect(bounds([])).toEqual({ x: 0, y: 0, w: 1, h: 1 })
  })
  it("curves a link from the parent's bottom to the child's top", () => {
    expect(linkPath({ x: 0, y: 0, w: 100, h: 20 }, { x: 0, y: 60, w: 40, h: 20 })).toBe("M50.0 20.0 C50.0 40.0 20.0 40.0 20.0 60.0")
  })
  it("opens the full map at the node with the highlight", () => {
    expect(nodeHref("alpha/node", "issues")).toBe("#/map/node/alpha%2Fnode?hl=issues")
    expect(nodeHref("a", "")).toBe("#/map/node/a")
  })
})

describe("mini map layout", () => {
  const g = {
    nodes: ["srv", "vm1", "vm2", "vm3", "app"].map((id) => ({ id, name: id })),
    links: [
      { from: "vm1", to: "srv" },
      { from: "vm2", to: "srv" },
      { from: "vm3", to: "srv" },
      { from: "app", to: "vm2" },
    ],
  }
  it("puts parents above their dependants", () => {
    const d = depths(g)
    expect([d.get("srv"), d.get("vm1"), d.get("app")]).toEqual([0, 1, 2])
    const p = gridLayout(g, 3, 100, 20)
    expect(p.srv.y).toBeLessThan(p.vm1.y)
    expect(p.vm1.y).toBeLessThan(p.app.y)
    expect(new Set([p.vm1.y, p.vm2.y, p.vm3.y]).size).toBe(1)
  })
  it("wraps a wide layer into rows", () => {
    const p = gridLayout(g, 2, 100, 20)
    expect(p.vm1.y).toBe(p.vm2.y)
    expect(p.vm3.y).toBeGreaterThan(p.vm1.y)
    expect(p.vm3.y).toBeLessThan(p.app.y)
  })
  it("picks wide rows for a wide card and short ones for a tall card", () => {
    expect(bestCols(g, 6, 100, 20)).toBe(3)
    expect(bestCols(g, 0.3, 100, 20)).toBe(1)
  })
  it("cuts a cycle instead of looping", () => {
    const d = depths({ nodes: [{ id: "a", name: "a" }, { id: "b", name: "b" }], links: [{ from: "a", to: "b" }, { from: "b", to: "a" }] })
    expect(d.size).toBe(2)
  })
})
