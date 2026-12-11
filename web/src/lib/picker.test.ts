import { describe, expect, it } from "vitest"
import {
  RECENT_MAX,
  describeValue,
  findRanges,
  flatRows,
  itemIcon,
  loadRecent,
  markOf,
  moveActive,
  pushRecent,
  results,
  saveRecent,
  words,
  type PickCatalog,
  type PickItem,
} from "./picker"

const it_ = (node: string, key: string, name: string, extra: Partial<PickItem> = {}): PickItem => ({
  node,
  key,
  name,
  kind: "number",
  value: "0",
  ...extra,
})

const cat: PickCatalog = {
  nodes: [
    { id: "gull-b", name: "gull-b", kind: "host", itemCount: 2 },
    { id: "gull-a", name: "gull-a", kind: "vm", parent: "hub", itemCount: 2 },
    { id: "hub", name: "hub", kind: "host", itemCount: 0 },
    { id: "orion", name: "orion", kind: "host", itemCount: 2 },
  ],
  items: [
    it_("gull-b", "apt_security_updates", "APT security updates"),
    it_("gull-b", "apt_updates", "APT updates"),
    it_("gull-a", "apt_security_updates", "APT security updates"),
    it_("gull-a", "apt_updates", "APT updates"),
    it_("orion", "memory_used", "Memory used", { num: 91, unit: "%", value: "91" }),
    it_("orion", "os_release", "OS release", { kind: "text", value: "debian" }),
  ],
}

const base = { mode: "item" as const, chip: "all" as const, recent: [] }
const label = (r: ReturnType<typeof results>) => r.items.map((i) => `${i.item.node}/${i.item.key}`)

describe("words and ranges", () => {
  it("splits on whitespace and lower-cases", () => {
    expect(words("  GULL  apt ")).toEqual(["gull", "apt"])
  })
  it("finds merged ranges", () => {
    expect(findRanges("APT security updates", ["apt", "upd"])).toEqual([
      [0, 3],
      [13, 16],
    ])
  })
  it("merges overlapping ranges", () => {
    expect(findRanges("abcd", ["abc", "bcd"])).toEqual([[0, 4]])
  })
})

