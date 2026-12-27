import { beforeAll, describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { ChecksScreen, ChecksView, type ChecksViewProps } from "@/checks"
import { MeContext, type Me } from "@/lib/role"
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
