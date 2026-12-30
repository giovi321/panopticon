import { describe, expect, it, vi } from "vitest"

import { SignedOut } from "@/lib/data"
import { createFolder, createFolderStore, deleteFolder, fetchFolders, placeItems, updateFolder, type FolderData } from "@/lib/folders"

type Call = { url: string; method: string; body: unknown }
type Answer = Response | Promise<Response>

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status })
const none = () => new Response(null, { status: 204 })

// fake records each request and answers it with what answer returns.
function fake(answer: (c: Call) => Answer) {
  const calls: Call[] = []
  const f = (async (url: string, init?: RequestInit) => {
    const c = { url, method: init?.method ?? "GET", body: typeof init?.body === "string" ? (JSON.parse(init.body) as unknown) : undefined }
    calls.push(c)
    return answer(c)
  }) as typeof fetch
  return { f, calls }
}

// held is an answer the test gives later.
function held() {
  let give!: (r: Response) => void
  const wait = new Promise<Response>((resolve) => {
    give = resolve
  })
  return { wait, give }
}

const data = (): FolderData => ({
  folders: [
    { id: 1, parentId: null, name: "Infrastructure", position: 0 },
    { id: 2, parentId: null, name: "Remote access", position: 0 },
  ],
  items: { "host1/web": 1 },
})

// loaded is a store that has read data(); write answers everything but the GET.
async function loaded(write: (c: Call) => Answer, read: () => Answer = () => json(data())) {
  const api = fake((c) => (c.method === "GET" ? read() : write(c)))
  const store = createFolderStore(api.f, "checks")
  await store.load()
  api.calls.length = 0
  return { ...api, store }
}

describe("folder requests", () => {
  it("fetchFolders reads the screen", async () => {
    const api = fake(() => json(data()))
    expect(await fetchFolders(api.f, "rules")).toEqual(data())
    expect(api.calls).toEqual([{ url: "/api/folders?screen=rules", method: "GET", body: undefined }])
  })

  it("creates, updates and deletes", async () => {
    const folder = { id: 3, parentId: 1, name: "Edge", position: 0 }
    const api = fake((c) => (c.method === "DELETE" ? none() : json(folder)))
    expect(await createFolder(api.f, "checks", 1, "Edge")).toEqual(folder)
    expect(await updateFolder(api.f, 3, { parentId: null })).toEqual(folder)
    await deleteFolder(api.f, 3)
    expect(api.calls).toEqual([
      { url: "/api/folders", method: "POST", body: { screen: "checks", parentId: 1, name: "Edge" } },
      { url: "/api/folders/3", method: "PATCH", body: { parentId: null } },
      { url: "/api/folders/3", method: "DELETE", body: undefined },
    ])
  })

  it("PUT items sends null to unfile", async () => {
    const api = fake(none)
    await placeItems(api.f, "checks", ["host1/web"], null)
    expect(api.calls).toEqual([{ url: "/api/folders/items", method: "PUT", body: { screen: "checks", itemRefs: ["host1/web"], folderId: null } }])
  })

  it("throws SignedOut on 401 and the server's words otherwise", async () => {
    await expect(fetchFolders(fake(() => json({ error: "x" }, 401)).f, "checks")).rejects.toBeInstanceOf(SignedOut)
    await expect(deleteFolder(fake(() => json({ error: "folder not found" }, 404)).f, 9)).rejects.toThrow("folder not found")
    await expect(deleteFolder(fake(() => new Response("", { status: 500 })).f, 9)).rejects.toThrow("/api/folders/9 answered 500")
  })
})

