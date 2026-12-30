// The logic the Checks and Rules screens share: filters and their hash query,
// the tree of folders or one-level groups with its rollups and open state, the
// attention list and the saved views. A screen describes its items in a
// ScreenModel; nothing here knows what a check or a rule is.

import type { Folder, FolderData, Screen } from "@/lib/folders"

export const MAX_DEPTH = 6

export type Tone = "blaze" | "ochre" | "ink2"
export type Rollup = { word: string; tone: Tone; total: number } // word "" when total is 0
export type Chip<T> = { id: string; label: string; family: string; test: (t: T) => boolean }
export type Picker<T> = {
  key: "node" | "type" | "watches"
  label: string
  options: (items: T[]) => { value: string; label: string }[]
  test: (t: T, value: string) => boolean
}
export type Grouping<T> = { id: string; label: string; groupOf?: (t: T) => { key: string; label: string } } // "folder" has no groupOf
export type ScreenModel<T> = {
  screen: Screen
  ref: (t: T) => string
  state: (t: T) => string // one rollup state per item
  rollup: { state: string; tone: Tone; word: (n: number) => string }[] // worst first, excluding the quiet state
  quiet: string // "all up" or "all quiet"
  opensFolder: (t: T) => boolean
  needsAttention: (t: T) => boolean
  searchText: (t: T) => string[]
  chips: Chip<T>[]
  pickers: Picker<T>[]
  groupings: Grouping<T>[]
  compare: (a: T, b: T) => number
}

export type FilterState = {
  q: string
  chips: string[]
  node: string | null
  type: string | null
  watches: string | null
  folder: number | "none" | null
  tree: string
}
export const EMPTY_FILTER: FilterState = { q: "", chips: [], node: null, type: null, watches: null, folder: null, tree: "folder" }

const PICKER_KEYS = ["node", "type", "watches"] as const

// parseFilterHash reads the query of a list hash or a detail hash. Unknown keys
// and values are dropped. A folder id is checked later, against the folders.
export function parseFilterHash<T>(model: ScreenModel<T>, hash: string): FilterState {
  const at = hash.indexOf("?")
  const p = new URLSearchParams(at < 0 ? "" : hash.slice(at + 1))
  const picked = (key: (typeof PICKER_KEYS)[number]) => (model.pickers.some((x) => x.key === key) ? p.get(key) || null : null)
  const folder = p.get("folder") ?? ""
  const tree = p.get("tree")
  const wanted = new Set((p.get("state") ?? "").split(","))
  return {
    q: p.get("q") ?? "",
    // In the model's order, so that the query matches a saved view.
    chips: model.chips.map((c) => c.id).filter((id) => wanted.has(id)),
    node: picked("node"),
    type: picked("type"),
    watches: picked("watches"),
    folder: folder === "none" ? "none" : /^[1-9]\d*$/.test(folder) ? Number(folder) : null,
    tree: model.groupings.find((g) => g.id === tree)?.id ?? "folder",
  }
}

export function filterQuery(s: FilterState): string {
  const p = new URLSearchParams()
  if (s.q) p.set("q", s.q)
  if (s.chips.length) p.set("state", s.chips.join(","))
  for (const key of PICKER_KEYS) {
    const v = s[key]
    if (v !== null) p.set(key, v)
  }
  if (s.folder !== null) p.set("folder", String(s.folder))
  if (s.tree !== "folder") p.set("tree", s.tree)
  // A comma needs no escape in a hash, and the chip list reads better without.
  return p.toString().replace(/%2C/g, ",")
}

// filterActive is true when anything but the tree is set.
export function filterActive(s: FilterState): boolean {
  return s.q !== "" || s.chips.length > 0 || s.node !== null || s.type !== null || s.watches !== null || s.folder !== null
}

export function folderPath(folders: Folder[], id: number | null | undefined): string[] {
  const path: string[] = []
  let f = folders.find((x) => x.id === id)
  while (f) {
    path.unshift(f.name)
    const up = f.parentId
    f = folders.find((x) => x.id === up)
  }
  return path
}

export function subtree(folders: Folder[], id: number): Set<number> {
  const ids = new Set([id])
  // A Set visits what is added while it is walked.
  for (const at of ids) for (const f of folders) if (f.parentId === at) ids.add(f.id)
  return ids
}

// levelOf counts from 1 at the top level.
export function levelOf(folders: Folder[], id: number): number {
  return folderPath(folders, id).length
}

// heightOf is 1 for a folder with no folder inside.
export function heightOf(folders: Folder[], id: number): number {
  return 1 + Math.max(0, ...folders.filter((f) => f.parentId === id).map((f) => heightOf(folders, f.id)))
}

