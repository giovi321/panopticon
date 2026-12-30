import { describe, expect, it } from "vitest"
import { checkModel, checkTime } from "@/lib/checks-outline"
import { sortChecks, type CheckRow } from "@/lib/checks"
import { EMPTY_FILTER, buildOutline, matches, parseFilterHash } from "@/lib/outline"

const row = (node: string, id: string, over: Partial<CheckRow> = {}): CheckRow => ({
  ref: `${node}/${id}`,
  node,
  nodeName: node,
  id,
  type: "tcp",
  target: `${node}.example.org:22`,
  origin: "config",
  state: "up",
  affectsNode: false,
  beats: [],
  uptime: { "24h": { ratio: null, counted: 0 }, "30d": { ratio: null, counted: 0 }, "1y": { ratio: null, counted: 0 } },
  rule: "none",
  ...over,
})

const refs = (rows: CheckRow[]) => rows.map((r) => r.ref)

const rows = [
  row("host2", "db", { nodeName: "Heron", origin: "map" }),
  row("host1", "web", { nodeName: "Orion", type: "http", state: "down", target: "https://files.example.org/status" }),
  row("host1", "tls", { nodeName: "Orion", state: "paused" }),
  row("host3", "new", { nodeName: "Pike", state: "unknown", type: "dns" }),
]

describe("checkModel", () => {
  it("checkModel sorts as today", () => {
    expect(refs([...rows].sort(checkModel.compare))).toEqual(refs(sortChecks(rows)))
    expect(refs([...rows].sort(checkModel.compare))).toEqual(["host1/web", "host3/new", "host2/db", "host1/tls"])
  })

  it("needs attention is down or unknown, not paused", () => {
    expect(refs(rows.filter(checkModel.needsAttention))).toEqual(["host1/web", "host3/new"])
    expect(refs(rows.filter(checkModel.opensFolder))).toEqual(["host1/web", "host3/new"])
  })

  it("rolls up down, unknown, then paused, else all up", () => {
    expect(checkModel.rollup.map((r) => [r.state, r.tone, r.word(2)])).toEqual([
      ["down", "blaze", "2 down"],
      ["unknown", "ochre", "2 unknown"],
      ["paused", "ink2", "2 paused"],
    ])
    expect(checkModel.quiet).toBe("all up")
  })

  it("has the chips of the hash query, state then origin", () => {
    expect(checkModel.chips.map((c) => [c.id, c.label, c.family])).toEqual([
      ["down", "Down", "state"],
      ["unknown", "Unknown", "state"],
      ["up", "Up", "state"],
      ["paused", "Paused", "state"],
      ["map", "Map", "origin"],
      ["config", "Config", "origin"],
    ])
    const of = (query: string) => refs(rows.filter((r) => matches(checkModel, r, parseFilterHash(checkModel, `#/checks?${query}`), null)))
    expect(of("state=down,paused")).toEqual(["host1/web", "host1/tls"])
    expect(of("state=map")).toEqual(["host2/db"])
    expect(of("state=up,config")).toEqual([])
  })

  it("searches id, node, node name, target, type and the probe key", () => {
    expect(checkModel.searchText(rows[1])).toEqual(["web", "host1", "Orion", "https://files.example.org/status", "http", "probe/web"])
  })

  it("picks by node, labelled with its name, and by type", () => {
    const [node, type] = checkModel.pickers
    expect([node.key, node.label, type.key, type.label]).toEqual(["node", "Node", "type", "Type"])
    expect(node.options(rows)).toEqual([
      { value: "host2", label: "Heron" },
      { value: "host1", label: "Orion" },
      { value: "host3", label: "Pike" },
    ])
    expect(type.options(rows).map((o) => o.value)).toEqual(["dns", "http", "tcp"])
    expect(refs(rows.filter((r) => node.test(r, "host1")))).toEqual(["host1/web", "host1/tls"])
    expect(refs(rows.filter((r) => type.test(r, "dns")))).toEqual(["host3/new"])
  })

  it("keeps the #/checks?node= link working", () => {
    expect(parseFilterHash(checkModel, "#/checks?node=host1").node).toBe("host1")
  })

  it("node and type trees are one level", () => {
    expect(checkModel.groupings.map((g) => [g.id, g.label])).toEqual([
      ["folder", "Folder"],
      ["node", "Node"],
      ["type", "Type"],
    ])
    const tree = (id: string) => buildOutline(checkModel, rows, null, { ...EMPTY_FILTER, tree: id })
    const node = tree("node")
    expect(node.flat).toBeNull()
    expect(node.groups.map((g) => [g.key, g.label, g.depth, g.groups.length, refs(g.items)])).toEqual([
      ["node:host2", "Heron", 0, 0, ["host2/db"]],
      ["node:host1", "Orion", 0, 0, ["host1/web", "host1/tls"]],
      ["node:host3", "Pike", 0, 0, ["host3/new"]],
    ])
    expect(tree("type").groups.map((g) => [g.key, g.label, g.depth, g.items.length])).toEqual([
      ["type:dns", "dns", 0, 1],
      ["type:http", "http", 0, 1],
      ["type:tcp", "tcp", 0, 2],
    ])
  })
})

describe("checkTime", () => {
  const now = new Date("2026-12-30T12:00:00Z")

  it("checkTime reads since", () => {
    expect(checkTime(row("host1", "web", { since: "2026-12-30T09:00:00Z" }), now)).toBe("for 3 h")
    expect(checkTime(row("host1", "web"), now)).toBe("")
  })

  it("says 1 min for a change under a minute old, or ahead of the reader's clock", () => {
    expect(checkTime(row("host1", "web", { since: "2026-12-30T11:59:50Z" }), now)).toBe("for 1 min")
    expect(checkTime(row("host1", "web", { since: "2026-12-30T12:00:30Z" }), now)).toBe("for 1 min")
  })
})
