import { describe, expect, it } from "vitest"
import type { Folder, FolderData } from "@/lib/folders"
import {
  EMPTY_FILTER,
  MAX_DEPTH,
  MAX_VIEWS,
  attention,
  buildOutline,
  builtInViews,
  filterActive,
  folderChanged,
  knownFilter,
  filterQuery,
  folderOptions,
  folderPath,
  heightOf,
  initialOpen,
  levelOf,
  matches,
  moveTargets,
  parseFilterHash,
  placedIn,
  pruneOpen,
  rollupOf,
  saveView,
  startFolder,
  subtree,
  toneOf,
  viewCount,
  worstTone,
  type FilterState,
  type Group,
  type Outline,
  type SavedView,
  type ScreenModel,
} from "@/lib/outline"

type Kind = "down" | "unknown" | "up" | "paused"
type Item = { ref: string; node: string; kind: Kind; map?: boolean }

const RANK: Record<Kind, number> = { down: 0, unknown: 1, up: 2, paused: 3 }
const bad = (t: Item) => t.kind === "down" || t.kind === "unknown"
const kindChip = (kind: Kind) => ({ id: kind, label: kind, family: "state", test: (t: Item) => t.kind === kind })
const picker = (key: "node" | "type" | "watches") => ({
  key,
  label: key,
  options: (items: Item[]) => [...new Set(items.map((t) => t.node))].map((n) => ({ value: n, label: n })),
  test: (t: Item, v: string) => t.node === v,
})

const model: ScreenModel<Item> = {
  screen: "checks",
  ref: (t) => t.ref,
  state: (t) => t.kind,
  rollup: [
    { state: "down", tone: "blaze", word: (n) => `${n} down` },
    { state: "unknown", tone: "ochre", word: (n) => `${n} unknown` },
    { state: "paused", tone: "ink2", word: (n) => `${n} paused` },
  ],
  quiet: "all up",
  opensFolder: bad,
  needsAttention: bad,
  searchText: (t) => [t.ref, t.node],
  chips: [kindChip("down"), kindChip("unknown"), kindChip("up"), kindChip("paused"), { id: "map", label: "Map", family: "origin", test: (t) => t.map === true }],
  pickers: [picker("node"), picker("type"), picker("watches")],
  groupings: [
    { id: "folder", label: "Folder" },
    { id: "node", label: "Node", groupOf: (t) => ({ key: t.node, label: t.node }) },
  ],
  compare: (a, b) => RANK[a.kind] - RANK[b.kind] || a.ref.localeCompare(b.ref),
}

const item = (ref: string, kind: Kind = "up", map = false): Item => ({ ref, node: ref.split("/")[0], kind, map })
const folder = (id: number, name: string, parentId: number | null = null): Folder => ({ id, parentId, name, position: 0 })
const data = (folders: Folder[], items: Record<string, number> = {}): FolderData => ({ folders, items })
const filter = (part: Partial<FilterState>): FilterState => ({ ...EMPTY_FILTER, ...part })

// Infrastructure holds Remote access (one down item) and Storage boxes (two up).
const tree = [folder(1, "Infrastructure"), folder(2, "Remote access", 1), folder(3, "Storage boxes", 1)]
const items = [item("host1/web", "down"), item("host2/disk"), item("host2/smart"), item("host3/free")]
const placed = data(tree, { "host1/web": 2, "host2/disk": 3, "host2/smart": 3 })

function all(o: Outline<Item>): Group<Item>[] {
  const walk = (g: Group<Item>): Group<Item>[] => [g, ...g.groups.flatMap(walk)]
  return o.groups.flatMap(walk)
}
const byKey = (o: Outline<Item>, key: string) => all(o).find((g) => g.key === key)
const refs = (ts: Item[]) => ts.map((t) => t.ref)
const build = (s: FilterState = EMPTY_FILTER, d: FolderData | null = placed, ts = items) => buildOutline(model, ts, d, s)