// moveTargets gives each folder the reason it cannot take the moving one, or
// null when it can.
export function moveTargets(folders: Folder[], moving: number): Map<number, string | null> {
  const inside = subtree(folders, moving)
  const height = heightOf(folders, moving)
  const reason = (id: number) => {
    if (id === moving) return "this folder"
    if (inside.has(id)) return "inside this folder"
    return levelOf(folders, id) + height > MAX_DEPTH ? "too deep" : null
  }
  return new Map(folders.map((f) => [f.id, reason(f.id)]))
}

function children(folders: Folder[], parentId: number | null): Folder[] {
  return folders.filter((f) => f.parentId === parentId).sort((a, b) => a.name.localeCompare(b.name))
}

// folderOptions lists the folders in tree order; depth is 0 at the top level.
export function folderOptions(folders: Folder[]): { value: number; label: string; depth: number }[] {
  const walk = (parentId: number | null, depth: number): { value: number; label: string; depth: number }[] =>
    children(folders, parentId).flatMap((f) => [{ value: f.id, label: f.name, depth }, ...walk(f.id, depth + 1)])
  return walk(null, 0)
}

// The folder a ref is placed in, or null: also for a placement in a folder that is gone.
export function placedIn(data: FolderData | null, ref: string): number | null {
  const id = data?.items[ref]
  return data?.folders.some((f) => f.id === id) ? (id as number) : null
}

function folderOf<T>(model: ScreenModel<T>, t: T, data: FolderData | null): number | null {
  return placedIn(data, model.ref(t))
}

// A folder filter counts only once the folders are read and, for an id, hold it.
export function knownFilter(s: FilterState, data: FolderData | null): FilterState {
  if (s.folder === null) return s
  const there = data !== null && (s.folder === "none" || data.folders.some((f) => f.id === s.folder))
  return there ? s : { ...s, folder: null }
}

// The folder a new item starts in: the one the list is narrowed to, when it is one.
export function startFolder(s: FilterState, data: FolderData | null): number | null {
  const { folder } = knownFilter(s, data)
  return typeof folder === "number" ? folder : null
}

// An editor places its item only when the folder it shows is not the stored one.
export function folderChanged(chosen: number | null, stored: number | null): boolean {
  return chosen !== stored
}

export function matches<T>(model: ScreenModel<T>, t: T, s: FilterState, data: FolderData | null): boolean {
  // Chips of one family widen each other; every family with a chip must pass.
  const families = new Map<string, boolean>()
  for (const c of model.chips) if (s.chips.includes(c.id)) families.set(c.family, families.get(c.family) === true || c.test(t))
  if ([...families.values()].includes(false)) return false

  if (model.pickers.some((p) => s[p.key] !== null && !p.test(t, s[p.key] as string))) return false

  const at = folderOf(model, t, data)
  const wanted = knownFilter(s, data).folder
  if (wanted === "none" && at !== null) return false
  if (typeof wanted === "number" && (at === null || !subtree(data!.folders, wanted).has(at))) return false

  const q = s.q.trim().toLowerCase()
  if (q === "") return true
  const path = folderPath(data?.folders ?? [], at).join(" › ")
  return [...model.searchText(t), path].some((x) => x.toLowerCase().includes(q))
}

// A group's rollup and problem cover everything inside it, filtered out or not;
// its items and groups are only what the filters keep. matched says it keeps
// at least one item.
export type Group<T> = {
  key: string
  label: string
  folder: Folder | null
  depth: number
  groups: Group<T>[]
  items: T[]
  rollup: Rollup
  problem: boolean
  matched: boolean
}
export type Outline<T> = { flat: T[] | null; groups: Group<T>[] } // flat is set when the screen has no folders

export function rollupOf<T>(model: ScreenModel<T>, items: T[]): Rollup {
  const total = items.length
  if (total === 0) return { word: "", tone: "ink2", total }
  for (const r of model.rollup) {
    const n = items.filter((t) => model.state(t) === r.state).length
    if (n > 0) return { word: r.word(n), tone: r.tone, total }
  }
  return { word: model.quiet, tone: "ink2", total }
}

// toneOf is how bad one item is: the tone of its rollup state, ink2 for the rest.
export function toneOf<T>(model: ScreenModel<T>, t: T): Tone {
  return model.rollup.find((r) => r.state === model.state(t))?.tone ?? "ink2"
}

// worstTone is the tone the attention strip takes from its rows.
export function worstTone<T>(model: ScreenModel<T>, items: T[]): Tone {
  const tones = new Set(items.map((t) => toneOf(model, t)))
  return tones.has("blaze") ? "blaze" : tones.has("ochre") ? "ochre" : "ink2"
}

