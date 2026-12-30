// The per-user preferences of an outline screen: its saved views and which
// groups the user opened or closed. Both are kept by /api/prefs, so they follow
// the user to another device.

import { SignedOut } from "@/lib/data"
import type { Screen } from "@/lib/folders"
import { saveView, type SavedView } from "@/lib/outline"

const OPEN_DELAY_MS = 500

type ScreenPrefs = {
  views: SavedView[]
  saving: boolean
  error: string | null // about the views
  savedOpen: Record<string, boolean> | null // null when nothing is saved or read yet
  openError: string | null
}

const message = (e: unknown) => (e instanceof SignedOut ? "you are signed out" : (e as Error).message)

// fail throws the server's words, which /api/prefs sends as plain text.
async function fail(r: Response, url: string): Promise<never> {
  if (r.status === 401) throw new SignedOut()
  const text = (await r.text().catch(() => "")).trim()
  throw new Error(text || `${url} answered ${r.status}`)
}

// read answers null when nothing is saved under key.
async function read(f: typeof fetch, key: string): Promise<unknown> {
  const url = `/api/prefs/${key}`
  const r = await f(url, { headers: { Accept: "application/json" } })
  if (r.status === 404) return null
  return r.ok ? r.json() : fail(r, url)
}

async function write(f: typeof fetch, key: string, value: unknown): Promise<void> {
  const url = `/api/prefs/${key}`
  const r = await f(url, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(value) })
  if (!r.ok) await fail(r, url)
}

export function createScreenPrefs(f: typeof fetch, screen: Screen) {
  let state: ScreenPrefs = { views: [], saving: false, error: null, savedOpen: null, openError: null }
  const listeners = new Set<() => void>()
  const set = (part: Partial<ScreenPrefs>) => {
    state = { ...state, ...part }
    listeners.forEach((l) => l())
  }

  let viewsRead = false
  let openRead = false
  let loading: Promise<void> | null = null
  // load reads both once; a list that could not be read is asked for again by
  // the next call.
  function load(): Promise<void> {
    loading ??= Promise.all([
      viewsRead
        ? null
        : read(f, `${screen}.views`).then(
            (v) => {
              viewsRead = true
              set({ views: Array.isArray(v) ? (v as SavedView[]) : [], error: null })
            },
            (e) => set({ error: message(e) }),
          ),
      openRead
        ? null
        : read(f, `${screen}.open`).then(
            (v) => {
              openRead = true
              // What the user toggled meanwhile counts over what was saved.
              const saved = v && typeof v === "object" ? (v as Record<string, boolean>) : null
              set({ savedOpen: state.savedOpen ? { ...saved, ...state.savedOpen } : saved })
            },
            (e) => set({ openError: message(e) }),
          ),
    ]).then(() => {
      if (!viewsRead || !openRead) loading = null
    })
    return loading
  }

  // put saves a changed list of views. A list that was never read is not
  // written over.
  async function put(change: (list: SavedView[]) => SavedView[] | string): Promise<void> {
    if (state.saving) return
    if (!viewsRead) await load()
    if (!viewsRead) return
    const next = change(state.views)
    if (typeof next === "string") return set({ error: next })
    set({ saving: true, error: null })
    try {
      await write(f, `${screen}.views`, next)
      set({ views: next, saving: false })
    } catch (e) {
      set({ saving: false, error: message(e) })
    }
  }

  let timer: ReturnType<typeof setTimeout> | null = null
  const writeOpen = () =>
    write(f, `${screen}.open`, state.savedOpen).then(
      () => set({ openError: null }),
      (e) => set({ openError: message(e) }),
    )
  // flush writes a waiting open map at once, as when the screen closes. A map
  // that was never read is not written over: it is read again first, and the
  // session's toggles stay on screen if that fails too.
  function flush(): void {
    if (timer === null) return
    clearTimeout(timer)
    timer = null
    if (openRead) void writeOpen()
    else void load().then(() => (openRead ? writeOpen() : undefined))
  }

  return {
    get: () => state,
    subscribe: (l: () => void) => {
      listeners.add(l)
      return () => {
        listeners.delete(l)
      }
    },
    load,
    save: (name: string, query: string) => put((list) => saveView(list, name, query)),
    remove: (name: string) => put((list) => list.filter((v) => v.name !== name)),
    setOpen(map: Record<string, boolean>): void {
      set({ savedOpen: map })
      if (timer !== null) clearTimeout(timer)
      timer = setTimeout(flush, OPEN_DELAY_MS)
    },
    flush,
  }
}
