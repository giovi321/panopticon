import { afterAll, beforeAll, describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { type ReactNode } from "react"
import { RuleEditor, RuleRowMenu, RulesScreen, RulesView, saveThenPlace, type RulesViewProps } from "@/rules"
import { MeContext, type Me } from "@/lib/role"
import type { FolderActions, FolderData, FolderStoreState } from "@/lib/folders"
import type { Issue } from "@/lib/issues"
import { EMPTY_FILTER, type FilterState } from "@/lib/outline"
import type { Rule } from "@/lib/rules"

// The screen reads through useJSON, which fetches in an effect the server
// renderer never runs. The deep link test gives it its answers here.
const answers = vi.hoisted(() => ({ byUrl: {} as Record<string, unknown> }))
vi.mock("@/lib/data", async (actual) => ({
  ...(await actual<typeof import("@/lib/data")>()),
  useJSON: (url: string) => ({ data: answers.byUrl[url] ?? null, error: null, signedOut: false, loaded: url in answers.byUrl }),
}))

// The folders are read in an effect too. A test that needs them in the screen
// puts them here.
const read = vi.hoisted(() => ({ folders: null as FolderStoreState | null }))
vi.mock("@/components/outline/use-outline", async (actual) => {
  const real = await actual<typeof import("@/components/outline/use-outline")>()
  return {
    ...real,
    useScreenFolders: (...args: Parameters<typeof real.useScreenFolders>) => {
      const got = real.useScreenFolders(...args)
      return read.folders ? { ...got, folders: read.folders } : got
    },
  }
})

// The server renders no menu content, so the menus render open here.
vi.mock("@/components/ui/dropdown-menu", () => {
  type P = { children?: ReactNode; asChild?: boolean; className?: string }
  return {
    DropdownMenu: ({ children }: P) => <>{children}</>,
    DropdownMenuTrigger: ({ children, asChild, ...props }: P) => (asChild ? <>{children}</> : <button {...props}>{children}</button>),
    DropdownMenuContent: ({ children }: P) => <div>{children}</div>,
    DropdownMenuRadioGroup: ({ children }: P) => <div>{children}</div>,
    DropdownMenuRadioItem: ({ children }: P) => <div>{children}</div>,
    DropdownMenuItem: ({ children, className }: P) => (
      <div data-item className={className}>
        {children}
      </div>
    ),
  }
})

beforeAll(() => {
  vi.stubGlobal("location", { hash: "", pathname: "/" })
})
afterAll(() => vi.unstubAllGlobals())

const rule = (id: number, name: string, over: Partial<Rule> = {}): Rule => ({
  id,
  name,
  type: "threshold",
  selector: { node: "*", key: "fs_usage/*" },
  raise: "[VALUE] > 90",
  raiseFor: "5m",
  clear: "[VALUE] < 80",
  clearFor: "5m",
  severity: "warning",
  enabled: true,
  ...over,
})

const override = { node: "host1", raise: "[VALUE] > 95", selected: true }
const later = new Date(Date.now() + 3600_000).toISOString()

const rules: Rule[] = [
  rule(1, "Disk usage"),
  rule(2, "Memory usage", { selector: { node: "*", key: "memory_used_percent" }, mutedUntil: later }),
  rule(3, "Load", { selector: { node: "*", key: "load_1m" }, enabled: false, overrides: [override] }),
  rule(4, "Spare rule", { selector: { node: "*", key: "uptime" }, enabled: false }),
  rule(5, "Check down", { selector: { node: "*", key: "probe/*/up" }, severity: "critical" }),
]

const issues = [{ id: 7, ruleId: 5, state: "open", opened: new Date(Date.now() - 7200_000).toISOString() }] as unknown as Issue[]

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

const view = (over: Partial<RulesViewProps> = {}, role: "admin" | "viewer" = "admin") => {
  const me: Me = { name: "alex", method: "local", role }
  return renderToStaticMarkup(
    <MeContext.Provider value={me}>
      <RulesView
        rules={rules}
        issues={issues}
        nodes={[]}
        items={[]}
        matchesKnown
        selected={null}
        filters={filters()}
        onFilters={() => {}}
        folders={store()}
        folderActions={role === "admin" ? actions : undefined}
        views={views}
        savedOpen={null}
        onOpenChange={() => {}}
        busy={null}
        muteError={null}
        onOpen={() => {}}
        onNew={() => {}}
        onToggle={() => {}}
        onMute={async () => true}
        {...over}
      />
    </MeContext.Provider>,
  )
}

const table = (html: string) => html.slice(html.indexOf("<table"), html.indexOf("</table>"))
const trs = (html: string) => table(html).match(/<tr[\s>].*?<\/tr>/g) ?? []
const tr = (html: string, text: string) => trs(html).find((r) => r.includes(text)) ?? ""
const strip = (html: string) => html.slice(html.indexOf('<section aria-label="Needs attention"'), html.indexOf("<table"))
const text = (html: string) => html.replace(/<[^>]+>/g, "")

const tree: FolderData = {
  folders: [
    { id: 1, parentId: null, name: "Probes", position: 0 },
    { id: 2, parentId: null, name: "Tuning", position: 0 },
  ],
  items: { "5": 1, "3": 2 },
}

describe("rules outline", () => {
  it("header counts total, on, firing and muted", () => {
    expect(text(view())).toContain("5 rules, 3 on, 1 firing, 1 muted")
  })
  it("the strip lists firing, muted and overridden rules, on or off", () => {
    const s = strip(view({ folders: store(tree) }))
    expect(s).toContain("Check down")
    expect(s).toContain("for 2 h")
    expect(s).toContain("Probes")
    expect(s).toContain("Memory usage")
    expect(s).toContain("muted until")
    expect(s).toContain("Load")
    expect(s).toContain("1 override")
    expect(s).not.toContain("Spare rule")
    expect(s).not.toContain("Disk usage")
  })
  it("a strip row is two lines on a phone: name and time, then path and key", () => {
    const s = strip(view({ folders: store(tree) }))
    const row = (s.match(/<li.*?<\/li>/g) ?? []).find((r) => r.includes("Memory usage")) ?? ""
    expect(row).toContain('title="Memory usage"')
    expect(row).toMatch(/max-sm:truncate[^"]*">Memory usage</)
    // The key beside the name from sm up, on the second line below it.
    expect(row).toMatch(/max-sm:hidden[^"]*">[^<]+<\/span><\/button>/)
    expect(row).toMatch(/max-sm:row-start-2 max-sm:truncate/)
    expect(row).toMatch(/<span class="sm:hidden"> · <span class="font-mono">/)
    expect(row).toMatch(/max-sm:row-start-1[^"]*font-semibold text-ink/)
  })
  it("problem folders render open", () => {
    const html = view({ folders: store(tree) })
    expect(tr(html, "Close Probes")).toContain('aria-expanded="true"')
    const tuning = tr(html, "Open Tuning")
    expect(tuning).toContain('aria-expanded="false"')
    expect(text(tuning)).toContain("1 overridden")
  })
  it("Tree by Watches groups by family", () => {
    const defaults = [
      rule(1, "Disk usage"),
      rule(2, "RAID failed devices", { selector: { node: "*", key: "*/raid_failed_devices" } }),
      rule(3, "Memory usage", { selector: { node: "*", key: "memory_used_percent" } }),
      rule(4, "Machine unreachable", { type: "availability", selector: { node: "*", key: "" } }),
      rule(5, "Check down", { selector: { node: "*", key: "probe/*/up" } }),
    ]
    const html = view({ rules: defaults, issues: [], filters: filters({ tree: "watches" }) })
    const groups = [...table(html).matchAll(/aria-label="(?:Open|Close) ([^"]+)"/g)].map((m) => m[1])
    expect(groups).toEqual(["Checks", "Disks and RAID", "Machines"])
  })
  it("viewer sees no write controls", () => {
    vi.stubGlobal("matchMedia", () => ({ matches: true }))
    const admin = view({ folders: store(tree) })
    const viewer = view({ folders: store(tree) }, "viewer")
    vi.unstubAllGlobals()
    vi.stubGlobal("location", { hash: "", pathname: "/" })
    for (const control of ["New folder", "New rule", 'type="checkbox"', 'draggable="true"', "Actions for", "Move to folder", 'role="switch"', "Mute rule Check down", "Edit rule"]) {
      expect(admin).toContain(control)
      expect(viewer).not.toContain(control)
    }
    expect(viewer).toContain("Save this view")
    expect(viewer).toContain("Open rule Check down")
  })
  it("names a checkbox after its rule", () => {
    expect(view({ folders: store(tree) })).toContain('aria-label="Select Check down"')
  })
  it("marks a firing rule in its row", () => {
    const html = view({ folders: store(tree) })
    const row = tr(html, "Check down")
    expect(row).toContain('data-state="down"')
    expect(row).toContain("firing")
  })
  // The cells of a row: the last holds Mute and the row menu, the one before it the switch.
  const cells = (row: string) => row.match(/<td[\s>].*?<\/td>/g) ?? []
  it("shows the orb beside the switch of a switch write in flight", () => {
    const html = view({ busy: 1 })
    expect(cells(tr(html, "Disk usage")).at(-2)).toContain('aria-label="Saving"')
    expect(cells(tr(html, "Disk usage")).at(-1)).not.toContain('aria-label="Saving"')
    expect(tr(html, "Check down")).not.toContain('aria-label="Saving"')
  })
  it("shows the orb beside Mute of a mute write in flight", () => {
    const row = tr(view({ muting: 1 }), "Disk usage")
    expect(cells(row).at(-1)).toContain('aria-label="Saving"')
    expect(cells(row).at(-2)).not.toContain('aria-label="Saving"')
  })
  it("keeps Mute in the row menu on a phone, and its button from sm up", () => {
    const html = view({ folders: store(tree), savedOpen: { none: true, f1: true, f2: true } })
    const last = cells(tr(html, "Disk usage")).at(-1)!
    expect(last).toMatch(/<button[^>]*max-sm:hidden[^>]*aria-label="Mute rule Disk usage until..."|<button[^>]*aria-label="Mute rule Disk usage until..."[^>]*max-sm:hidden/)
    expect(last).toMatch(/<div data-item="true" class="sm:hidden">Mute until...<\/div>/)
    expect(last).not.toContain("flex-col")
    expect(cells(tr(html, "Memory usage")).at(-1)).toMatch(/class="sm:hidden">Change or end mute</)
  })
  it("clamps the watch sentence to one line on a phone", () => {
    expect(tr(view(), "Disk usage")).toContain("max-sm:line-clamp-1")
  })
  it("keeps New folder and New rule on the title line of a phone, the counts under it", () => {
    const html = view()
    expect(html).toMatch(/<p class="[^"]*max-sm:order-last max-sm:w-full"/)
    expect(html).toMatch(/<div class="ml-auto [^"]*"><button[^>]*>.*?New folder<\/button><button[^>]*>.*?New rule<\/button><\/div>/)
  })
  it("says each state in the words people see", () => {
    const all = [...rules, rule(6, "Tuned", { overrides: [override] })]
    const html = view({ rules: all, folders: store(tree), savedOpen: { none: true, f1: true, f2: true } })
    const said = (name: string) => tr(html, `rule ${name}"`).match(/class="sr-only">([^<]*)</)?.[1]
    expect(["Check down", "Memory usage", "Tuned", "Spare rule", "Disk usage"].map(said)).toEqual(["firing", "muted", "has overrides", "off", "on"])
    expect(html).not.toContain('title="quiet"')
    expect(html).not.toContain(">quiet<")
  })
  it("folders failing to load keep the list flat", () => {
    const html = view({ folders: store(null, { loadError: "answered 500" }) })
    expect(html).not.toContain('aria-expanded="true"')
    expect(html).toContain("Folders could not be loaded. This page retries every 30 s.")
  })
  it("says why open issues could not be read", () => {
    expect(view({ issues: [], issuesError: "answered 500" })).toContain("Open issues could not be loaded, so no rule shows as firing: answered 500")
  })
  it("says the rows show the last good read when a later one fails", () => {
    const html = view({ issuesError: "answered 500", issuesRead: true })
    expect(html).toContain("Open issues could not be read; firing shows the last good read: answered 500")
    expect(html).not.toContain("no rule shows as firing")
  })
  it("keeps the empty statement", () => {
    const html = view({ rules: [] })
    expect(html).toContain("No rules yet")
    expect(html).toContain("Without a rule nothing can raise an issue.")
  })
  it("keeps the skeleton while loading", () => {
    const html = view({ rules: null })
    expect(html).toContain("skeleton")
    expect(html).not.toContain("Needs attention")
  })
  it("no match offers Clear filters", () => {
    const html = view({ filters: filters({ q: "zulu" }) })
    expect(html).toContain("No rule matches these filters")
    expect(html).toContain("Clear filters")
  })
  it("the row menu offers Move to folder", () => {
    expect(renderToStaticMarkup(<RuleRowMenu name="Load" onMove={() => {}} />)).toContain("Move to folder")
  })
  it("has the row menu on a phone alone without somewhere to move", () => {
    const html = view({ folderActions: undefined })
    expect(html).toContain("Mute rule Disk usage")
    expect(html.match(/<button[^>]*aria-label="Actions for rule Disk usage"[^>]*>/)![0]).toContain("sm:hidden")
    expect(html).not.toContain("Move to folder")
  })
})

describe("the rules screen", () => {
  it("the deep link keeps the filter", () => {
    // Informational issues do not count as firing, so the server leaves them out.
    answers.byUrl = { "/api/rules": rules, "/api/issues?informational=exclude": issues, "/api/nodes": [], "/api/items": [] }
    vi.stubGlobal("location", { hash: "#/rules/5?state=firing", pathname: "/" })
    const html = renderToStaticMarkup(<RulesScreen tick={0} />)
    answers.byUrl = {}
    expect(html).toContain("rule 5")
    expect(html).toContain("Close editor")
    expect(html).toMatch(/aria-pressed="true"[^>]*>Firing</)
    expect(table(html)).not.toContain("Disk usage")
  })
})

describe("the folder of a rule", () => {
  const folders = [
    { id: 1, parentId: null, name: "Homes", position: 0 },
    { id: 3, parentId: 1, name: "Cellar", position: 0 },
  ]
  const editor = (over: Partial<Parameters<typeof RuleEditor>[0]> = {}, role: "admin" | "viewer" = "admin") =>
    renderToStaticMarkup(
      <MeContext.Provider value={{ name: "alex", method: "local", role }}>
        <RuleEditor
          rule={rules[0]}
          autoTest={false}
          nodes={[]}
          items={[]}
          folders={folders}
          folder={3}
          onClose={() => {}}
          onMute={async () => true}
          muteError={null}
          onNotice={() => {}}
          onSaved={() => {}}
          onDeleted={() => {}}
          {...over}
        />
      </MeContext.Provider>,
    )
  const picker = (html: string) => html.match(/<select[^>]*id="rule-folder".*?<\/select>/)?.[0] ?? ""

  it("rule editor shows the folder picker for admins", () => {
    const html = editor()
    expect(html).toMatch(/<label for="rule-folder"[^>]*>Folder<\/label>/)
    expect(picker(html)).toContain("Not in a folder")
    expect(picker(html)).toMatch(/<option value="3" selected="">/)
  })
  it("has no Folder field until the folders are read", () => {
    expect(editor({ folders: undefined })).not.toContain(">Folder<")
  })
  it("viewer rule editor shows the folder as text", () => {
    const html = editor({}, "viewer")
    expect(html).toContain("Homes \u203a Cellar")
    expect(picker(html)).toBe("")
    expect(editor({ folder: null }, "viewer")).toContain("Not in a folder")
  })
  it("says why the rule was not moved and keeps the chosen folder", () => {
    const html = editor({ folder: null, unmoved: { message: "Saved, but not moved to the folder: no such folder", chosen: 1 } })
    expect(html).toContain("Saved, but not moved to the folder: no such folder")
    expect(picker(html)).toMatch(/<option value="1" selected="">/)
  })
  it("a new rule takes the filtered folder as default", () => {
    answers.byUrl = { "/api/rules": rules, "/api/issues?informational=exclude": [], "/api/nodes": [], "/api/items": [] }
    read.folders = store({ folders, items: { "1": 1 } })
    vi.stubGlobal("location", { hash: "#/rules?new=1&key=load_5m&folder=3", pathname: "/" })
    const html = renderToStaticMarkup(
      <MeContext.Provider value={{ name: "alex", method: "local", role: "admin" }}>
        <RulesScreen tick={0} />
      </MeContext.Provider>,
    )
    vi.stubGlobal("location", { hash: "#/rules/1", pathname: "/" })
    const existing = renderToStaticMarkup(
      <MeContext.Provider value={{ name: "alex", method: "local", role: "admin" }}>
        <RulesScreen tick={0} />
      </MeContext.Provider>,
    )
    answers.byUrl = {}
    read.folders = null
    vi.stubGlobal("location", { hash: "", pathname: "/" })
    expect(html).toContain("Create rule")
    expect(picker(html)).toMatch(/<option value="3" selected="">/)
    expect(picker(existing)).toMatch(/<option value="1" selected="">/)
  })
})

describe("save then place", () => {
  it("places the saved rule by the id the save answers", async () => {
    const place = vi.fn(async () => true)
    expect(await saveThenPlace(async () => ({ ok: true, id: 9 }), place, true)).toBe("saved")
    expect(place).toHaveBeenCalledWith("9")
  })
  it("does not place when the folder did not change", async () => {
    const place = vi.fn(async () => true)
    expect(await saveThenPlace(async () => ({ ok: true, id: 9 }), place, false)).toBe("saved")
    expect(place).not.toHaveBeenCalled()
  })
  it("says when the rule is saved and not placed", async () => {
    expect(await saveThenPlace(async () => ({ ok: true, id: 9 }), async () => false, true)).toBe("saved-not-placed")
  })
  it("does not place a rule that was not saved", async () => {
    const place = vi.fn(async () => true)
    expect(await saveThenPlace(async () => ({ ok: false }), place, true)).toBe("failed")
    expect(place).not.toHaveBeenCalled()
  })
})
