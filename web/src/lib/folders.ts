// The folders of the Checks and Rules screens: the requests of /api/folders and
// the store a screen reads them from. Each screen has its own folders and
// places its items in them by ref ("node/id" for a check, the id for a rule).

import { SignedOut } from "@/lib/data"

export type Screen = "checks" | "rules"
export type Folder = { id: number; parentId: number | null; name: string; position: number }
export type FolderData = { folders: Folder[]; items: Record<string, number> }

// request throws SignedOut on 401 and the server's message on any other error.
async function request(f: typeof fetch, url: string, method = "GET", body?: unknown): Promise<Response> {
  const headers: Record<string, string> = { Accept: "application/json" }
  if (body !== undefined) headers["Content-Type"] = "application/json"
  const r = await f(url, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) })
  if (r.status === 401) throw new SignedOut()
  if (!r.ok) {
    const b = (await r.json().catch(() => null)) as { error?: unknown } | null
    throw new Error(typeof b?.error === "string" && b.error !== "" ? b.error : `${url} answered ${r.status}`)
  }
  return r
}

export async function fetchFolders(f: typeof fetch, screen: Screen): Promise<FolderData> {
  const r = await request(f, `/api/folders?screen=${screen}`)
  return (await r.json()) as FolderData
}

export async function createFolder(f: typeof fetch, screen: Screen, parentId: number | null, name: string): Promise<Folder> {
  const r = await request(f, "/api/folders", "POST", { screen, parentId, name })
  return (await r.json()) as Folder
}

// A parentId that is absent leaves the parent; null moves to top level.
export async function updateFolder(f: typeof fetch, id: number, change: { name?: string; parentId?: number | null }): Promise<Folder> {
  const r = await request(f, `/api/folders/${id}`, "PATCH", change)
  return (await r.json()) as Folder
}

export async function deleteFolder(f: typeof fetch, id: number): Promise<void> {
  await request(f, `/api/folders/${id}`, "DELETE")
}

// A null folderId unfiles the items.
export async function placeItems(f: typeof fetch, screen: Screen, itemRefs: string[], folderId: number | null): Promise<void> {
  await request(f, "/api/folders/items", "PUT", { screen, itemRefs, folderId })
}

// target is "f12" for a folder, an item ref, or "new".
export type FolderBusy = { kind: "create" | "rename" | "move" | "delete" | "place"; target: string }
export type FolderStoreState = { data: FolderData | null; loadError: string | null; busy: FolderBusy | null; error: string | null }

function message(e: unknown): string {
  return e instanceof SignedOut ? "you are signed out" : (e as Error).message
}

function changed(d: FolderData, id: number, change: Partial<Folder>): FolderData {
  return { ...d, folders: d.folders.map((x) => (x.id === id ? { ...x, ...change } : x)) }
}

function placed(d: FolderData, refs: string[], folderId: number | null): FolderData {
  const items = { ...d.items }
  for (const ref of refs) {
    if (folderId === null) delete items[ref]
    else items[ref] = folderId
  }
  return { ...d, items }
}

// createFolderStore holds the folders of one screen and does its requests with
// f. It runs one write at a time: a write while another is busy does nothing.
// Rename, move and place show at once and roll back when the server refuses;
// create and delete show when the folders are read again.
export function createFolderStore(f: typeof fetch, screen: Screen) {
  let state: FolderStoreState = { data: null, loadError: null, busy: null, error: null }
  const listeners = new Set<() => void>()
  const set = (part: Partial<FolderStoreState>) => {
    state = { ...state, ...part }
    listeners.forEach((l) => l())
  }
  // Only the answer to the newest read counts, and a write outdates them all.
  let asked = 0

  async function read() {
    const mine = ++asked
    try {
      const data = await fetchFolders(f, screen)
      if (mine === asked) set({ data, loadError: null })
    } catch (e) {
      if (mine === asked) set({ loadError: message(e) })
    }
  }

  // write sends one change, then reads the folders again, also after an error:
  // the server can hold the change and still not answer.
  async function write<T>(busy: FolderBusy, send: () => Promise<T>, apply?: (d: FolderData) => FolderData): Promise<{ value: T } | null> {
    if (state.busy) return null
    asked++
    const before = state.data
    set({ busy, error: null, data: before && apply ? apply(before) : before })
    let done: { value: T } | null = null
    try {
      done = { value: await send() }
    } catch (e) {
      set({ error: message(e), data: before })
    }
    await read()
    set({ busy: null })
    return done
  }

  return {
    get: () => state,
    subscribe: (l: () => void) => {
      listeners.add(l)
      return () => {
        listeners.delete(l)
      }
    },
    // load does nothing during a write, which reads the folders itself.
    load: () => (state.busy ? Promise.resolve() : read()),
    // clearError drops the words of a failed write once the user has left it.
    clearError: () => set({ error: null }),
    async create(parentId: number | null, name: string): Promise<Folder | null> {
      const done = await write({ kind: "create", target: "new" }, () => createFolder(f, screen, parentId, name))
      return done ? done.value : null
    },
    async rename(id: number, name: string): Promise<boolean> {
      const done = await write(
        { kind: "rename", target: `f${id}` },
        () => updateFolder(f, id, { name }),
        (d) => changed(d, id, { name: name.trim() }),
      )
      return done !== null
    },
    async move(id: number, parentId: number | null): Promise<boolean> {
      const done = await write(
        { kind: "move", target: `f${id}` },
        () => updateFolder(f, id, { parentId }),
        (d) => changed(d, id, { parentId }),
      )
      return done !== null
    },
    async remove(id: number): Promise<boolean> {
      return (await write({ kind: "delete", target: `f${id}` }, () => deleteFolder(f, id))) !== null
    },
    // The orb of a move of several items sits beside the first.
    async place(refs: string[], folderId: number | null): Promise<boolean> {
      const done = await write(
        { kind: "place", target: refs[0] ?? "" },
        () => placeItems(f, screen, refs, folderId),
        (d) => placed(d, refs, folderId),
      )
      return done !== null
    },
  }
}

export type FolderActions = Omit<ReturnType<typeof createFolderStore>, "get" | "subscribe" | "load">