export function buildOutline<T>(model: ScreenModel<T>, items: T[], data: FolderData | null, s: FilterState): Outline<T> {
  const filtered = filterActive(knownFilter(s, data))
  const sorted = [...items].sort(model.compare)
  const shown = new Set(sorted.filter((t) => matches(model, t, s, data)))
  const grouping = model.groupings.find((g) => g.id === s.tree)
  const groupOf = grouping?.groupOf

  // Under a filter a group that keeps nothing is left out.
  const group = (head: Pick<Group<T>, "key" | "label" | "folder" | "depth">, own: T[], inside: T[], groups: Group<T>[]): Group<T>[] => {
    const kept = own.filter((t) => shown.has(t))
    const matched = kept.length > 0 || groups.some((g) => g.matched)
    if (filtered && !matched) return []
    return [{ ...head, groups, items: kept, rollup: rollupOf(model, inside), problem: inside.some(model.opensFolder), matched }]
  }

  if (grouping && groupOf) {
    const byKey = new Map<string, { label: string; items: T[] }>()
    for (const t of sorted) {
      const { key, label } = groupOf(t)
      const g = byKey.get(key) ?? { label, items: [] }
      g.items.push(t)
      byKey.set(key, g)
    }
    const groups = [...byKey]
      .sort(([, a], [, b]) => a.label.localeCompare(b.label))
      .flatMap(([key, g]) => group({ key: `${grouping.id}:${key}`, label: g.label, folder: null, depth: 0 }, g.items, g.items, []))
    return { flat: null, groups }
  }

  if (!data || data.folders.length === 0) return { flat: sorted.filter((t) => shown.has(t)), groups: [] }

  const placed = new Map<number | null, T[]>()
  for (const t of sorted) {
    const at = folderOf(model, t, data)
    placed.set(at, [...(placed.get(at) ?? []), t])
  }
  const under = (f: Folder): T[] => [...subtree(data.folders, f.id)].flatMap((id) => placed.get(id) ?? [])
  const walk = (parentId: number | null, depth: number): Group<T>[] =>
    children(data.folders, parentId).flatMap((f) =>
      group({ key: `f${f.id}`, label: f.name, folder: f, depth }, placed.get(f.id) ?? [], under(f), walk(f.id, depth + 1)),
    )
  const unfiled = placed.get(null) ?? []
  const last = group({ key: "none", label: "Not in a folder", folder: null, depth: 0 }, unfiled, unfiled, [])
  return { flat: null, groups: [...walk(null, 0), ...last] }
}

// initialOpen gives the keys of the groups that start open. A filter opens all
// that matched. Otherwise a problem opens its group over the saved value, then
// the saved value counts, and with none only "Not in a folder" is open.
export function initialOpen<T>(outline: Outline<T>, saved: Record<string, boolean> | null, filtered: boolean): Set<string> {
  const open = new Set<string>()
  const walk = (g: Group<T>) => {
    if (filtered ? g.matched : g.problem || (saved?.[g.key] ?? g.key === "none")) open.add(g.key)
    g.groups.forEach(walk)
  }
  outline.groups.forEach(walk)
  return open
}

export function pruneOpen(saved: Record<string, boolean>, keys: Set<string>): Record<string, boolean> {
  return Object.fromEntries(Object.entries(saved).filter(([key]) => keys.has(key)))
}

export function attention<T>(model: ScreenModel<T>, items: T[], data: FolderData | null, s: FilterState): T[] {
  return items.filter((t) => model.needsAttention(t) && matches(model, t, s, data)).sort(model.compare)
}

export type SavedView = { name: string; query: string }
export const MAX_VIEWS = 30
export const VIEW_NAME_MAX = 40

export function builtInViews(screen: Screen): SavedView[] {
  const checks = screen === "checks"
  return [
    { name: "Needs attention", query: checks ? "state=down,unknown" : "state=firing,muted,overrides" },
    { name: "All", query: "" },
    checks ? { name: "Paused", query: "state=paused" } : { name: "Muted", query: "state=muted" },
  ]
}

// saveView returns the new list, or the reason it was refused. A name already
// there, in any case, is replaced in place.
export function saveView(list: SavedView[], name: string, query: string): SavedView[] | string {
  const view = { name: name.trim(), query }
  if (view.name.length < 1 || view.name.length > VIEW_NAME_MAX) return `A view name is 1 to ${VIEW_NAME_MAX} characters`
  const same = (v: SavedView) => v.name.toLowerCase() === view.name.toLowerCase()
  if (list.some(same)) return list.map((v) => (same(v) ? view : v))
  if (list.length >= MAX_VIEWS) return `You can keep ${MAX_VIEWS} views; remove one first`
  return [...list, view]
}

export function viewCount<T>(model: ScreenModel<T>, items: T[], data: FolderData | null, query: string): number {
  const s = parseFilterHash(model, "?" + query)
  return items.filter((t) => matches(model, t, s, data)).length
}
