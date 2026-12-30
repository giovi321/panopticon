import { afterEach, describe, expect, it, vi } from "vitest"
import { createScreenPrefs } from "@/lib/prefs"

type Call = { url: string; method: string; body?: unknown }

// server answers each key from values; a key without one is a 404, and fail
// answers a request with a status and the server's plain text.
function server(values: Record<string, unknown> = {}, fail: Record<string, [number, string]> = {}) {
  const calls: Call[] = []
  const f = vi.fn(async (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? "GET"
    calls.push({ url, method, body: init?.body ? JSON.parse(String(init.body)) : undefined })
    const failed = fail[`${method} ${url}`]
    if (failed) return new Response(failed[1], { status: failed[0] })
    if (method === "PUT") return new Response(null, { status: 204 })
    const value = values[url.replace("/api/prefs/", "")]
    return value === undefined ? new Response("no saved value", { status: 404 }) : new Response(JSON.stringify(value))
  })
  return { calls, f: f as unknown as typeof fetch, puts: () => calls.filter((c) => c.method === "PUT") }
}

afterEach(() => vi.useRealTimers())

describe("screen prefs", () => {
  it("reads the views and the open map once, and nothing saved means none", async () => {
    const api = server()
    const prefs = createScreenPrefs(api.f, "checks")
    await Promise.all([prefs.load(), prefs.load()])
    expect(api.calls.map((c) => c.url)).toEqual(["/api/prefs/checks.views", "/api/prefs/checks.open"])
    expect(prefs.get()).toMatchObject({ views: [], savedOpen: null, error: null })
  })
  it("saves and removes a view", async () => {
    const api = server({ "checks.views": [{ name: "Sites", query: "q=www" }] })
    const prefs = createScreenPrefs(api.f, "checks")
    await prefs.save("Down", "state=down")
    await prefs.remove("Sites")
    expect(api.puts().map((c) => c.body)).toEqual([
      [{ name: "Sites", query: "q=www" }, { name: "Down", query: "state=down" }],
      [{ name: "Down", query: "state=down" }],
    ])
    expect(prefs.get().views).toEqual([{ name: "Down", query: "state=down" }])
  })
  it("keeps the list and gives the server's words when a save fails", async () => {
    const api = server({}, { "PUT /api/prefs/checks.views": [413, "body larger than 8 KiB or unreadable\n"] })
    const prefs = createScreenPrefs(api.f, "checks")
    await prefs.save("Down", "state=down")
    expect(prefs.get()).toMatchObject({ views: [], saving: false, error: "body larger than 8 KiB or unreadable" })
  })
  it("does not overwrite views it could not read", async () => {
    const api = server({}, { "GET /api/prefs/checks.views": [500, "disk full"] })
    const prefs = createScreenPrefs(api.f, "checks")
    await prefs.save("Down", "state=down")
    expect(api.puts()).toEqual([])
    expect(prefs.get().error).toBe("disk full")
  })
  it("writes the open map once, 500 ms after the last change, or at once on flush", async () => {
    vi.useFakeTimers()
    const api = server()
    const prefs = createScreenPrefs(api.f, "checks")
    await prefs.load()
    prefs.setOpen({ f1: true })
    prefs.setOpen({ f1: false })
    expect(prefs.get().savedOpen).toEqual({ f1: false })
    await vi.advanceTimersByTimeAsync(499)
    expect(api.puts()).toEqual([])
    await vi.advanceTimersByTimeAsync(1)
    expect(api.puts()).toEqual([{ url: "/api/prefs/checks.open", method: "PUT", body: { f1: false } }])
    prefs.setOpen({ f2: true })
    prefs.flush()
    expect(api.puts()).toHaveLength(2)
    await vi.advanceTimersByTimeAsync(1000)
    expect(api.puts()).toHaveLength(2)
  })
  it("does not overwrite an open map it could not read, and merges once it can", async () => {
    const fail: Record<string, [number, string]> = { "GET /api/prefs/checks.open": [500, "disk full"] }
    const api = server({ "checks.open": { f1: true } }, fail)
    const prefs = createScreenPrefs(api.f, "checks")
    await prefs.load()
    prefs.setOpen({ f2: true })
    prefs.flush()
    await vi.waitFor(() => expect(api.calls.filter((c) => c.url === "/api/prefs/checks.open")).toHaveLength(2))
    await prefs.load()
    expect(api.puts()).toEqual([])
    expect(prefs.get()).toMatchObject({ savedOpen: { f2: true }, openError: "disk full" })
    delete fail["GET /api/prefs/checks.open"]
    prefs.setOpen({ f2: false })
    prefs.flush()
    await vi.waitFor(() => expect(api.puts().map((c) => c.body)).toEqual([{ f1: true, f2: false }]))
  })
  it("says why the open map was not saved", async () => {
    const api = server({}, { "PUT /api/prefs/checks.open": [413, "body larger than 8 KiB or unreadable"] })
    const prefs = createScreenPrefs(api.f, "checks")
    prefs.setOpen({ f1: true })
    prefs.flush()
    await vi.waitFor(() => expect(prefs.get().openError).toBe("body larger than 8 KiB or unreadable"))
  })
})