describe("strip tone", () => {
  it("is the tone of one item's state", () => {
    expect((["down", "unknown", "paused", "up"] as const).map((k) => toneOf(model, item("a/1", k)))).toEqual(["blaze", "ochre", "ink2", "ink2"])
  })

  it("is the worst tone of the rows, whatever their order", () => {
    expect(worstTone(model, [item("a/1", "unknown"), item("a/2", "down")])).toBe("blaze")
    expect(worstTone(model, [item("a/1"), item("a/2", "unknown")])).toBe("ochre")
    expect(worstTone(model, [item("a/1", "paused")])).toBe("ink2")
    expect(worstTone(model, [])).toBe("ink2")
  })
})

describe("rollup", () => {
  it("rollup names the worst state through nested folders", () => {
    const o = build()
    expect(byKey(o, "f1")?.rollup).toEqual({ word: "1 down", tone: "blaze", total: 3 })
    expect(byKey(o, "f3")?.rollup).toEqual({ word: "all up", tone: "ink2", total: 2 })
    expect(byKey(o, "f1")?.problem).toBe(true)
    expect(byKey(o, "f3")?.problem).toBe(false)
  })

  it("paused shows only when the rest is up", () => {
    expect(rollupOf(model, [item("a/1"), item("a/2", "paused")])).toEqual({ word: "1 paused", tone: "ink2", total: 2 })
    expect(rollupOf(model, [item("a/1", "unknown"), item("a/2", "paused")])).toEqual({ word: "1 unknown", tone: "ochre", total: 2 })
  })

  it("empty folder rollup has no word", () => {
    const o = build(EMPTY_FILTER, data([folder(9, "Empty")]))
    expect(byKey(o, "f9")?.rollup).toEqual({ word: "", tone: "ink2", total: 0 })
  })

  it("rollup counts everything inside, also under a filter", () => {
    const o = build(filter({ q: "disk" }))
    expect(byKey(o, "f1")?.rollup).toEqual({ word: "1 down", tone: "blaze", total: 3 })
    expect(refs(byKey(o, "f3")!.items)).toEqual(["host2/disk"])
  })
})

describe("tree", () => {
  it("Not in a folder is last", () => {
    const o = build()
    expect(o.flat).toBeNull()
    expect(o.groups.map((g) => g.key)).toEqual(["f1", "none"])
    const none = o.groups[1]
    expect(none).toMatchObject({ label: "Not in a folder", folder: null, depth: 0 })
    expect(refs(none.items)).toEqual(["host3/free"])
    expect(byKey(o, "f2")?.depth).toBe(1)
  })

  it("folders sort by name", () => {
    const o = build(EMPTY_FILTER, data([folder(1, "zebra"), folder(2, "Alpha"), folder(3, "mid")]))
    expect(o.groups.map((g) => g.label)).toEqual(["Alpha", "mid", "zebra", "Not in a folder"])
  })

  it("items sort by the model", () => {
    const o = build(EMPTY_FILTER, data(tree, { "host1/web": 3, "host2/disk": 3 }), [item("host2/disk"), item("host1/web", "down")])
    expect(refs(byKey(o, "f3")!.items)).toEqual(["host1/web", "host2/disk"])
  })

  it("outline ignores stale placements", () => {
    const o = build(EMPTY_FILTER, data(tree, { ...placed.items, "gone/check": 3 }))
    expect(all(o).flatMap((g) => refs(g.items))).not.toContain("gone/check")
    expect(byKey(o, "f3")?.rollup.total).toBe(2)
  })

  it("a placement in a missing folder leaves the item unfiled", () => {
    const o = build(EMPTY_FILTER, data(tree, { "host3/free": 99 }))
    expect(refs(byKey(o, "none")!.items)).toContain("host3/free")
  })

  it("flat when there are no folders", () => {
    for (const d of [data([]), null]) {
      const o = build(EMPTY_FILTER, d)
      expect(refs(o.flat!)).toEqual(["host1/web", "host2/disk", "host2/smart", "host3/free"])
      expect(o.groups).toEqual([])
    }
  })

  it("other trees are one level, sorted by label", () => {
    const o = build(filter({ tree: "node" }), null)
    expect(o.flat).toBeNull()
    expect(o.groups.map((g) => [g.key, g.label, g.depth, g.folder])).toEqual([
      ["node:host1", "host1", 0, null],
      ["node:host2", "host2", 0, null],
      ["node:host3", "host3", 0, null],
    ])
    expect(o.groups[0].rollup).toEqual({ word: "1 down", tone: "blaze", total: 1 })
  })
})

