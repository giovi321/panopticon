// Mini map: the part of the map a dashboard card shows, and where its signs
// go. The card folds every compose stack and never edits anything; a click
// opens the full map at that node.
import { CHAIN_TYPES } from "@/lib/highlight"
import type { MapData, MapNode } from "@/lib/map"
import { classify, parseScope, scopeNodes, type MaintWindow } from "@/lib/maintenance"

// below lists root and every node that depends on it along runs on,
// powered by, network via and member of links, at any depth.
export function below(root: string, data: MapData): Set<string> {
  const down = new Map<string, string[]>()
  for (const l of data.links) {
    if (!CHAIN_TYPES.has(l.type)) continue
    const a = down.get(l.to)
    if (a) a.push(l.from)
    else down.set(l.to, [l.from])
  }
  const out = new Set<string>([root])
  const stack = [root]
  while (stack.length) {
    const id = stack.pop()!
    for (const c of down.get(id) ?? []) {
      if (out.has(c)) continue
      out.add(c)
      stack.push(c)
    }
  }
  return out
}

// crop keeps the nodes under root (all of them when root is empty or not on
// the map) and the links between kept nodes.
export function crop(data: MapData, root: string): MapData {
  if (!root || !data.nodes.some((n) => n.id === root)) return data
  const keep = below(root, data)
  return { nodes: data.nodes.filter((n) => keep.has(n.id)), links: data.links.filter((l) => keep.has(l.from) && keep.has(l.to)) }
}

export type Box = { x: number; y: number; w: number; h: number }

// bounds is the box around placed rectangles, with a margin; a unit box
// when there is nothing.
export function bounds(rects: Box[], pad = 16): Box {
  if (rects.length === 0) return { x: 0, y: 0, w: 1, h: 1 }
  const x0 = Math.min(...rects.map((r) => r.x)) - pad
  const y0 = Math.min(...rects.map((r) => r.y)) - pad
  const x1 = Math.max(...rects.map((r) => r.x + r.w)) + pad
  const y1 = Math.max(...rects.map((r) => r.y + r.h)) + pad
  return { x: x0, y: y0, w: x1 - x0, h: y1 - y0 }
}

// linkPath is the curve from the bottom of the parent sign to the top of
// the dependant, as the map draws a link.
export function linkPath(parent: Box, child: Box): string {
  const x1 = parent.x + parent.w / 2
  const y1 = parent.y + parent.h
  const x2 = child.x + child.w / 2
  const y2 = child.y
  const my = (y1 + y2) / 2
  return `M${x1.toFixed(1)} ${y1.toFixed(1)} C${x1.toFixed(1)} ${my.toFixed(1)} ${x2.toFixed(1)} ${my.toFixed(1)} ${x2.toFixed(1)} ${y2.toFixed(1)}`
}

// nodeHref opens the full map at a node, with the card's highlight.
export function nodeHref(id: string, hl: string): string {
  return `#/map/node/${encodeURIComponent(id)}${hl ? `?hl=${hl}` : ""}`
}

// maintIds lists the nodes in scope of a maintenance window active now, for
// the "In maintenance" highlight, as the map screen works it out.
export function maintIds(windows: MaintWindow[] | null, nodes: MapNode[], now = new Date()): Set<string> {
  const ids = new Set<string>()
  for (const w of Array.isArray(windows) ? windows : []) if (classify(w, now) === "active") for (const n of scopeNodes(parseScope(w.scope), nodes)) ids.add(n.id)
  return ids
}

export type GridInput = { nodes: { id: string; name: string }[]; links: { from: string; to: string }[] }

// depths gives each node its depth: 0 for a node that depends on nothing
// shown, otherwise one more than the deepest node it depends on (cycles are
// cut where they close). links go from the dependant to its parent.
export function depths(g: GridInput): Map<string, number> {
  const ids = new Set(g.nodes.map((n) => n.id))
  const up = new Map<string, string[]>()
  for (const l of g.links) {
    if (!ids.has(l.from) || !ids.has(l.to) || l.from === l.to) continue
    up.set(l.from, [...(up.get(l.from) ?? []), l.to])
  }
  const out = new Map<string, number>()
  const visiting = new Set<string>()
  const depth = (id: string): number => {
    const known = out.get(id)
    if (known !== undefined) return known
    if (visiting.has(id)) return 0
    visiting.add(id)
    let d = 0
    for (const p of up.get(id) ?? []) d = Math.max(d, depth(p) + 1)
    visiting.delete(id)
    out.set(id, d)
    return d
  }
  for (const n of g.nodes) depth(n.id)
  return out
}

// gridLayout places signs of size w x h in layers by depth, parents above
// their dependants, and wraps a layer into rows of at most cols signs, so a
// wide estate fits a card instead of shrinking to a line. Within a layer,
// signs follow their first parent's place, then their name.
export function gridLayout(g: GridInput, cols: number, w: number, h: number, gapX = 16, gapY = 36): Record<string, { x: number; y: number }> {
  const d = depths(g)
  const firstParent = new Map<string, string>()
  for (const l of g.links) if (!firstParent.has(l.from) && d.has(l.to) && l.from !== l.to) firstParent.set(l.from, l.to)
  const layers: string[][] = []
  for (const n of g.nodes) (layers[d.get(n.id) ?? 0] ??= []).push(n.id)
  const name = new Map(g.nodes.map((n) => [n.id, n.name]))
  const place = new Map<string, number>()
  const pos: Record<string, { x: number; y: number }> = {}
  const c = Math.max(1, Math.floor(cols))
  let y = 0
  for (const layer of layers) {
    if (!layer) continue
    layer.sort((a, b) => {
      const pa = place.get(firstParent.get(a) ?? "") ?? -1
      const pb = place.get(firstParent.get(b) ?? "") ?? -1
      return pa - pb || (name.get(a) ?? a).localeCompare(name.get(b) ?? b)
    })
    layer.forEach((id, i) => {
      place.set(id, i)
      const row = Math.floor(i / c)
      const inRow = Math.min(c, layer.length - row * c)
      // centre a short row under the full ones
      const offset = ((Math.min(c, layer.length) - inRow) * (w + gapX)) / 2
      pos[id] = { x: offset + (i % c) * (w + gapX), y: y + row * (h + gapY / 2) }
    })
    y += Math.ceil(layer.length / c) * (h + gapY / 2) + gapY / 2
  }
  return pos
}

// bestCols picks the row length that draws the signs largest in a box of
// the given aspect (width over height).
export function bestCols(g: GridInput, aspect: number, w: number, h: number): number {
  const widest = Math.max(1, ...[...depthCounts(g).values()])
  let best = 1
  let bestScale = 0
  for (let c = 1; c <= widest; c++) {
    const b = bounds(Object.values(gridLayout(g, c, w, h)).map((p) => ({ ...p, w, h })))
    const scale = Math.min(aspect / b.w, 1 / b.h)
    if (scale > bestScale * 1.0001) {
      best = c
      bestScale = scale
    }
  }
  return best
}

function depthCounts(g: GridInput): Map<number, number> {
  const m = new Map<number, number>()
  for (const v of depths(g).values()) m.set(v, (m.get(v) ?? 0) + 1)
  return m
}
