// The state the Checks and Rules screens share: the filters and their hash
// query, the folders and preferences of a screen, and which groups are open.
// Each hook takes the screen's model or name.

import { useEffect, useRef, useState, useSyncExternalStore } from "react"
import { createFolderStore, type FolderData, type Screen } from "@/lib/folders"
import {
  buildOutline,
  builtInViews,
  EMPTY_FILTER,
  filterActive,
  filterQuery,
  initialOpen,
  knownFilter,
  parseFilterHash,
  pruneOpen,
  subtree,
  viewCount,
  type FilterState,
  type Group,
  type Outline,
  type SavedView,
  type ScreenModel,
} from "@/lib/outline"
import { createScreenPrefs } from "@/lib/prefs"

// syncedHash is the address that carries the filters, on the screen's list or on
// an open item. It is null when the address belongs to another screen or
// already says the same.
export function syncedHash(screen: Screen, hash: string, s: FilterState): string | null {
  if (!hash.startsWith(`#/${screen}`)) return null
  const q = filterQuery(s)
  const next = hash.split("?")[0] + (q && `?${q}`)
  return next === hash ? null : next
}

function writeHash(screen: Screen, s: FilterState) {
  const next = syncedHash(screen, location.hash, s)
  if (next !== null) history.replaceState(null, "", next)
}

// useFilterHash keeps the filters of a screen in its address. onNavigate runs on
// every change of the address that stays on this screen.
export function useFilterHash<T>(model: ScreenModel<T>, data: FolderData | null, onNavigate?: () => void) {
  const [filters, setFilters] = useState(() => parseFilterHash(model, location.hash))
  const filtersRef = useRef(filters)
  const navigate = useRef(onNavigate)
  navigate.current = onNavigate
  const applyFilters = (s: FilterState) => {
    filtersRef.current = s
    setFilters(s)
  }
  const changeFilters = (s: FilterState) => {
    applyFilters(s)
    writeHash(model.screen, s)
  }
  // The address drops what was not understood, from the first read on.
  useEffect(() => {
    writeHash(model.screen, filtersRef.current)
  }, [model])
  // A folder filter from the address drops once its folder is known to be gone.
  useEffect(() => {
    if (!data) return
    const known = knownFilter(filters, data)
    if (known !== filters) changeFilters(known)
  })
  useEffect(() => {
    const on = () => {
      if (!location.hash.startsWith(`#/${model.screen}`)) return
      navigate.current?.()
      // A link with a query sets the filter; one without keeps it.
      if (location.hash.includes("?")) applyFilters(parseFilterHash(model, location.hash))
      writeHash(model.screen, filtersRef.current)
    }
    window.addEventListener("hashchange", on)
    return () => window.removeEventListener("hashchange", on)
  }, [model])
  return { filters, onFilters: changeFilters }
}

// useScreenFolders reads the folders when tick changes: with the first load and
// with each poll of the screen's list.
export function useScreenFolders(screen: Screen, tick: unknown) {
  const [store] = useState(() => createFolderStore((input, init) => fetch(input, init), screen))
  const folders = useSyncExternalStore(store.subscribe, store.get, store.get)
  useEffect(() => {
    void store.load()
  }, [store, tick])
  return { store, folders }
}

export function useScreenPrefs(screen: Screen) {
  const [store] = useState(() => createScreenPrefs((input, init) => fetch(input, init), screen))
  const prefs = useSyncExternalStore(store.subscribe, store.get, store.get)
  useEffect(() => {
    void store.load()
    return store.flush
  }, [store])
  return { store, prefs }
}

// openGroups gives the keys of the open groups. What the user toggled wins.
// Without that, a group that held a problem stays open when the problem clears,
// so it does not fold away under the reader; held collects those. Under a filter
// toggled is the choices made under that query and held does not count.
export function openGroups<T>(
  outline: Outline<T>,
  saved: Record<string, boolean> | null,
  filtered: boolean,
  toggled: Record<string, boolean>,
  held: Set<string>,
): Set<string> {
  const first = initialOpen(outline, saved, filtered)
  const open = new Set<string>()
  const walk = (g: Group<T>) => {
    if (!filtered && g.problem) held.add(g.key)
    if (toggled[g.key] ?? (first.has(g.key) || (!filtered && held.has(g.key)))) open.add(g.key)
    g.groups.forEach(walk)
  }
  outline.groups.forEach(walk)
  return open
}

// groupKeys is every group of every tree, so that pruning keeps the ones not on
// screen.
export function groupKeys<T>(model: ScreenModel<T>, items: T[], data: FolderData | null): Set<string> {
  const keys = new Set<string>()
  const add = (g: Group<T>) => {
    keys.add(g.key)
    g.groups.forEach(add)
  }
  for (const g of model.groupings) buildOutline(model, items, data, { ...EMPTY_FILTER, tree: g.id }).groups.forEach(add)
  return keys
}

// useOutlineOpen holds which groups are open. A toggle is saved, pruned once the
// folders are known; one made under a filter lasts only as long as that filter
// and is not saved.
export function useOutlineOpen<T>(
  model: ScreenModel<T>,
  items: T[],
  data: FolderData | null,
  filters: FilterState,
  outline: Outline<T>,
  savedOpen: Record<string, boolean> | null,
  onOpenChange: (open: Record<string, boolean>) => void,
) {
  const filtered = filterActive(knownFilter(filters, data))
  const query = filterQuery(filters)
  const [toggled, setToggled] = useState<Record<string, boolean>>({})
  const [narrowed, setNarrowed] = useState<{ query: string; open: Record<string, boolean> }>({ query: "", open: {} })
  const held = useRef(new Set<string>())
  const here = filtered ? (narrowed.query === query ? narrowed.open : {}) : toggled
  const open = openGroups(outline, savedOpen, filtered, here, held.current)

  const setOpen = (key: string, on: boolean) => {
    if (filtered) {
      setNarrowed((n) => ({ query, open: { ...(n.query === query ? n.open : {}), [key]: on } }))
      return
    }
    setToggled((t) => ({ ...t, [key]: on }))
    const map = { ...savedOpen, ...toggled, [key]: on }
    onOpenChange(data ? pruneOpen(map, groupKeys(model, items, data)) : map)
  }

  return { open, setOpen }
}

// folderCounts is the items in each folder, those of the folders inside it too.
export function folderCounts<T>(model: ScreenModel<T>, items: T[], data: FolderData | null): Record<number, number> {
  const counts: Record<number, number> = {}
  for (const f of data?.folders ?? []) {
    const inside = subtree(data!.folders, f.id)
    counts[f.id] = items.filter((t) => inside.has(data!.items[model.ref(t)])).length
  }
  return counts
}

// viewEntries is the built-in views and the saved ones, each with its count.
export function viewEntries<T>(model: ScreenModel<T>, items: T[], data: FolderData | null, tree: string, saved: SavedView[]) {
  const builtIn = builtInViews(model.screen).map((v) => ({
    // A built-in view keeps the tree the reader is on.
    view: { name: v.name, query: filterQuery({ ...parseFilterHash(model, `?${v.query}`), tree }) },
    count: viewCount(model, items, data, v.query),
    builtIn: true,
  }))
  return [...builtIn, ...saved.map((view) => ({ view, count: viewCount(model, items, data, view.query), builtIn: false }))]
}
