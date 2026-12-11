// Search, grouping and recent picks behind the node and item picker. Pure: no DOM.

export type Mark = "warning" | "critical"
export type PickNode = { id: string; name: string; kind: string; parent?: string; availability?: string; itemCount: number }
export type PickItem = {
  node: string
  key: string
  name: string
  unit?: string
  kind: "number" | "bool" | "text"
  value: string
  num?: number
  mark?: Mark
}
export type PickCatalog = { nodes: PickNode[]; items: PickItem[] }
export type PickMode = "item" | "key" | "node"
export type Chip = "all" | "numbers" | "this"
export type PickValue = { node: string; key?: string }
export type Range = [number, number]
export type ItemRow = { type: "item"; item: PickItem; nodeName: string; nodeCount?: number; marks: { name: Range[]; meta: Range[] } }
export type NodeRow = { type: "node"; node: PickNode; parentName?: string; marks: { name: Range[]; meta: Range[] } }
export type TextRow = { type: "pattern" | "free"; text: string }
export type Row = ItemRow | NodeRow | TextRow
export type Results = { text: TextRow | null; items: ItemRow[]; nodes: NodeRow[]; shown: number; total: number }
export type Query = {
  q: string
  mode: PickMode
  chip: Chip
  thisNode?: string
  recent: PickValue[]
  lastNode?: string
  only?: string[]
  numbersOnly?: boolean
  patterns?: boolean
  freeText?: boolean
  limit?: number
}

export const SHOWN_LIMIT = 100
export const RECENT_MAX = 8
export const RECENT_KEY = "panopticon-picker-recent"

export function words(q: string): string[] {
  return q
    .toLowerCase()
    .split(/\s+/)
    .filter((w) => w !== "")
}

export function findRanges(text: string, ws: string[]): Range[] {
  const lower = text.toLowerCase()
  const found: Range[] = []
  for (const w of ws) {
    if (w === "") continue
    let from = 0
    for (;;) {
      const at = lower.indexOf(w, from)
      if (at < 0) break
      found.push([at, at + w.length])
      from = at + 1
    }
  }
  found.sort((a, b) => a[0] - b[0] || a[1] - b[1])
  const merged: Range[] = []
  for (const r of found) {
    const last = merged[merged.length - 1]
    if (last && r[0] <= last[1]) last[1] = Math.max(last[1], r[1])
    else merged.push([r[0], r[1]])
  }
  return merged
}

function matches(fields: string[], ws: string[]): boolean {
  if (ws.length === 0) return true
  const hay = fields.join("\n").toLowerCase()
  return ws.every((w) => hay.includes(w))
}

function cmp(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0
}

function nodeMeta(n: PickNode, parentName?: string): string {
  const on = parentName ? `${n.kind} on ${parentName}` : n.kind
  return `${on} · ${n.itemCount} ${n.itemCount === 1 ? "item" : "items"}`
}

export function results(c: PickCatalog, query: Query): Results {
  const limit = query.limit ?? SHOWN_LIMIT
  const ws = words(query.q)
  const nodeById = new Map(c.nodes.map((n) => [n.id, n]))
  const nodeName = (id: string) => nodeById.get(id)?.name ?? id
  const onlySet = query.only ? new Set(query.only) : null
  const numbers = query.numbersOnly || query.chip === "numbers"
  const thisNode = query.chip === "this" ? query.thisNode : undefined

  const wantItems = query.mode !== "node"
  const wantNodes = query.mode !== "key"

  const itemPool = wantItems
    ? c.items.filter(
        (i) =>
          (!onlySet || onlySet.has(i.node)) &&
          (!numbers || i.kind === "number") &&
          (thisNode === undefined || i.node === thisNode),
      )
    : []
  const nodePool = wantNodes
    ? c.nodes.filter((n) => (!onlySet || onlySet.has(n.id)) && (thisNode === undefined || n.id === thisNode))
    : []
  // Key mode without the This node chip names an item, not a place: one row
  // per key, with the number of nodes that report it.
  const byKey = query.mode === "key" && thisNode === undefined
  const keyNodes = new Map<string, Set<string>>()
  if (byKey) for (const i of itemPool) keyNodes.set(i.key, (keyNodes.get(i.key) ?? new Set<string>()).add(i.node))
  const total = (byKey ? keyNodes.size : itemPool.length) + nodePool.length

  let items = itemPool.filter((i) => matches(byKey ? [i.name, i.key] : [i.name, i.key, i.node, nodeName(i.node)], ws))
  const nodes = nodePool
    .filter((n) => matches([n.name, n.id, n.kind], ws))
    .sort((a, b) => cmp(a.name, b.name) || cmp(a.id, b.id))

  const byName = (a: PickItem, b: PickItem) =>
    (byKey ? 0 : cmp(nodeName(a.node), nodeName(b.node))) || cmp(a.name, b.name) || cmp(a.key, b.key) || cmp(a.node, b.node)
  items.sort(byName)

  if (ws.length === 0) {
    const rank = new Map<PickItem, number>()
    items.forEach((i) => {
      const r = query.recent.findIndex((v) => (v.node === "" || v.node === i.node) && v.key === i.key)
      if (r >= 0) rank.set(i, r)
      else if (!byKey && query.lastNode !== undefined && i.node === query.lastNode) rank.set(i, 1000)
      else rank.set(i, 2000)
    })
    // Array.prototype.sort is stable, so the name order holds inside a rank.
    items = items.slice().sort((a, b) => rank.get(a)! - rank.get(b)!)
  }

  if (byKey) {
    const seen = new Set<string>()
    items = items.filter((i) => (seen.has(i.key) ? false : (seen.add(i.key), true)))
  }

  const shownItems = items.slice(0, limit)
  const shownNodes = nodes.slice(0, Math.max(0, limit - shownItems.length))

  const itemRows: ItemRow[] = shownItems.map((item) => {
    const nn = nodeName(item.node)
    return {
      type: "item",
      item,
      nodeName: nn,
      ...(byKey ? { nodeCount: keyNodes.get(item.key)?.size ?? 1 } : {}),
      marks: { name: findRanges(item.name, ws), meta: findRanges(byKey ? item.key : `${nn} · ${item.key}`, ws) },
    }
  })
  const nodeRows: NodeRow[] = shownNodes.map((node) => {
    const parentName = node.parent ? nodeName(node.parent) : undefined
    return {
      type: "node",
      node,
      parentName,
      marks: { name: findRanges(node.name, ws), meta: findRanges(nodeMeta(node, parentName), ws) },
    }
  })

  let text: TextRow | null = null
  const trimmed = query.q.trim()
  if (trimmed !== "" && (query.patterns || query.freeText)) {
    const exact =
      (wantNodes && c.nodes.some((n) => n.id === trimmed)) || (wantItems && c.items.some((i) => i.key === trimmed))
    if (trimmed.includes("*") || !exact) {
      if (query.patterns) text = { type: "pattern", text: trimmed }
      else text = { type: "free", text: trimmed }
    }
  }

  return { text, items: itemRows, nodes: nodeRows, shown: itemRows.length + nodeRows.length, total }
}

