import { describe, expect, it, vi } from "vitest"
import { Children, isValidElement, type ReactElement, type ReactNode } from "react"
import { renderToStaticMarkup } from "react-dom/server"
import { CheckDetailView, PauseForm, createDetailStore, type CheckDetailViewProps } from "@/check-detail"
import { rfc3339 } from "@/lib/maintenance"
import type { CheckChange, CheckDetail } from "@/lib/checks"
import type { Issue } from "@/lib/issues"

const detail = (over: Partial<CheckDetail> = {}): CheckDetail => ({
  ref: "host1/web",
  node: "host1",
  nodeName: "host1",
  id: "web",
  type: "http",
  target: "https://files.example.org/status",
  origin: "config",
  state: "up",
  affectsNode: false,
  beats: [],
  uptime: { "24h": { ratio: 0.9995, counted: 100 }, "30d": { ratio: 0.991, counted: 100 }, "1y": { ratio: null, counted: 0 } },
  rule: "item",
  ruleName: "Check down",
  range: "24h",
  buckets: [],
  changes: [{ t: "2026-12-24T10:02:00Z", state: "up" }],
  ...over,
})

type Req = { url: string; method: string; body?: unknown }

// server answers the check routes from a state the test can change.
function server(initial: Partial<CheckDetail> = {}, older: CheckChange[] = []) {
  const calls: Req[] = []
  const s = { detail: detail(initial), pauseStatus: 200 }
  const f = vi.fn(async (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? "GET"
    const body = init?.body ? JSON.parse(String(init.body)) : undefined
    calls.push({ url, method, body })
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status })
    if (url.includes("/changes")) return json(older)
    if (url.endsWith("/pause") && method === "POST") {
      s.detail = { ...s.detail, state: "paused", paused: { until: body.until, note: body.note, setBy: "alex" } }
      return s.pauseStatus === 200 ? json(s.detail.paused) : json({ error: "audit failed" }, s.pauseStatus)
    }
    if (url.endsWith("/pause")) {
      s.detail = { ...s.detail, state: "unknown", paused: undefined }
      return new Response(null, { status: 204 })
    }
    return json({ ...s.detail, range: new URL(url, "http://x").searchParams.get("range") })
  })
  return { calls, s, f: f as unknown as typeof fetch }
}

const noop = () => {}
const view = (over: Partial<CheckDetailViewProps> & { state: CheckDetailViewProps["state"] }): CheckDetailViewProps => ({
  refId: "host1/web",
  canWrite: true,
  issues: [],
  onRange: noop,
  onOlder: noop,
  onPauseOpen: noop,
  onPauseClose: noop,
  onPause: noop,
  onResume: noop,
  onEdit: noop,
  ...over,
})
const html = (p: CheckDetailViewProps) => renderToStaticMarkup(<CheckDetailView {...p} />)

type El = ReactElement<Record<string, unknown>>
function find(n: ReactNode, match: (e: El) => boolean, out: El[] = []): El[] {
  Children.forEach(n, (c) => {
    if (!isValidElement(c)) return
    const e = c as El
    if (match(e)) out.push(e)
    find(e.props.children as ReactNode, match, out)
  })
  return out
}
const button = (p: CheckDetailViewProps, label: string) => {
  const [b] = find(CheckDetailView(p), (e) => e.props.children === label && typeof e.props.onClick === "function")
  return b
}
const click = (p: CheckDetailViewProps, label: string) => (button(p, label).props.onClick as () => void)()

async function loaded(initial: Partial<CheckDetail> = {}, older: CheckChange[] = []) {
  const api = server(initial, older)
  const store = createDetailStore(api.f, "host1/web")
  await store.load()
  return { ...api, store }
}

describe("check detail header", () => {
  it("offers the settings of a map check, not an edit", async () => {
    const { store } = await loaded({ origin: "map" })
    const out = html(view({ state: store.get() }))
    expect(out).toContain(">Check settings<")
    expect(out).not.toContain(">Edit<")
  })
  it("names the check, its target, its state since the newest change and its rule", async () => {
    const { store } = await loaded()
    const out = html(view({ state: store.get() }))
    expect(out).toContain("web on host1")
    expect(out).toContain("https://files.example.org/status")
    expect(out).toContain("Up since")
    expect(out).toContain("Pages through: rule")
    expect(out).toContain("Check down")
    expect(out).toContain("99.95%")
    expect(out).toContain("no data")
  })
  it("says when no rule pages and links to a new rule for the item", async () => {
    const { store } = await loaded({ rule: "none", ruleName: undefined })
    const out = html(view({ state: store.get() }))
    expect(out).toContain("No rule pages for this check")
    expect(out).toContain('href="#/rules?new=1&amp;key=probe/web/up"')
  })
  it("shows no Pause, Resume or Edit button to a viewer", async () => {
    const { store } = await loaded()
    const out = html(view({ state: store.get(), canWrite: false }))
    expect(out).not.toContain(">Pause<")
    expect(out).not.toContain(">Edit<")
    const paused = await loaded({ state: "paused", paused: { until: "", note: "", setBy: "alex" } })
    expect(html(view({ state: paused.store.get(), canWrite: false }))).not.toContain(">Resume<")
  })
})