describe("filters", () => {
  const kinds = [item("a/down", "down", true), item("a/unknown", "unknown"), item("a/up", "up", true), item("a/paused", "paused")]
  const kept = (s: FilterState) => refs(kinds.filter((t) => matches(model, t, s, null)))

  it("chips OR inside a family and AND across", () => {
    expect(kept(filter({ chips: ["down", "unknown"] }))).toEqual(["a/down", "a/unknown"])
    expect(kept(filter({ chips: ["down", "unknown", "map"] }))).toEqual(["a/down"])
  })

  it("pickers narrow", () => {
    expect(refs(items.filter((t) => matches(model, t, filter({ node: "host2" }), null)))).toEqual(["host2/disk", "host2/smart"])
  })

  it("folder filter includes subfolders", () => {
    expect(refs(items.filter((t) => matches(model, t, filter({ folder: 1 }), placed)))).toEqual(["host1/web", "host2/disk", "host2/smart"])
  })

  it("folder none keeps unfiled items", () => {
    expect(refs(items.filter((t) => matches(model, t, filter({ folder: "none" }), placed)))).toEqual(["host3/free"])
  })

  it("search matches the folder path", () => {
    expect(matches(model, items[0], filter({ q: "remote" }), placed)).toBe(true)
    expect(matches(model, items[0], filter({ q: "INFRASTRUCTURE › remote" }), placed)).toBe(true)
    expect(matches(model, items[3], filter({ q: "remote" }), placed)).toBe(false)
  })

  it("filter by a deleted folder is dropped", () => {
    expect(matches(model, items[3], filter({ folder: 99 }), placed)).toBe(true)
    expect(build(filter({ folder: 99 })).groups.map((g) => g.key)).toEqual(["f1", "none"])
    expect(byKey(build(filter({ folder: 99 })), "f3")).toBeDefined()
  })

  it("filter hides folders without a match and opens the rest", () => {
    const o = build(filter({ q: "web" }))
    expect(all(o).map((g) => g.key)).toEqual(["f1", "f2"])
    expect(all(o).every((g) => g.matched)).toBe(true)
    expect([...initialOpen(o, { f1: false }, true)].sort()).toEqual(["f1", "f2"])
  })

  it("flat list is filtered", () => {
    expect(refs(build(filter({ q: "web" }), null).flat!)).toEqual(["host1/web"])
  })
})

describe("open state", () => {
  const o = build()

  it("initialOpen opens problem groups over a saved closed value", () => {
    expect(initialOpen(o, { f2: false, f1: false }, false).has("f2")).toBe(true)
    expect(initialOpen(o, { f2: false, f1: false }, false).has("f1")).toBe(true)
    expect(initialOpen(o, { f3: true }, false).has("f3")).toBe(true)
    expect(initialOpen(o, null, false).has("f3")).toBe(false)
    expect(initialOpen(o, null, false).has("none")).toBe(true)
    expect(initialOpen(o, { none: false }, false).has("none")).toBe(false)
  })

  it("pruneOpen drops keys of gone groups", () => {
    expect(pruneOpen({ f1: true, f9: false, none: false }, new Set(["f1", "none"]))).toEqual({ f1: true, none: false })
  })
})

