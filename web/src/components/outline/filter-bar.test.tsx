import { describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import type { ReactNode } from "react"
import { FilterBar } from "@/components/outline/filter-bar"
import { ReadOnlyProvider } from "@/components/read-only"
import { SavedViews } from "@/components/outline/saved-views"
import type { Folder } from "@/lib/folders"
import { EMPTY_FILTER, type FilterState, type ScreenModel } from "@/lib/outline"

// The server renders no menu content, so the picker menus render open here.
vi.mock("@/components/ui/dropdown-menu", () => {
  type P = { children?: ReactNode; value?: string; style?: { paddingLeft?: string } }
  return {
    DropdownMenu: ({ children }: P) => <>{children}</>,
    DropdownMenuTrigger: ({ children }: P) => <>{children}</>,
    DropdownMenuContent: ({ children }: P) => <ul>{children}</ul>,
    DropdownMenuRadioGroup: ({ children, value }: P) => <div data-value={value}>{children}</div>,
    DropdownMenuRadioItem: ({ children, value, style }: P) => (
      <li data-value={value} data-indent={style?.paddingLeft}>
        {children}
      </li>
    ),
  }
})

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

// The text of each picker trigger, and its opening tag.
const triggers = (html: string) =>
  [...html.matchAll(/(<button[^>]*>)<span class="truncate">([^<]*)<\/span><svg[^>]*chevron-down/g)].map((m) => ({ tag: m[1], text: m[2] }))
// The menu under the trigger of the nth picker.
const menu = (html: string, n: number) => html.match(/<ul>.*?<\/ul>/g)?.[n] ?? ""
const items = (html: string) => [...html.matchAll(/<li[^>]*>([^<]*)<\/li>/g)].map((m) => m[1])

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
  it("phone disclosure counts chips, pickers and folder", () => {
    expect(bar({ chips: ["down", "map"], node: "host1", folder: 2 })).toMatch(/>Filters <span[^>]*>4<\/span>/)
    expect(bar({ chips: ["down"] })).toMatch(/>Filters <span[^>]*>1<\/span>/)
    expect(bar({})).toMatch(/>Filters<\/button>/)
  })
  it("phone disclosure holds the chips and the pickers, and from sm up is no box of its own", () => {
    const html = bar({})
    const at = html.indexOf("data-disclosure")
    expect(html).toMatch(/data-disclosure="true" class="[^"]*sm:contents[^"]* hidden"/)
    expect(html.indexOf('aria-label="state"')).toBeGreaterThan(at)
    expect(html.indexOf("chevron-down")).toBeGreaterThan(at)
    expect(html.indexOf('aria-label="Tree by"')).toBeGreaterThan(html.indexOf("chevron-down"))
    expect(html.indexOf(">Filters</button>")).toBeLessThan(at)
  })
  it("pickers are chips, unset ones by their label", () => {
    const t = triggers(bar({}))
    expect(t.map((x) => x.text)).toEqual(["Node", "Type", "Folder"])
    for (const { tag } of t) {
      expect(tag).toContain("h-7")
      expect(tag).toContain("border-rule-strong")
      expect(tag).not.toContain("data-set")
      expect(tag).not.toMatch(/ bg-ink[ "]/)
    }
    expect(bar({})).not.toContain("<select")
  })
  it("a set picker is pressed and says its value", () => {
    const t = triggers(bar({ node: "host1", folder: 2 }))
    expect(t.map((x) => x.text)).toEqual(["Node: host1", "Type", "Folder: Remote access"])
    expect(t[0].tag).toContain('data-set="true"')
    expect(t[0].tag).toMatch(/ bg-ink /)
    expect(t[1].tag).not.toContain("data-set")
    expect(triggers(bar({ folder: "none" }))[2].text).toBe("Folder: Not in a folder")
  })
  it("folder picker lists the tree indented, then Not in a folder", () => {
    const folder = menu(bar({}), 2)
    expect(items(folder)).toEqual(["Any", "Infrastructure", "Remote access", "Not in a folder"])
    expect(folder).toContain('data-value="2" data-indent="1.5rem">Remote access')
  })
  it("shows the search and the tree switch", () => {
    const html = bar({ q: "host", tree: "node" })
    expect(html).toContain('type="search"')
    expect(html).toContain('value="host"')
    const tree = html.slice(html.indexOf('aria-label="Tree by"'))
    expect(button(tree, "Node")).toContain('aria-pressed="true"')
    expect(button(tree, "Folder")).toContain('aria-pressed="false"')
  })
  it("gives the search its own line on a phone", () => {
    const html = bar({})
    const box = html.slice(0, html.indexOf('type="search"'))
    expect(box).toContain("grow basis-[calc(100%-7rem)]")
    expect(box).not.toContain("flex-1")
  })
  it("stays usable for a viewer", () => {
    const html = renderToStaticMarkup(
      <ReadOnlyProvider value={true}>
        <FilterBar model={model} items={[]} folders={folders} state={EMPTY_FILTER} onChange={() => {}} placeholder="Search" />
      </ReadOnlyProvider>,
    )
    expect(html).toContain('type="search"')
    expect(triggers(html).map((x) => x.text)).toEqual(["Node", "Type", "Folder"])
    expect(html).not.toContain("not set")
  })
  it("keeps a picked value the items do not offer", () => {
    const html = bar({ node: "host2" })
    expect(triggers(html)[0].text).toBe("Node: host2")
    expect(items(menu(html, 0))).toEqual(["Any", "host1", "host2"])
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
  it("the views are one sideways line on a phone, with Save this view last", () => {
    const html = views()
    expect(html).toMatch(/class="[^"]*max-sm:flex-nowrap max-sm:overflow-x-auto[^"]*max-sm:\*:shrink-0/)
    expect(html.lastIndexOf("<button")).toBe(html.lastIndexOf("<button", html.indexOf(">Save this view<")))
  })
  it("the phone line hides its scrollbar and fades at the right edge", () => {
    const html = views()
    expect(html).toContain("max-sm:[scrollbar-width:none]")
    expect(html).toContain("max-sm:[&amp;::-webkit-scrollbar]:hidden")
    expect(html).toContain("max-sm:[mask-image:linear-gradient(to_right,black_calc(100%-2rem),transparent)]")
    expect(html).toContain("max-sm:pr-8") // the last chip scrolls clear of the fade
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
