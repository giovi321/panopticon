import { describe, expect, it } from "vitest"
import { canDrop, decodeDrag, DRAG_TYPE, dragEnabled, encodeDrag, type DragPayload } from "@/lib/drag"
import type { Folder } from "@/lib/folders"

const folder = (id: number, parentId: number | null): Folder => ({ id, parentId, name: `orion${id}`, position: 0 })
// 1 > 2 > 3 > 4 > 5 is a chain of five levels; 6 > 7 is a second tree of two.
const folders = [folder(1, null), folder(2, 1), folder(3, 2), folder(4, 3), folder(5, 4), folder(6, null), folder(7, 6)]
const items: DragPayload = { kind: "items", refs: ["host1/web", "7"] }
const moving = (id: number): DragPayload => ({ kind: "folder", id })

describe("drag payload", () => {
  it("survives the round trip for both kinds", () => {
    expect(DRAG_TYPE).toBe("application/x-panopticon-outline")
    for (const p of [items, moving(6)]) expect(decodeDrag(encodeDrag(p))).toEqual(p)
  })
  it("is null for anything else", () => {
    for (const s of ["junk", "", "null", "7", '{"kind":"items"}', '{"kind":"items","refs":[1]}', '{"kind":"items","refs":[]}', '{"kind":"folder","id":"6"}'])
      expect(decodeDrag(s)).toBeNull()
  })
})

describe("canDrop", () => {
  it("refuses a folder on itself or inside itself", () => {
    expect(canDrop(moving(2), 2, folders)).toBe(false)
    expect(canDrop(moving(2), 4, folders)).toBe(false)
    expect(canDrop(moving(2), 6, folders)).toBe(true)
    expect(canDrop(moving(2), null, folders)).toBe(true)
  })
  it("refuses a move past depth 6", () => {
    expect(canDrop(moving(6), 4, folders)).toBe(true) // levels 5 and 6
    expect(canDrop(moving(6), 5, folders)).toBe(false) // levels 6 and 7
  })
  it("takes items on any folder or none", () => {
    for (const target of [null, ...folders.map((f) => f.id)]) expect(canDrop(items, target, folders)).toBe(true)
  })
})

describe("dragEnabled", () => {
  const fine = (q: string) => q === "(hover: hover) and (pointer: fine)"
  it("is on for a writer with a mouse on the Folder tree", () => {
    expect(dragEnabled(true, "folder", fine)).toBe(true)
  })
  it("is off for a viewer, another tree and touch", () => {
    expect(dragEnabled(false, "folder", fine)).toBe(false)
    expect(dragEnabled(true, "node", fine)).toBe(false)
    expect(dragEnabled(true, "folder", () => false)).toBe(false)
  })
})