describe("folders", () => {
  // A chain of MAX_DEPTH folders 1..6, and a two-level pair 7 > 8.
  const chain = Array.from({ length: MAX_DEPTH }, (_, i) => folder(i + 1, `level ${i + 1}`, i === 0 ? null : i))
  const folders = [...chain, folder(7, "pair"), folder(8, "leaf", 7)]

  it("measures paths, levels and heights", () => {
    expect(folderPath(tree, 2)).toEqual(["Infrastructure", "Remote access"])
    expect(folderPath(tree, null)).toEqual([])
    expect(folderPath(tree, 99)).toEqual([])
    expect([...subtree(tree, 1)].sort()).toEqual([1, 2, 3])
    expect(levelOf(tree, 1)).toBe(1)
    expect(levelOf(folders, 6)).toBe(6)
    expect(heightOf(tree, 2)).toBe(1)
    expect(heightOf(folders, 7)).toBe(2)
  })

  it("moveTargets refuses itself, descendants and too deep", () => {
    const t = moveTargets(folders, 7)
    expect(t.get(7)).toBe("this folder")
    expect(t.get(8)).toBe("inside this folder")
    expect(t.get(4)).toBeNull()
    expect(t.get(5)).toBe("too deep")
    expect(t.size).toBe(folders.length)
  })

  it("folderOptions lists tree order by name", () => {
    const list = [folder(3, "Storage boxes", 1), folder(4, "Zed"), folder(2, "Remote access", 1), folder(1, "Infrastructure")]
    expect(folderOptions(list)).toEqual([
      { value: 1, label: "Infrastructure", depth: 0 },
      { value: 2, label: "Remote access", depth: 1 },
      { value: 3, label: "Storage boxes", depth: 1 },
      { value: 4, label: "Zed", depth: 0 },
    ])
  })
})

describe("hash", () => {
  it("parseFilterHash drops junk", () => {
    const s = parseFilterHash(model, "#/checks?state=bogus,down&folder=abc&tree=weird&x=1")
    expect(s).toEqual(filter({ chips: ["down"] }))
  })

  it("orders chips as the model does, whatever the address says", () => {
    expect(parseFilterHash(model, "#/checks?state=map,down").chips).toEqual(["down", "map"])
  })

  it("reads the old node link and a detail hash", () => {
    expect(parseFilterHash(model, "#/checks?node=host1")).toEqual(filter({ node: "host1" }))
    expect(parseFilterHash(model, "#/checks/host1/web?state=down").chips).toEqual(["down"])
    expect(parseFilterHash(model, "#/checks")).toEqual(EMPTY_FILTER)
  })

  it("drops a picker the screen does not have", () => {
    expect(parseFilterHash({ ...model, pickers: [picker("node")] }, "#/checks?watches=disks").watches).toBeNull()
  })

  it("filterQuery round trip", () => {
    const s: FilterState = { q: "a b&c,d", chips: ["down", "map"], node: "host1", type: "http", watches: "disks", folder: 12, tree: "node" }
    const q = filterQuery(s)
    expect(parseFilterHash(model, "#/checks?" + q)).toEqual(s)
    expect([...new URLSearchParams(q).keys()]).toEqual(["q", "state", "node", "type", "watches", "folder", "tree"])
    expect(q).toContain("state=down,map")
    expect(parseFilterHash(model, "#/checks?" + filterQuery(filter({ folder: "none" }))).folder).toBe("none")
    expect(filterQuery(EMPTY_FILTER)).toBe("")
  })

  it("knownFilter drops a folder the data does not hold", () => {
    const d = data([{ id: 1, parentId: null, name: "Infrastructure", position: 0 }])
    expect(knownFilter(filter({ folder: 99 }), d).folder).toBeNull()
    expect(knownFilter(filter({ folder: 1 }), d).folder).toBe(1)
    expect(knownFilter(filter({ folder: "none" }), null).folder).toBeNull()
  })

  it("filterActive ignores the tree", () => {
    expect(filterActive(filter({ tree: "node" }))).toBe(false)
    expect(filterActive(filter({ q: "x" }))).toBe(true)
    expect(filterActive(filter({ chips: ["down"] }))).toBe(true)
    expect(filterActive(filter({ folder: "none" }))).toBe(true)
  })
})