export function flatRows(r: Results): Row[] {
  return [...(r.text ? [r.text] : []), ...r.items, ...r.nodes]
}

export function moveActive(i: number, delta: number, count: number): number {
  if (count <= 0) return -1
  return Math.min(count - 1, Math.max(0, i + delta))
}

export function pushRecent(list: PickValue[], v: PickValue): PickValue[] {
  const rest = list.filter((x) => !(x.node === v.node && x.key === v.key))
  return [v, ...rest].slice(0, RECENT_MAX)
}

export function loadRecent(): PickValue[] {
  try {
    const raw = localStorage.getItem(RECENT_KEY)
    if (!raw) return []
    const parsed: unknown = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    const out: PickValue[] = []
    for (const e of parsed) {
      if (!e || typeof e !== "object") return []
      const { node, key } = e as { node?: unknown; key?: unknown }
      if (typeof node !== "string" || (key !== undefined && typeof key !== "string")) return []
      out.push(key === undefined ? { node } : { node, key })
    }
    return out.slice(0, RECENT_MAX)
  } catch {
    return []
  }
}

export function saveRecent(list: PickValue[]): void {
  try {
    localStorage.setItem(RECENT_KEY, JSON.stringify(list.slice(0, RECENT_MAX)))
  } catch {
    // storage unavailable: the picker works without recent picks
  }
}

export function itemIcon(key: string): "cpu" | "memory" | "disk" | "temp" | "package" | "activity" {
  if (key.startsWith("cpu_")) return "cpu"
  if (key.startsWith("memory_")) return "memory"
  if (key.startsWith("fs_") || key.startsWith("disk_") || key.startsWith("disk-") || key.startsWith("zfs_")) return "disk"
  if (key.includes("temp")) return "temp"
  if (key.startsWith("apt_")) return "package"
  return "activity"
}

export function markOf(
  open: { node?: string; itemKey?: string; severity: "critical" | "warning"; state?: string }[],
  node: string,
  key: string,
): Mark | undefined {
  let worst: Mark | undefined
  for (const o of open) {
    if (o.node !== node || o.itemKey !== key) continue
    if (o.state !== undefined && o.state !== "open") continue
    if (o.severity === "critical") return "critical"
    worst = "warning"
  }
  return worst
}

export function describeValue(
  c: PickCatalog,
  v: PickValue,
  mode: PickMode,
): { name: string; meta: string; value: string; mark?: Mark; missing: boolean; pattern?: boolean } {
  const isGlob = (t: string) => /[*?[]/.test(t)
  const pat = (t: string) => ({ name: t, meta: "Pattern", value: "", missing: false, pattern: true })
  const missing = (name: string, meta: string) => ({ name, meta, value: "not reporting", missing: true })
  const nodeName = (id: string) => c.nodes.find((n) => n.id === id)?.name ?? id

  if ((mode === "node" || v.key === undefined) && isGlob(v.node)) return pat(v.node)
  if (mode === "key" && v.key !== undefined && isGlob(v.key)) return pat(v.key)
  if (mode === "node" || v.key === undefined) {
    const n = c.nodes.find((x) => x.id === v.node)
    if (!n) return missing(v.node, v.node)
    const parent = n.parent ? nodeName(n.parent) : undefined
    return { name: n.name, meta: nodeMeta(n, parent), value: n.availability ?? `${n.itemCount} ${n.itemCount === 1 ? "item" : "items"}`, missing: false }
  }
  if (mode === "key" && !v.node) {
    const any = c.items.find((i) => i.key === v.key)
    if (!any) return { name: v.key, meta: v.key, value: "not reporting", missing: true }
    return { name: any.name, meta: v.key, value: "", missing: false }
  }
  const item =
    mode === "key"
      ? c.items.find((i) => i.key === v.key)
      : c.items.find((i) => i.node === v.node && i.key === v.key)
  if (!item) return missing(v.key, v.node)
  const value = item.unit ? `${item.value}${item.unit === "%" ? "" : " "}${item.unit}` : item.value
  return {
    name: item.name,
    meta: `${nodeName(item.node)} · ${item.key}`,
    value,
    mark: item.mark,
    missing: false,
  }
}