describe("folder store", () => {
  it("place applies at once and rolls back on failure", async () => {
    const answer = held()
    const reload = held()
    let reads = 0
    const { store } = await loaded(
      () => answer.wait,
      // the reload after the refusal waits, so only the rollback can restore
      () => (++reads === 1 ? json(data()) : reload.wait),
    )
    const done = store.place(["host1/web"], 2)
    expect(store.get().data?.items).toEqual({ "host1/web": 2 })
    expect(store.get().busy).toEqual({ kind: "place", target: "host1/web" })
    answer.give(json({ error: "folder not found" }, 400))
    await vi.waitFor(() => expect(reads).toBe(2))
    expect(store.get().data?.items).toEqual({ "host1/web": 1 })
    expect(store.get().error).toBe("folder not found")
    reload.give(json(data()))
    expect(await done).toBe(false)
    expect(store.get().data?.items).toEqual({ "host1/web": 1 })
    expect(store.get().error).toBe("folder not found")
    expect(store.get().busy).toBeNull()
  })

  it("place to no folder drops the placement and keeps it on success", async () => {
    let now = data()
    const { store, calls } = await loaded(
      () => {
        now = { ...now, items: {} }
        return none()
      },
      () => json(now),
    )
    const done = store.place(["host1/web"], null)
    expect(store.get().data?.items).toEqual({})
    expect(await done).toBe(true)
    expect(store.get().data?.items).toEqual({})
    expect(calls.map((c) => c.method)).toEqual(["PUT", "GET"])
  })

  it("rename and move roll back the same way", async () => {
    for (const kind of ["rename", "move"] as const) {
      const answer = held()
      const reload = held()
      let reads = 0
      const { store } = await loaded(
        () => answer.wait,
        () => (++reads === 1 ? json(data()) : reload.wait),
      )
      const done = kind === "rename" ? store.rename(2, "VPN") : store.move(2, 1)
      expect(store.get().data?.folders[1]).toMatchObject(kind === "rename" ? { name: "VPN" } : { parentId: 1 })
      expect(store.get().busy).toEqual({ kind, target: "f2" })
      answer.give(json({ error: "a folder with that name is there" }, 409))
      await vi.waitFor(() => expect(reads).toBe(2))
      expect(store.get().data).toEqual(data())
      expect(store.get().error).toBe("a folder with that name is there")
      reload.give(json(data()))
      expect(await done).toBe(false)
      expect(store.get().data).toEqual(data())
      expect(store.get().error).toBe("a folder with that name is there")
      expect(store.get().busy).toBeNull()
    }
  })

  it("create waits for the server and reloads", async () => {
    const answer = held()
    const folder = { id: 3, parentId: 1, name: "Edge", position: 0 }
    let now = data()
    const { store, calls } = await loaded(
      () => answer.wait,
      () => json(now),
    )
    const done = store.create(1, "Edge")
    expect(store.get().data).toEqual(data())
    expect(store.get().busy).toEqual({ kind: "create", target: "new" })
    now = { ...now, folders: [...now.folders, folder] }
    answer.give(json(folder))
    expect(await done).toEqual(folder)
    expect(calls.map((c) => c.method)).toEqual(["POST", "GET"])
    expect(store.get().data?.folders).toContainEqual(folder)
    expect(store.get().busy).toBeNull()
  })

  it("remove waits and reloads", async () => {
    const answer = held()
    let now = data()
    const { store, calls } = await loaded(
      () => answer.wait,
      () => json(now),
    )
    const done = store.remove(2)
    expect(store.get().data).toEqual(data())
    expect(store.get().busy).toEqual({ kind: "delete", target: "f2" })
    now = { ...now, folders: now.folders.slice(0, 1) }
    answer.give(none())
    expect(await done).toBe(true)
    expect(calls.map((c) => c.method)).toEqual(["DELETE", "GET"])
    expect(store.get().data?.folders).toHaveLength(1)
  })

  it("a second write while busy sends nothing", async () => {
    const answer = held()
    const { store, calls } = await loaded(() => answer.wait)
    const first = store.rename(1, "Core")
    expect(await store.create(null, "Edge")).toBeNull()
    expect(await store.rename(2, "VPN")).toBe(false)
    expect(await store.move(2, 1)).toBe(false)
    expect(await store.remove(2)).toBe(false)
    expect(await store.place(["host1/web"], 2)).toBe(false)
    expect(calls).toHaveLength(1)
    answer.give(json(data().folders[0]))
    await first
  })

  it("a poll does not undo a write in flight", async () => {
    const answer = held()
    const poll = held()
    let reads = 0
    const { store, calls } = await loaded(
      () => answer.wait,
      // the second read is the poll that is still on its way when the write starts
      () => (++reads === 2 ? poll.wait : json(reads === 1 ? data() : { ...data(), items: { "host1/web": 2 } })),
    )
    const polled = store.load()
    const done = store.place(["host1/web"], 2)
    poll.give(json(data()))
    await polled
    await store.load()
    expect(store.get().data?.items).toEqual({ "host1/web": 2 })
    expect(calls.map((c) => c.method)).toEqual(["GET", "PUT"])
    answer.give(none())
    await done
    expect(store.get().data?.items).toEqual({ "host1/web": 2 })
  })

  it("load failure keeps data and sets loadError", async () => {
    let down = false
    const { store } = await loaded(none, () => {
      if (down) throw new TypeError("Failed to fetch")
      return json(data())
    })
    down = true
    await store.load()
    expect(store.get().data).toEqual(data())
    expect(store.get().loadError).toBe("Failed to fetch")
    down = false
    await store.load()
    expect(store.get().loadError).toBeNull()
  })

  it("says when the session is gone", async () => {
    const { store } = await loaded(() => json({}, 401))
    expect(await store.rename(1, "Core")).toBe(false)
    expect(store.get().error).toBe("you are signed out")
    expect(store.get().data).toEqual(data())
  })

  it("drops the error of a failed write when asked, and on the next write", async () => {
    let status = 409
    const { store } = await loaded(() => (status === 409 ? json({ error: "name taken" }, 409) : none()))
    await store.rename(1, "Remote access")
    expect(store.get().error).toBe("name taken")
    store.clearError()
    expect(store.get().error).toBeNull()
    await store.rename(1, "Remote access")
    status = 204
    await store.remove(1)
    expect(store.get().error).toBeNull()
  })
  it("tells listeners until they leave", async () => {
    const store = createFolderStore(fake(() => json(data())).f, "checks")
    let told = 0
    const leave = store.subscribe(() => told++)
    await store.load()
    expect(told).toBe(1)
    leave()
    await store.load()
    expect(told).toBe(1)
  })
})
