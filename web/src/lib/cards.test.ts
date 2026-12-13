import { describe, expect, it } from "vitest"
import { MAX_LINES, gaugeCount, gaugeNodes, gaugeTitle, moveGauge, newGaugeItem, readGauge, readHosts, readMinimap, readSeries, writeGauge } from "@/lib/cards"

describe("card settings defaults", () => {
  it("hosts: CPU sparklines over 24 h by default", () => {
    expect(readHosts({})).toEqual({ title: undefined, note: true, sparks: ["cpu"], sparkRange: "24h" })
    expect(readHosts({ sparks: [], note: false, sparkRange: "1h", extra: 1 }, "Fleet")).toEqual({ title: "Fleet", note: false, sparks: [], sparkRange: "1h" })
    expect(readHosts({ sparks: ["disk", "bogus", "cpu"], sparkRange: "7d" })).toEqual({ title: undefined, note: true, sparks: ["cpu", "disk"], sparkRange: "24h" })
  })
  it("gauge: nothing chosen, unknown keys ignored", () => {
    expect(readGauge({})).toEqual({ title: undefined, gauges: [] })
    const g = readGauge({ node: " orion ", gauges: [{ key: "cpu_usage", warn: 80, crit: "x", colour: "red" }, { nokey: 1 }, { key: "cpu_usage" }], future: true })
    expect(g.gauges).toEqual([{ node: "orion", key: "cpu_usage", label: "", unit: "", min: null, max: null, warn: 80, crit: null }])
  })
  it("gauge: no count cap, and a single key from an older layout", () => {
    const many = readGauge({ node: "n", gauges: ["a", "b", "c", "d", "e", "f"].map((key) => ({ key })) })
    expect(many.gauges.length).toBe(6)
    const one = readGauge({ node: "n", key: "memory_used" }).gauges
    expect(one.length).toBe(1)
    expect(one[0]).toMatchObject({ node: "n", key: "memory_used" })
  })
  it("gauge: unique by node and key, own node wins over the card's", () => {
    const g = readGauge({ node: "a", gauges: [{ key: "k" }, { node: "b", key: "k" }, { node: "a", key: "k" }] })
    expect(g.gauges.map((x) => x.node)).toEqual(["a", "b"])
  })
  it("gauge: an old card survives a read and write round trip", () => {
    const out = writeGauge(readGauge({ node: "orion", gauges: [{ key: "cpu_usage" }, { key: "memory_used" }] }))
    expect("node" in out).toBe(false)
    expect((out.gauges as { node: string }[]).map((x) => x.node)).toEqual(["orion", "orion"])
    expect("title" in out).toBe(false)
    expect(writeGauge({ title: "Mine", gauges: [] }).title).toBe("Mine")
  })
  it("gauge: title, count and order", () => {
    const on = (node: string) => newGaugeItem(node, "k")
    expect(gaugeTitle({ gauges: [] }, () => "x")).toBe("Gauges")
    expect(gaugeTitle({ gauges: [on("n1"), newGaugeItem("n1", "j")] }, () => "Node one")).toBe("Node one")
    expect(gaugeTitle({ gauges: [on("n1"), on("n2")] }, () => "Node one")).toBe("Gauges")
    expect(gaugeTitle({ title: "Mine", gauges: [on("n1")] }, () => "Node one")).toBe("Mine")
    expect(gaugeNodes({ gauges: [on("b"), on("a"), on("b")] })).toEqual(["b", "a"])
    expect(gaugeCount({ gauges: [on("n1")] }, () => "host", 0)).toBe("host, now")
    expect(gaugeCount({ gauges: [on("n1")] }, () => "", 0)).toBe("node, now")
    const three = { gauges: [on("a"), on("b"), on("c")] }
    expect(gaugeCount(three, () => "host", 0)).toBe("3 nodes, now")
    expect(gaugeCount(three, () => "host", 2)).toBe("3 nodes, now, 2 not shown")
    expect(gaugeCount({ gauges: [] }, () => "host", 0)).toBe("")
    expect(moveGauge(["a", "b", "c"] as never, 0, 2)).toEqual(["b", "c", "a"])
  })
  it("time series: an integration instance id is a source", () => {
    expect(readSeries({ source: "ha-main" }).source).toBe("ha-main")
  })
  it("time series: 24 h from automatic sources with the limit line", () => {
    expect(readSeries({})).toEqual({ title: undefined, key: "", nodes: [], ink: "", range: "24h", source: "auto", limit: true, yMin: null, yMax: null })
  })
  it("time series: six nodes at most, the ink line one of them", () => {
    const s = readSeries({ key: "cpu_usage", nodes: ["a", "b", "a", 3, "c", "d", "e", "f", "g"], ink: "zz", range: "6h", source: "own", limit: false, x: [] })
    expect(s.nodes).toEqual(["a", "b", "c", "d", "e", "f"])
    expect(s.nodes.length).toBe(MAX_LINES)
    expect(s.ink).toBe("a")
    expect(s.range).toBe("6h")
    expect(s.source).toBe("own")
    expect(s.limit).toBe(false)
    expect(readSeries({ nodes: ["a", "b"], ink: "b", range: "1y", source: "bad id!" })).toMatchObject({ ink: "b", range: "24h", source: "auto" })
  })
  it("mini map: whole estate, no highlight; the highlight is normalised", () => {
    expect(readMinimap({})).toEqual({ title: undefined, root: "", hl: "" })
    expect(readMinimap({ root: "orion", hl: "chain,issues,bogus,tag:media", z: 1 })).toEqual({ title: undefined, root: "orion", hl: "issues,tag:media,chain" })
  })
})
