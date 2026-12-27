import { beforeAll, describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { ChecksScreen, ChecksView, type ChecksViewProps } from "@/checks"
import { MeContext, type Me } from "@/lib/role"
import { Children, isValidElement, type ReactElement, type ReactNode } from "react"
import { RowMenu, createRowPauseStore } from "@/checks"
import { rfc3339 } from "@/lib/maintenance"
import type { CheckRow } from "@/lib/checks"

beforeAll(() => {
  // The screen reads the address at its first render.
  vi.stubGlobal("location", { hash: "", pathname: "/" })
})

const row = (id: string, over: Partial<CheckRow> = {}): CheckRow => ({
  ref: `host1/${id}`,
  node: "host1",
  nodeName: "host1",
  id,
  type: "http",
  target: `https://${id}.example.org/`,
  origin: "config",
  state: "up",
  affectsNode: false,
  beats: [],
  uptime: { "24h": { ratio: 0.9995, counted: 100 }, "30d": { ratio: null, counted: 0 }, "1y": { ratio: null, counted: 0 } },
  rule: "none",
  ...over,
})

const rows = [
  row("alpha", { last: { t: "2026-12-24T10:00:00Z", s: "up", latencyMs: 141.6 } }),
  row("bravo", { state: "paused", paused: { until: "", note: "", setBy: "alex" } }),
  row("charlie", { state: "down" }),
]

const view = (over: Partial<ChecksViewProps> = {}, role: "admin" | "viewer" = "admin") => {
  const me: Me = { name: "alex", method: "local", role }
  return renderToStaticMarkup(
    <MeContext.Provider value={me}>
      <ChecksView rows={rows} filter="all" query="" selected={null} onFilter={() => {}} onQuery={() => {}} onNew={() => {}} {...over} />
    </MeContext.Provider>,
  )
}
describe("the editor pane", () => {
  it("takes the place of the detail, also while the list cannot be read", () => {
    const out = view({ selected: "host1/web", editor: <p>the editor</p>, error: "answered 500" })
    expect(out).toContain("the editor")
    expect(out).not.toContain("Could not load checks")
  })
  it("opens for a new check with no check selected", () => {
    expect(view({ editor: <p>the editor</p> })).toContain('aria-label="New check"')
  })
})

const links = (html: string) => [...html.matchAll(/href="#\/checks\/([^"]+)"/g)].map((m) => m[1])

describe("checks list", () => {
  it("renders the down check first and links each row to its check", () => {
    expect(links(view())).toEqual(["host1/charlie", "host1/alpha", "host1/bravo"])
  })
  it("shows uptime and the last latency of a row", () => {
    const html = view({ query: "alpha" })
    expect(html).toContain("99.95%")
    expect(html).toContain("no data")
    expect(html).toContain("142 ms")
  })
  it("leaves one row with the filter paused", () => {
    expect(links(view({ filter: "paused" }))).toEqual(["host1/bravo"])
  })
  it("says when nothing matches and when there are no checks", () => {
    expect(view({ query: "zulu" })).toContain("No checks match")
    expect(view({ rows: [] })).toContain("No checks yet")
  })
  it("shows the detail of a selected check", () => {
    const html = view({ selected: "host1/alpha" })
    expect(html).toContain('aria-label="Check host1/alpha"')
    expect(html).toContain('href="#/checks"')
    expect(view()).not.toContain('aria-label="Check ')
  })
  it("filters on exactly one node and offers to remove that filter", () => {
    const two = [row("web"), row("db", { node: "host10", nodeName: "host10", ref: "host10/db" })]
    const html = view({ rows: two, node: "host1" })
    expect(links(html)).toEqual(["host1/web"])
    expect(html).toContain("Node: host1")
    expect(html).toContain('aria-label="Remove the node filter"')
    expect(view({ rows: two })).not.toContain("Node: ")
  })
})

describe("viewer", () => {
  it("sees no New check button", () => {
    expect(view({}, "viewer")).not.toContain("New check")
    expect(view({}, "admin")).toContain("New check")
    const screen = (role: "admin" | "viewer") =>
      renderToStaticMarkup(
        <MeContext.Provider value={{ name: "alex", method: "local", role }}>
          <ChecksScreen />
        </MeContext.Provider>,
      )
    expect(screen("viewer")).not.toContain("New check")
    expect(screen("admin")).toContain("New check")
  })
})

describe("the row menu", () => {
  type El = ReactElement<Record<string, unknown>>
  const find = (n: ReactNode, match: (e: El) => boolean, out: El[] = []): El[] => {
    Children.forEach(n, (c) => {
      if (!isValidElement(c)) return
      if (match(c as El)) out.push(c as El)
      find((c as El).props.children as ReactNode, match, out)
    })
    return out
  }
  const items = (r: CheckRow) => {
    const onPause = vi.fn()
    const onResume = vi.fn()
    const tree = RowMenu({ r, busy: false, onPause, onResume })
    return { onPause, onResume, found: find(tree, (e) => typeof e.props.onSelect === "function") }
  }
  it("is on every row for an administrator and on none for a viewer", () => {
    expect(view()).toContain('aria-label="Actions for alpha on host1"')
    expect(view()).toContain('aria-label="Actions for bravo on host1"')
    expect(view({}, "viewer")).not.toContain("Actions for")
  })
  it("offers Pause for a running check and Resume for a paused one", () => {
    const up = items(rows[0])
    expect(up.found.map((e) => e.props.children)).toEqual(["Pause"])
    ;(up.found[0].props.onSelect as () => void)()
    expect(up.onPause).toHaveBeenCalledOnce()
    const paused = items(rows[1])
    expect(paused.found.map((e) => e.props.children)).toEqual(["Resume"])
    ;(paused.found[0].props.onSelect as () => void)()
    expect(paused.onResume).toHaveBeenCalledOnce()
  })
  const server = (status = 200) => {
    const calls: { url: string; method: string; body?: unknown }[] = []
    const f = vi.fn(async (input: string | URL | Request, init?: RequestInit) => {
      calls.push({ url: String(input), method: init?.method ?? "GET", body: init?.body ? JSON.parse(String(init.body)) : undefined })
      return new Response(JSON.stringify(status === 200 ? {} : { error: "audit failed" }), { status })
    })
    return { calls, f: f as unknown as typeof fetch }
  }
  it("posts the body the detail posts, and resumes with DELETE", async () => {
    const api = server()
    const changed = vi.fn()
    const store = createRowPauseStore(api.f, changed)
    store.open("host1/alpha")
    expect(store.get().pausing).toBe("host1/alpha")
    await store.pause("2026-12-28T09:30", "  moving  ")
    expect(store.get().pausing).toBeNull()
    await store.resume("host1/bravo")
    expect(api.calls).toEqual([
      { url: "/api/checks/host1/alpha/pause", method: "POST", body: { until: rfc3339(new Date("2026-12-28T09:30")), note: "moving" } },
      { url: "/api/checks/host1/bravo/pause", method: "DELETE", body: undefined },
    ])
    expect(changed).toHaveBeenCalledTimes(2)
  })
  it("keeps the dialog and says why a pause failed", async () => {
    const store = createRowPauseStore(server(500).f, () => {})
    store.open("host1/alpha")
    await store.pause("", "")
    expect(store.get()).toMatchObject({ pausing: "host1/alpha", error: { ref: "host1/alpha", message: "Not paused: audit failed" }, busy: false })
  })
})

describe("an inverted check", () => {
  it("is marked in the list", () => {
    expect(view({ rows: [row("web", { expectFailure: true })] })).toContain("must not answer")
    expect(view()).not.toContain("must not answer")
  })
})
