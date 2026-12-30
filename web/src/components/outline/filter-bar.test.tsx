import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { FilterBar } from "@/components/outline/filter-bar"
import { ReadOnlyProvider } from "@/components/read-only"
import { SavedViews } from "@/components/outline/saved-views"
import type { Folder } from "@/lib/folders"
import { EMPTY_FILTER, type FilterState, type ScreenModel } from "@/lib/outline"

type Item = { node: string; type: string }

const model: ScreenModel<Item> = {
  screen: "checks",
  ref: (t) => t.node,
  state: () => "up",
  rollup: [],
  quiet: "all up",
  opensFolder: () => false,
  needsAttention: () => false,
  searchText: (t) => [t.node],
  chips: [
    { id: "down", label: "Down", family: "state", test: () => true },
    { id: "up", label: "Up", family: "state", test: () => true },
    { id: "map", label: "Map", family: "origin", test: () => true },
  ],
  pickers: [
    { key: "node", label: "Node", options: (items) => items.map((t) => ({ value: t.node, label: t.node })), test: () => true },
    { key: "type", label: "Type", options: () => [{ value: "http", label: "http" }], test: () => true },
  ],
  groupings: [
    { id: "folder", label: "Folder" },
    { id: "node", label: "Node", groupOf: (t) => ({ key: t.node, label: t.node }) },
  ],
  compare: () => 0,
}

const folders: Folder[] = [
  { id: 1, parentId: null, name: "Infrastructure", position: 0 },
  { id: 2, parentId: 1, name: "Remote access", position: 0 },
]

const bar = (state: Partial<FilterState>) =>
  renderToStaticMarkup(
    <FilterBar
      model={model}
      items={[{ node: "host1", type: "http" }]}
      folders={folders}
      state={{ ...EMPTY_FILTER, ...state }}
      onChange={() => {}}
      placeholder="Search name, target, node or folder"
    />,
  )

const views = (over: Partial<Parameters<typeof SavedViews>[0]> = {}) =>
  renderToStaticMarkup(
    <SavedViews
      views={[
        { view: { name: "All", query: "" }, count: 34, builtIn: true },
        { view: { name: "Public sites", query: "q=example" }, count: 9, builtIn: false },
      ]}
      current="q=example"
      saving={false}
      error={null}
      onPick={() => {}}
      onSave={() => {}}
      onRemove={() => {}}
      {...over}
    />,
  )

// The opening tag of the button whose text starts with label.
const button = (html: string, label: string) => html.match(new RegExp(`<button[^>]*>(?=(?:<span[^>]*>)?${label}[< ])`))?.[0] ?? ""

describe("filter bar", () => {
  it("chips carry aria-pressed", () => {
    const html = bar({ chips: ["down"] })
    expect(button(html, "Down")).toContain('aria-pressed="true"')
    expect(button(html, "Up")).toContain('aria-pressed="false"')
  })
  it("the chip divider shows from sm up, below it only the gap", () => {
    const html = bar({})
    expect(html).toMatch(/aria-label="origin" class="[^"]*sm:ml-2 sm:border-l [^"]*sm:pl-2/)
    expect(html).not.toMatch(/aria-label="origin" class="(?:[^"]* )?(?:ml-2|border-l|pl-2)[ "]/)
    expect(html).toContain("max-sm:gap-x-2")
  })
  it("phone disclosure shows the active picker count", () => {
    expect(bar({ node: "host1", folder: 2 })).toMatch(/>Filters <span[^>]*>2<\/span>/)
    expect(bar({})).toMatch(/>Filters<\/button>/)
  })
  it("folder picker lists the tree indented, then Not in a folder", () => {
    const select = bar({}).match(/<select[^>]*aria-label="Folder".*?<\/select>/)?.[0] ?? ""
    const labels = [...select.matchAll(/<option[^>]*>([^<]*)<\/option>/g)].map((m) => m[1])
    expect(labels).toEqual(["Folder", "Infrastructure", "\u00a0\u00a0Remote access", "Not in a folder"])
  })
  it("shows the search and the tree switch", () => {
    const html = bar({ q: "host", tree: "node" })
    expect(html).toContain('type="search"')
    expect(html).toContain('value="host"')
    expect(button(html, "Node")).toContain('aria-pressed="true"')
    expect(button(html, "Folder")).toContain('aria-pressed="false"')
  })
  it("stays usable for a viewer", () => {
    const html = renderToStaticMarkup(
      <ReadOnlyProvider value={true}>
        <FilterBar model={model} items={[]} folders={folders} state={EMPTY_FILTER} onChange={() => {}} placeholder="Search" />
      </ReadOnlyProvider>,
    )
    expect(html).toContain('type="search"')
    expect(html).toContain('aria-label="Folder"')
    expect(html).toContain("<select")
  })
  it("keeps a picked value the items do not offer", () => {
    expect(bar({ node: "host2" })).toContain('<option value="host2" selected="">host2</option>')
  })
})

describe("saved views", () => {
  it("saved views show counts and mark the current one", () => {
    const html = views()
    expect(button(html, "All")).toContain('aria-pressed="false"')
    expect(button(html, "Public sites")).toContain('aria-pressed="true"')
    expect(html).toMatch(/font-mono[^>]*>34</)
    expect(html).toMatch(/font-mono[^>]*>9</)
  })
  it("built-in views have no remove button", () => {
    const html = views()
    expect(html).not.toContain('aria-label="Remove view All"')
    expect(html).toContain('aria-label="Remove view Public sites"')
  })
  it("saving shows the thinking orb", () => {
    expect(views()).not.toContain('data-state="thinking"')
    expect(views({ saving: true })).toContain('data-state="thinking"')
    expect(views({ saving: true })).toContain('aria-label="Saving"')
  })
  it("shows the error", () => {
    expect(views({ error: "You can keep 30 views; remove one first" })).toMatch(/role="alert"[^>]*text-blaze[^>]*>You can keep 30 views/)
  })
})