describe("results", () => {
  it("matches every word, in node name then item name order", () => {
    const r = results(cat, { ...base, q: "gull apt" })
    expect(label(r)).toEqual([
      "gull-a/apt_security_updates",
      "gull-a/apt_updates",
      "gull-b/apt_security_updates",
      "gull-b/apt_updates",
    ])
    expect(r.nodes).toEqual([])
  })
  it("ignores word order", () => {
    expect(label(results(cat, { ...base, q: "apt gull" }))).toEqual(label(results(cat, { ...base, q: "gull apt" })))
    expect(results(cat, { ...base, q: "apt gull" }).items).toHaveLength(4)
  })
  it("lists nodes only in node mode", () => {
    const r = results(cat, { ...base, q: "gull", mode: "node" })
    expect(r.nodes.map((n) => n.node.id)).toEqual(["gull-a", "gull-b"])
    expect(r.items).toEqual([])
  })
  it("returns nothing for a word that matches nothing", () => {
    const r = results(cat, { ...base, q: "gull zzz" })
    expect(r.items).toEqual([])
    expect(r.nodes).toEqual([])
    expect(r.text).toBeNull()
  })
  it("applies the numbers and this-node chips", () => {
    const n = results(cat, { ...base, q: "", chip: "numbers" })
    expect(n.items.some((i) => i.item.key === "os_release")).toBe(false)
    const t = results(cat, { ...base, q: "", chip: "this", thisNode: "orion" })
    expect(t.items.every((i) => i.item.node === "orion")).toBe(true)
    expect(t.nodes.map((x) => x.node.id)).toEqual(["orion"])
  })
  it("orders an empty query by recent, last node, then the rest", () => {
    const r = results(cat, {
      ...base,
      q: "",
      recent: [{ node: "orion", key: "memory_used" }],
      lastNode: "gull-b",
    })
    expect(label(r).slice(0, 3)).toEqual(["orion/memory_used", "gull-b/apt_security_updates", "gull-b/apt_updates"])
  })
  it("key mode ranks a nodeless recent pick first", () => {
    const r = results(cat, { ...base, q: "", mode: "key", recent: [{ node: "", key: "os_release" }] })
    expect(label(r)[0]).toBe("orion/os_release")
    const r2 = results(cat, { ...base, q: "", mode: "key", recent: [{ node: "", key: "apt_updates" }] })
    expect(label(r2)[0]).toBe("gull-a/apt_updates")
    expect(r2.items.filter((i) => i.item.key === "apt_updates")).toHaveLength(1)
  })
  it("key mode gives one row per key with the node count", () => {
    const r = results(cat, { ...base, q: "", mode: "key" })
    const apt = r.items.filter((i) => i.item.key === "apt_security_updates")
    expect(apt).toHaveLength(1)
    expect(apt[0].nodeCount).toBe(2)
    expect(r.items).toHaveLength(4)
    expect(r.total).toBe(4)
    expect(r.items.find((i) => i.item.key === "memory_used")?.nodeCount).toBe(1)
  })
  it("key mode sorts by item name, not by node, and ignores the last node", () => {
    const r = results(cat, { ...base, q: "", mode: "key", lastNode: "orion" })
    expect(r.items.map((i) => i.item.key)).toEqual(["apt_security_updates", "apt_updates", "memory_used", "os_release"])
  })
  it("key mode with the This node chip keeps one row per item of that node", () => {
    const r = results(cat, { ...base, q: "", mode: "key", chip: "this", thisNode: "gull-b" })
    expect(label(r)).toEqual(["gull-b/apt_security_updates", "gull-b/apt_updates"])
    expect(r.items[0].nodeCount).toBeUndefined()
  })
  it("key mode lists items only", () => {
    const r = results(cat, { ...base, q: "memory", mode: "key" })
    expect(r.nodes).toEqual([])
    expect(r.items).toHaveLength(1)
  })
  it("only restricts nodes and items", () => {
    const r = results(cat, { ...base, q: "", only: ["orion"] })
    expect(r.nodes.map((n) => n.node.id)).toEqual(["orion"])
    expect(r.items.every((i) => i.item.node === "orion")).toBe(true)
  })
  it("builds marks on the name and meta", () => {
    const r = results(cat, { ...base, q: "apt" })
    expect(r.items[0].marks.name).toEqual([[0, 3]])
    expect(r.items[0].nodeName).toBe("gull-a")
  })
  it("counts shown and total, honouring the limit", () => {
    const r = results(cat, { ...base, q: "", limit: 3 })
    expect(r.shown).toBe(3)
    expect(r.total).toBe(10)
    expect(flatRows(r)).toHaveLength(3)
  })
  it("builds pattern and free text rows", () => {
    expect(results(cat, { ...base, q: "or*", mode: "node", patterns: true }).text).toEqual({
      type: "pattern",
      text: "or*",
    })
    expect(results(cat, { ...base, q: "orion", mode: "node", patterns: true }).text).toBeNull()
    expect(results(cat, { ...base, q: "new-node", mode: "node", freeText: true }).text).toEqual({
      type: "free",
      text: "new-node",
    })
    expect(results(cat, { ...base, q: "", patterns: true, freeText: true }).text).toBeNull()
  })
  it("puts the text row first in keyboard order", () => {
    const r = results(cat, { ...base, q: "hu*", patterns: true })
    expect(flatRows(r)[0]).toEqual({ type: "pattern", text: "hu*" })
  })
})

describe("moveActive", () => {
  it("clamps", () => {
    expect(moveActive(0, -1, 5)).toBe(0)
    expect(moveActive(4, 1, 5)).toBe(4)
    expect(moveActive(2, 1, 0)).toBe(-1)
    expect(moveActive(1, 1, 5)).toBe(2)
  })
})

