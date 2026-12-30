import { beforeAll, describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { ChecksScreen, ChecksView, type ChecksViewProps } from "@/checks"
import { MeContext, type Me } from "@/lib/role"
import { Children, isValidElement, type ReactElement, type ReactNode } from "react"
import { RowMenu, createRowPauseStore } from "@/checks"
import { rfc3339 } from "@/lib/maintenance"
import type { CheckRow } from "@/lib/checks"
import type { FolderActions, FolderData, FolderStoreState } from "@/lib/folders"
import { EMPTY_FILTER, parseFilterHash, type FilterState } from "@/lib/outline"
import { checkModel } from "@/lib/checks-outline"

// The server renders no menu content, so the menus render open here: a test can
// then see which items a role gets.
vi.mock("@/components/ui/dropdown-menu", () => {
  type P = { children?: ReactNode; asChild?: boolean; onSelect?: () => void }
  return {
    DropdownMenu: ({ children }: P) => <>{children}</>,
    DropdownMenuTrigger: ({ children, asChild, ...props }: P) => (asChild ? <>{children}</> : <button {...props}>{children}</button>),
    DropdownMenuContent: ({ children }: P) => <div>{children}</div>,
    DropdownMenuRadioGroup: ({ children }: P) => <div>{children}</div>,
    DropdownMenuRadioItem: ({ children }: P) => <div>{children}</div>,
    DropdownMenuItem: ({ children }: P) => <div>{children}</div>,
  }
})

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

const store = (data: FolderData | null = { folders: [], items: {} }, over: Partial<FolderStoreState> = {}): FolderStoreState => ({
  data,
  loadError: null,
  busy: null,
  error: null,
  ...over,
})
const actions = {} as FolderActions // server rendering calls none of them
const views = { list: [], saving: false, error: null, onSave: () => {}, onRemove: () => {} }

const filters = (over: Partial<FilterState> = {}): FilterState => ({ ...EMPTY_FILTER, ...over })

const view = (over: Partial<ChecksViewProps> = {}, role: "admin" | "viewer" = "admin") => {
  const me: Me = { name: "alex", method: "local", role }
  return renderToStaticMarkup(
    <MeContext.Provider value={me}>
      <ChecksView
        rows={rows}
        filters={filters()}
        onFilters={() => {}}
        folders={store()}
        folderActions={role === "admin" ? actions : undefined}
        views={views}
        savedOpen={null}
        onOpenChange={() => {}}
        selected={null}
        onNew={() => {}}
        {...over}
      />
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

// The list is the table; the attention strip above it links the same checks.
const table = (html: string) => html.slice(html.indexOf("<table"), html.indexOf("</table>"))
const links = (html: string) => [...table(html).matchAll(/href="#\/checks\/([^"?]+)/g)].map((m) => m[1])
const trs = (html: string) => table(html).match(/<tr[\s>].*?<\/tr>/g) ?? []
const tr = (html: string, text: string) => trs(html).find((r) => r.includes(text)) ?? ""

describe("checks list", () => {
  it("renders the down check first and links each row to its check", () => {
    expect(links(view())).toEqual(["host1/charlie", "host1/alpha", "host1/bravo"])
  })
  it("keeps the filter query on the link to a check", () => {
    expect(view({ filters: filters({ q: "alpha" }) })).toContain('href="#/checks/host1/alpha?q=alpha"')
  })
  it("shows uptime and the last latency of a row", () => {
    const html = view({ filters: filters({ q: "alpha" }) })
    expect(html).toContain("99.95%")
    expect(html).toContain("no data")
    expect(html).toContain("142 ms")
  })
  it("leaves one row with the chip Paused", () => {
    expect(links(view({ filters: filters({ chips: ["paused"] }) }))).toEqual(["host1/bravo"])
  })
  it("says when there are no checks", () => {
    expect(view({ rows: [] })).toContain("No checks yet")
  })
  it("shows the detail of a selected check", () => {
    const html = view({ selected: "host1/alpha" })
    expect(html).toContain('aria-label="Check host1/alpha"')
    expect(html).toContain('href="#/checks"')
    expect(view()).not.toContain('aria-label="Check ')
  })
})

const tree: FolderData = {
  folders: [
    { id: 1, parentId: null, name: "Infrastructure", position: 0 },
    { id: 2, parentId: 1, name: "Remote access", position: 0 },
    { id: 3, parentId: null, name: "Spare", position: 0 },
  ],
  items: { "host1/charlie": 2, "host1/alpha": 3 },
}

describe("checks outline", () => {
  it("header counts total, down, unknown and paused", () => {
    const html = view({ rows: [...rows, row("delta", { state: "unknown" })] })
    const text = html.replace(/<[^>]+>/g, "")
    expect(text).toContain("4 checks, 1 down, 1 unknown, 1 paused")
  })
  it("the strip lists down and unknown checks with their folder path", () => {
    const html = view({ folders: store(tree) })
    const strip = html.slice(html.indexOf('<section aria-label="Needs attention"'), html.indexOf("<table"))
    expect(strip).toContain("Needs attention")
    expect(strip).toContain("Infrastructure › Remote access")
    expect(strip).toContain("charlie")
    expect(strip).not.toContain("alpha")
  })
  it("a strip row truncates its item on a phone, with the full text in a title", () => {
    const html = view({ folders: store(tree) })
    const strip = html.slice(html.indexOf('<section aria-label="Needs attention"'), html.indexOf("<table"))
    expect(strip).toContain('title="charlie on host1"')
    expect(strip).toMatch(/max-sm:truncate[^"]*">charlie</)
    expect(strip).toMatch(/max-sm:row-start-2 max-sm:truncate/)
    expect(table(html)).not.toContain('title="charlie on host1"')
  })
  it("problem folders render open on first load", () => {
    const html = view({ folders: store(tree) })
    expect(tr(html, "Close Infrastructure")).toContain('aria-expanded="true"')
    expect(tr(html, "Close Remote access")).toContain('aria-expanded="true"')
    expect(tr(html, "Open Spare")).toContain('aria-expanded="false"')
  })
  it("opens a problem folder over a saved closed value, and follows it elsewhere", () => {
    const html = view({ folders: store(tree), savedOpen: { f1: false, f3: true, none: false } })
    expect(tr(html, "Infrastructure")).toContain('aria-expanded="true"')
    expect(tr(html, "Close Spare")).toContain('aria-expanded="true"')
    expect(tr(html, "Open Not in a folder")).toContain('aria-expanded="false"')
  })
  it("viewer sees no write controls", () => {
    vi.stubGlobal("matchMedia", () => ({ matches: true }))
    const admin = view({ folders: store(tree) })
    const viewer = view({ folders: store(tree) }, "viewer")
    vi.unstubAllGlobals()
    vi.stubGlobal("location", { hash: "", pathname: "/" })
    for (const control of ["New folder", "New check", 'type="checkbox"', 'draggable="true"', "Actions for", "Move to folder"]) {
      expect(admin).toContain(control)
      expect(viewer).not.toContain(control)
    }
    expect(viewer).toContain("Save this view")
  })
  it("admin sees the checkbox column only in the Folder tree", () => {
    expect(view({ folders: store(tree) })).toContain('aria-label="Select charlie on host1"')
    expect(view({ folders: store(tree), filters: filters({ tree: "node" }) })).not.toContain('type="checkbox"')
  })
  it("folders failing to load keep the list flat", () => {
    const html = view({ folders: store(null, { loadError: "answered 500" }) })
    expect(links(html)).toHaveLength(3)
    expect(html).not.toContain("aria-expanded=\"true\"")
    expect(html).toContain("Folders could not be loaded. This page retries every 10 s.")
  })
  it("says the server's words when a folder write fails", () => {
    const html = view({ folders: store(tree, { error: "name taken" }) })
    expect(html).toMatch(/role="alert"[^>]*>name taken</)
  })
  it("shows the orb beside the row of a write in flight", () => {
    const html = view({ folders: store(tree, { busy: { kind: "rename", target: "f3" } }) })
    expect(tr(html, "Spare")).toContain('aria-label="Working"')
  })
  it("no match offers Clear filters", () => {
    const html = view({ filters: filters({ q: "zulu" }) })
    expect(html).toContain("No check matches these filters")
    expect(html).toContain("Clear filters")
  })
  it("the old node link still filters", () => {
    const two = [row("web"), row("db", { node: "host10", nodeName: "host10", ref: "host10/db" })]
    const html = view({ rows: two, filters: parseFilterHash(checkModel, "#/checks?node=host1") })
    expect(links(html)).toEqual(["host1/web"])
    expect(html).toMatch(/data-set="true"[^>]*><span class="truncate">Node: host1</)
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
  const items = (r: CheckRow, onMove?: () => void) => {
    const onPause = vi.fn()
    const onResume = vi.fn()
    const tree = RowMenu({ r, busy: false, onPause, onResume, onMove })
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
  it("offers Move to folder only with somewhere to move", () => {
    const onMove = vi.fn()
    const found = items(rows[0], onMove).found
    expect(found.map((e) => e.props.children)).toEqual(["Pause", "Move to folder"])
    ;(found[1].props.onSelect as () => void)()
    expect(onMove).toHaveBeenCalledOnce()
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
