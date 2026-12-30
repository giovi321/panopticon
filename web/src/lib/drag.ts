// What a dragged outline row carries, and which folders take it.

import type { Folder } from "@/lib/folders"
import { moveTargets } from "@/lib/outline"

export const DRAG_TYPE = "application/x-panopticon-outline"
export type DragPayload = { kind: "items"; refs: string[] } | { kind: "folder"; id: number }

export function encodeDrag(p: DragPayload): string {
  return JSON.stringify(p)
}

export function decodeDrag(s: string): DragPayload | null {
  let p: { kind?: unknown; refs?: unknown; id?: unknown } | null
  try {
    p = JSON.parse(s)
  } catch {
    return null
  }
  if (p?.kind === "items" && Array.isArray(p.refs) && p.refs.length > 0 && p.refs.every((r) => typeof r === "string"))
    return { kind: "items", refs: p.refs }
  if (p?.kind === "folder" && Number.isInteger(p.id)) return { kind: "folder", id: p.id as number }
  return null
}

// canDrop: items go anywhere; a folder not into itself or past the depth limit.
// A null target is the top level for a folder, no folder for items.
export function canDrop(p: DragPayload, target: number | null, folders: Folder[]): boolean {
  if (p.kind === "items" || target === null) return true
  return moveTargets(folders, p.id).get(target) === null
}

// dragEnabled: a writer, on the Folder tree, with a mouse.
export function dragEnabled(canWrite: boolean, tree: string, media: (q: string) => boolean): boolean {
  return canWrite && tree === "folder" && media("(hover: hover) and (pointer: fine)")
}