describe("recent", () => {
  it("keeps 8, newest first, no duplicates", () => {
    let l: { node: string; key?: string }[] = []
    for (let i = 0; i < 9; i++) l = pushRecent(l, { node: `n${i}` })
    expect(l).toHaveLength(RECENT_MAX)
    expect(l[0].node).toBe("n8")
    l = pushRecent(l, { node: "n3" })
    expect(l[0].node).toBe("n3")
    expect(l.filter((v) => v.node === "n3")).toHaveLength(1)
    expect(l).toHaveLength(RECENT_MAX)
  })
  it("survives missing storage", () => {
    expect(loadRecent()).toEqual([])
    expect(() => saveRecent([{ node: "a" }])).not.toThrow()
  })
  it("round trips and rejects junk", () => {
    const store: Record<string, string> = {}
    ;(globalThis as { localStorage?: unknown }).localStorage = {
      getItem: (k: string) => store[k] ?? null,
      setItem: (k: string, v: string) => void (store[k] = v),
    }
    try {
      saveRecent([{ node: "a", key: "b" }])
      expect(loadRecent()).toEqual([{ node: "a", key: "b" }])
      store["panopticon-picker-recent"] = JSON.stringify([{ node: 1 }])
      expect(loadRecent()).toEqual([])
      store["panopticon-picker-recent"] = "{not json"
      expect(loadRecent()).toEqual([])
    } finally {
      delete (globalThis as { localStorage?: unknown }).localStorage
    }
  })
})

describe("markOf", () => {
  it("uses open entries, worst wins", () => {
    const open = [
      { node: "orion", itemKey: "memory_used", severity: "warning" as const, state: "open" },
      { node: "orion", itemKey: "memory_used", severity: "critical" as const, state: "resolved" },
    ]
    expect(markOf(open, "orion", "memory_used")).toBe("warning")
    expect(markOf([...open, { node: "orion", itemKey: "memory_used", severity: "critical" }], "orion", "memory_used")).toBe(
      "critical",
    )
    expect(markOf([], "orion", "memory_used")).toBeUndefined()
  })
})

describe("itemIcon", () => {
  it("maps keys", () => {
    expect(itemIcon("fs_usage/srv")).toBe("disk")
    expect(itemIcon("cpu_temp")).toBe("cpu")
    expect(itemIcon("ha/sensor.room_temp")).toBe("temp")
    expect(itemIcon("uptime")).toBe("activity")
    expect(itemIcon("memory_used")).toBe("memory")
    expect(itemIcon("apt_updates")).toBe("package")
    expect(itemIcon("zfs_pool")).toBe("disk")
  })
})

describe("describeValue", () => {
  it("flags a missing value", () => {
    expect(describeValue(cat, { node: "gone", key: "cpu_usage" }, "item")).toEqual({
      name: "cpu_usage",
      meta: "gone",
      value: "not reporting",
      missing: true,
    })
  })
  it("describes a present item and node", () => {
    const d = describeValue(cat, { node: "orion", key: "memory_used" }, "item")
    expect(d.missing).toBe(false)
    expect(d.name).toBe("Memory used")
    expect(d.meta).toBe("orion · memory_used")
    expect(d.value).toBe("91%")
    const n = describeValue(cat, { node: "gull-a" }, "node")
    expect(n.missing).toBe(false)
    expect(n.meta).toBe("vm on hub · 2 items")
    expect(describeValue(cat, { node: "gone" }, "node").missing).toBe(true)
  })
  it("treats a glob as a pattern", () => {
    expect(describeValue(cat, { node: "*" }, "node")).toEqual({ name: "*", meta: "Pattern", value: "", missing: false, pattern: true })
    const k = describeValue(cat, { node: "", key: "fs_usage/*" }, "key")
    expect(k).toEqual({ name: "fs_usage/*", meta: "Pattern", value: "", missing: false, pattern: true })
    expect(k.mark).toBeUndefined()
  })
  it("describes a key without a node", () => {
    const k = describeValue(cat, { node: "", key: "memory_used" }, "key")
    expect(k).toEqual({ name: "Memory used", meta: "memory_used", value: "", missing: false })
    expect(describeValue(cat, { node: "", key: "nope" }, "key").missing).toBe(true)
  })
})
