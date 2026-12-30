import { describe, expect, it } from "vitest"
import { folderCounts, groupKeys, openGroups, syncedHash, viewEntries } from "@/components/outline/use-outline"
import type { CheckRow } from "@/lib/checks"
import { checkModel } from "@/lib/checks-outline"
import type { FolderData } from "@/lib/folders"
import { buildOutline, EMPTY_FILTER, parseFilterHash } from "@/lib/outline"

const row = (id: string, state: CheckRow["state"] = "up"): CheckRow => ({
  ref: `host1/${id}`,
  node: "host1",
  nodeName: "host1",
  id,
  type: "http",
  target: `https://${id}.example.org/`,
  origin: "config",
  state,
  affectsNode: false,
  beats: [],
  uptime: { "24h": { ratio: null, counted: 0 }, "30d": { ratio: null, counted: 0 }, "1y": { ratio: null, counted: 0 } },
  rule: "none",
})

const data: FolderData = {
  folders: [
    { id: 1, parentId: null, name: "Infrastructure", position: 0 },
    { id: 2, parentId: 1, name: "Remote access", position: 0 },
    { id: 3, parentId: null, name: "Spare", position: 0 },
  ],
  items: { "host1/alpha": 2, "host1/bravo": 3 },
}
const rows = [row("alpha", "down"), row("bravo")]
const outline = (items = rows) => buildOutline(checkModel, items, data, EMPTY_FILTER)

describe("the address of the filters", () => {
  const down = { ...EMPTY_FILTER, chips: ["down"] }
  it("puts the query on the list and on an open item of the screen", () => {
    expect(syncedHash("checks", "#/checks", down)).toBe("#/checks?state=down")
    expect(syncedHash("checks", "#/checks/host1/alpha?q=x", down)).toBe("#/checks/host1/alpha?state=down")
    expect(syncedHash("rules", "#/rules?q=x", EMPTY_FILTER)).toBe("#/rules")
  })
  it("drops what was not understood", () => {
    const junk = "#/checks?state=bogus,down&tree=weird"
    expect(syncedHash("checks", junk, parseFilterHash(checkModel, junk))).toBe("#/checks?state=down")
  })
  it("leaves another screen and an address that already says it", () => {
    expect(syncedHash("checks", "#/rules", down)).toBeNull()
    expect(syncedHash("checks", "#/checks?state=down", down)).toBeNull()
  })
})

describe("open groups", () => {
  it("opens a problem group and keeps it open after the problem clears", () => {
    const held = new Set<string>()
    expect([...openGroups(outline(), null, false, {}, held)]).toEqual(["f1", "f2", "none"])
    const calm = outline([row("alpha"), row("bravo")])
    expect([...openGroups(calm, null, false, {}, held)]).toEqual(["f1", "f2", "none"])
    expect([...openGroups(calm, null, false, {}, new Set())]).toEqual(["none"])
  })
  it("lets a toggle win, and ignores held groups under a filter", () => {
    const held = new Set(["f3"])
    expect([...openGroups(outline(), null, false, { f1: false }, held)]).toEqual(["f2", "f3", "none"])
    const narrowed = buildOutline(checkModel, rows, data, { ...EMPTY_FILTER, q: "alpha" })
    expect([...openGroups(narrowed, null, true, { f2: false }, held)]).toEqual(["f1"])
  })
  it("lists the groups of every tree for pruning", () => {
    expect([...groupKeys(checkModel, rows, data)].sort()).toEqual(["f1", "f2", "f3", "node:host1", "none", "type:http"])
  })
})

describe("counts", () => {
  it("counts a folder with what is inside it", () => {
    expect(folderCounts(checkModel, rows, data)).toEqual({ 1: 1, 2: 1, 3: 1 })
    expect(folderCounts(checkModel, rows, null)).toEqual({})
  })
  it("lists the built-in views on the reader's tree, then the saved ones", () => {
    const views = viewEntries(checkModel, rows, data, "node", [{ name: "Sites", query: "q=bravo" }])
    expect(views.map((v) => [v.view.name, v.view.query, v.count, v.builtIn])).toEqual([
      ["Needs attention", "state=down,unknown&tree=node", 1, true],
      ["All", "tree=node", 2, true],
      ["Paused", "state=paused&tree=node", 0, true],
      ["Sites", "q=bravo", 1, false],
    ])
  })
})