describe("check detail range", () => {
  it("fetches the range that is clicked", async () => {
    const { store, calls } = await loaded()
    expect(calls[0].url).toBe("/api/checks/host1/web?range=24h")
    let pending: Promise<void> | undefined
    click(view({ state: store.get(), onRange: (r) => (pending = store.setRange(r)) }), "30d")
    await pending
    expect(calls.at(-1)!.url).toBe("/api/checks/host1/web?range=30d")
    expect(store.get().range).toBe("30d")
  })
  it("drops the answer of a range that is no longer picked", async () => {
    const waiting: ((r: Response) => void)[] = []
    const f = (() => new Promise<Response>((res) => waiting.push(res))) as unknown as typeof fetch
    const store = createDetailStore(f, "host1/web")
    const first = store.load()
    const second = store.setRange("7d")
    waiting[1](new Response(JSON.stringify(detail({ range: "7d" }))))
    waiting[0](new Response(JSON.stringify(detail({ range: "24h" }))))
    await Promise.all([first, second])
    expect(store.get().detail!.range).toBe("7d")
  })
})

describe("pause", () => {
  it("posts until and note, and the header shows the pause", async () => {
    const { store, calls } = await loaded()
    store.openPause()
    let pending: Promise<void> | undefined
    const p = view({ state: store.get(), onPause: (u, n) => (pending = store.pause(u, n)) })
    const [form] = find(CheckDetailView(p), (e) => e.type === PauseForm)
    ;(form.props.onPause as (u: string, n: string) => void)("2026-12-28T09:00", " moving ")
    await pending
    const post = calls.find((c) => c.method === "POST")!
    expect(post.url).toBe("/api/checks/host1/web/pause")
    expect(post.body).toEqual({ until: rfc3339(new Date("2026-12-28T09:00")), note: "moving" })
    const out = html(view({ state: store.get() }))
    expect(out).toContain("Paused until Mon 28 Dec 09:00")
    expect(out).toContain("moving")
    expect(out).toContain(">Resume<")
    expect(store.get().pausing).toBe(false)
  })
  it("sends an empty until and says until resumed", async () => {
    const { store, calls } = await loaded()
    await store.pause("", "")
    expect(calls.find((c) => c.method === "POST")!.body).toEqual({ until: "", note: "" })
    expect(html(view({ state: store.get() }))).toContain("Paused until resumed")
  })
  it("shows the error of a 500 and the state the server holds", async () => {
    const { store, s } = await loaded()
    s.pauseStatus = 500
    store.openPause()
    await store.pause("", "")
    const out = html(view({ state: store.get() }))
    expect(out).toContain("audit failed")
    expect(out).toContain("Paused until resumed")
  })
  it("offers to hold the node instead", async () => {
    const { store } = await loaded()
    store.openPause()
    const out = renderToStaticMarkup(<PauseForm node="host1" busy={false} onPause={noop} onCancel={noop} />)
    expect(out).toContain('href="#/map/node/host1"')
    expect(out).toContain("Hold the node instead")
    expect(store.get().pausing).toBe(true)
  })
  it("resumes", async () => {
    const { store, calls } = await loaded({ state: "paused", paused: { until: "", note: "", setBy: "alex" } })
    let pending: Promise<void> | undefined
    click(view({ state: store.get(), onResume: () => (pending = store.resume()) }), "Resume")
    await pending
    expect(calls.some((c) => c.method === "DELETE" && c.url === "/api/checks/host1/web/pause")).toBe(true)
    expect(store.get().detail!.paused).toBeUndefined()
  })
})

describe("state changes", () => {
  const changes = Array.from({ length: 20 }, (_, i): CheckChange => ({ t: `2026-12-24T10:${String(59 - i).padStart(2, "0")}:00Z`, state: "up" }))

  it("asks for the changes before the oldest one shown and adds them", async () => {
    const { store, calls } = await loaded({ changes }, [{ t: "2026-12-23T08:00:00Z", state: "down", err: "timeout" }])
    let pending: Promise<void> | undefined
    click(view({ state: store.get(), onOlder: () => (pending = store.older()) }), "Show older")
    await pending
    expect(calls.at(-1)!.url).toBe(`/api/checks/host1/web/changes?before=${encodeURIComponent("2026-12-24T10:40:00Z")}`)
    expect(store.get().changes).toHaveLength(21)
    const out = html(view({ state: store.get() }))
    expect(out).toContain("down: timeout")
    expect(out).not.toContain("Show older")
    await store.load()
    expect(store.get().changes).toHaveLength(21)
    expect(store.get().more).toBe(false)
  })
  it("starts over when a read no longer reaches the changes it holds", async () => {
    const { store, s } = await loaded({ changes })
    s.detail = { ...s.detail, changes: changes.map((c) => ({ ...c, t: c.t.replace("12-24", "12-25") })) }
    await store.load()
    expect(store.get().changes).toEqual(s.detail.changes)
    expect(store.get().more).toBe(true)
  })
  it("offers no older page below 20 changes", async () => {
    const { store } = await loaded()
    expect(html(view({ state: store.get() }))).not.toContain("Show older")
  })
})

describe("open issues", () => {
  it("links the node's open issues", async () => {
    const { store } = await loaded()
    const issue = { id: 1, ref: "#256", title: "Public URL down", severity: "warning" } as Issue
    const out = html(view({ state: store.get(), issues: [issue] }))
    expect(out).toContain('href="#/issues/256"')
    expect(out).toContain("Public URL down")
    expect(html(view({ state: store.get() }))).toContain("No open issues")
  })
})