describe("attention", () => {
  const ts = [item("host1/web", "down"), item("host2/disk", "down"), item("host2/smart"), item("host2/x", "unknown"), item("host3/p", "paused")]

  it("attention lists only items that need it, filtered", () => {
    expect(refs(attention(model, ts, placed, EMPTY_FILTER))).toEqual(["host1/web", "host2/disk", "host2/x"])
    expect(refs(attention(model, ts, placed, filter({ q: "host2", chips: ["down"] })))).toEqual(["host2/disk"])
  })
})

describe("saved views", () => {
  const full: SavedView[] = Array.from({ length: MAX_VIEWS }, (_, i) => ({ name: `view ${i}`, query: "" }))

  it("saveView appends a trimmed name", () => {
    expect(saveView([], "  Mine ", "state=down")).toEqual([{ name: "Mine", query: "state=down" }])
  })

  it("saveView replaces a same name ignoring case", () => {
    expect(saveView([{ name: "Mine", query: "" }], "MINE", "state=up")).toEqual([{ name: "MINE", query: "state=up" }])
    expect(saveView(full, "View 3", "q=x")).toHaveLength(MAX_VIEWS)
  })

  it("saveView refuses a 31st view", () => {
    expect(saveView(full, "one more", "")).toBe("You can keep 30 views; remove one first")
  })

  it("saveView refuses an empty or 41 character name", () => {
    expect(saveView([], "   ", "")).toBe("A view name is 1 to 40 characters")
    expect(saveView([], "a".repeat(41), "")).toBe("A view name is 1 to 40 characters")
    expect(saveView([], "a".repeat(40), "")).toHaveLength(1)
  })

  it("builtInViews", () => {
    expect(builtInViews("checks")).toEqual([
      { name: "Needs attention", query: "state=down,unknown" },
      { name: "All", query: "" },
      { name: "Paused", query: "state=paused" },
    ])
    expect(builtInViews("rules")).toEqual([
      { name: "Needs attention", query: "state=firing,muted,overrides" },
      { name: "All", query: "" },
      { name: "Muted", query: "state=muted" },
    ])
  })

  it("viewCount counts what the query keeps", () => {
    expect(viewCount(model, items, placed, "")).toBe(4)
    expect(viewCount(model, items, placed, "state=down,unknown")).toBe(1)
    expect(viewCount(model, items, placed, "folder=3")).toBe(2)
  })
})

describe("the folder field of an editor", () => {
  const data: FolderData = { folders: [{ id: 3, parentId: null, name: "Cellar", position: 0 }], items: { "host1/web": 3, "host2/db": 8 } }

  it("starts a new item in the folder of the filter, when it is one", () => {
    expect(startFolder({ ...EMPTY_FILTER, folder: 3 }, data)).toBe(3)
    expect(startFolder({ ...EMPTY_FILTER, folder: 8 }, data)).toBeNull()
    expect(startFolder({ ...EMPTY_FILTER, folder: "none" }, data)).toBeNull()
    expect(startFolder(EMPTY_FILTER, data)).toBeNull()
    expect(startFolder({ ...EMPTY_FILTER, folder: 3 }, null)).toBeNull()
  })
  it("reads the placement of a ref, null for none or a gone folder", () => {
    expect(placedIn(data, "host1/web")).toBe(3)
    expect(placedIn(data, "host2/db")).toBeNull()
    expect(placedIn(data, "host3/env")).toBeNull()
    expect(placedIn(null, "host1/web")).toBeNull()
  })
  it("is changed when the choice differs from the stored placement", () => {
    expect(folderChanged(3, 3)).toBe(false)
    expect(folderChanged(null, null)).toBe(false)
    expect(folderChanged(null, 3)).toBe(true)
    expect(folderChanged(3, null)).toBe(true)
  })
})
