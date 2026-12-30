import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { AttentionStrip } from "@/components/outline/attention-strip"
import { OutlineTable } from "@/components/outline/outline-table"
import { TableCell, TableHead, TableRow } from "@/components/ui/table"
import type { FolderData } from "@/lib/folders"
import { buildOutline, EMPTY_FILTER, type FilterState, type ScreenModel, type Tone } from "@/lib/outline"

type Item = { node: string; down: boolean }

const model: ScreenModel<Item> = {
  screen: "checks",
  ref: (t) => t.node,
  state: (t) => (t.down ? "down" : "up"),
  rollup: [{ state: "down", tone: "blaze", word: (n) => `${n} down` }],
  quiet: "all up",
  opensFolder: (t) => t.down,
  needsAttention: (t) => t.down,
  searchText: (t) => [t.node],
  chips: [],
  pickers: [],
  groupings: [{ id: "folder", label: "Folder" }],
  compare: (a, b) => a.node.localeCompare(b.node),
}

const data: FolderData = {
  folders: [
    { id: 1, parentId: null, name: "Infrastructure", position: 0 },
    { id: 2, parentId: 1, name: "Remote access", position: 0 },
    { id: 3, parentId: null, name: "Spare", position: 0 },
  ],
  items: { host1: 2 },
}
const items: Item[] = [{ node: "host1", down: true }]

type Props = Parameters<typeof OutlineTable<Item>>[0]

const table = (open: string[], over: Partial<Props> = {}, state: Partial<FilterState> = {}) =>
  renderToStaticMarkup(
    <OutlineTable<Item>
      model={model}
      outline={buildOutline(model, items, data, { ...EMPTY_FILTER, ...state })}
      open={new Set(open)}
      onToggle={() => {}}
      head={<TableHead>Check</TableHead>}
      columns={1}
      renderItem={(t, ctx) => (
        <TableRow>
          <TableCell style={{ paddingLeft: ctx.indent }}>{t.node}</TableCell>
        </TableRow>
      )}
      emptyText="No check matches these filters"
      filtered={Object.keys(state).length > 0}
      onClearFilters={() => {}}
      {...over}
    />,
  )

const rows = (html: string) => html.match(/<tr[\s>].*?<\/tr>/g) ?? []
const row = (html: string, text: string) => rows(html).find((r) => r.includes(text)) ?? ""

describe("outline table", () => {
  it("closed folder row names its worst state", () => {
    const html = table([])
    const folder = row(html, "Infrastructure")
    expect(html).toContain('role="treegrid"')
    expect(folder).toContain('aria-expanded="false"')
    expect(folder).toContain('aria-level="1"')
    expect(folder).toContain('aria-label="Open Infrastructure"')
    expect(folder).toMatch(/text-blaze[^>]*>1 down</)
    expect(html).not.toContain("host1")
  })
  it("items are indented 24px per level", () => {
    const html = table(["f1", "f2"])
    expect(row(html, ">host1<")).toContain("padding-left:60px")
    expect(row(html, ">host1<")).toContain('aria-level="3"')
    expect(row(html, "Close Remote access")).toContain("padding-left:36px")
  })
  it("empty folder shows one quiet line", () => {
    expect(table([])).not.toContain("Empty folder")
    expect(table(["f3"]).match(/Empty folder/g)).toHaveLength(1)
  })
  it("an empty folder says empty in place of a count", () => {
    const html = table([])
    expect(row(html, "Open Spare")).toMatch(/<span class="text-ink-3">empty<\/span>/)
    expect(row(html, "Open Spare")).not.toMatch(/>0</)
    expect(row(html, "Open Infrastructure")).not.toContain(">empty<")
  })
  it("Not in a folder is quieter than a folder, and a long name takes two lines below sm", () => {
    const html = table([])
    expect(row(html, "Open Not in a folder")).toContain("font-semibold text-ink-2")
    expect(row(html, "Open Not in a folder")).not.toContain("font-bold")
    expect(row(html, "Open Infrastructure")).toContain("font-bold")
    expect(row(html, "Open Infrastructure")).toMatch(/class="min-w-0 max-sm:line-clamp-2 max-sm:\[overflow-wrap:anywhere\] sm:break-words" title="Infrastructure"/)
  })
  it("the checkbox is a drawn square with a check when ticked", () => {
    const selection = { selected: new Set(["host1"]), onSelect: () => {} }
    const ticked = row(table(["f1", "f2"], { selection }), ">host1<")
    expect(ticked).toContain("appearance-none")
    expect(ticked).toContain("border-rule-strong")
    expect(ticked).toContain("checked:bg-ink")
    expect(ticked).toContain("lucide-check")
    expect(row(table(["f1", "f2"], { selection: { ...selection, selected: new Set() } }), ">host1<")).not.toContain("lucide-check")
  })
  it("no match shows the clear button", () => {
    const html = table([], {}, { q: "nothing" })
    expect(html).toContain("No check matches these filters")
    expect(html).toContain("Clear filters")
    expect(table([])).not.toContain("Clear filters")
  })
  it("an empty list with no filter shows no statement or clear button", () => {
    const html = table([], { outline: buildOutline(model, [], null, EMPTY_FILTER) })
    expect(html).not.toContain("No check matches these filters")
    expect(html).not.toContain("Clear filters")
    expect(rows(html)).toHaveLength(1) // the header
  })
  it("viewer gets no folder menu or checkboxes", () => {
    const html = table(["f1", "f2", "none"])
    expect(html).not.toContain("Actions for folder")
    expect(html).not.toContain('type="checkbox"')
    expect(html).not.toContain('draggable="true"')
  })
  it("admin gets the menu, checkboxes and draggable rows", () => {
    const html = table(["f1", "f2", "none"], {
      folderMenu: (g) => <button aria-label={`Actions for folder ${g.label}`} />,
      selection: { selected: new Set(["host1"]), onSelect: () => {} },
      drag: { folders: data.folders, onDropItems: () => {}, onDropFolder: () => {} },
    })
    expect(row(html, "Close Infrastructure")).toContain('aria-label="Actions for folder Infrastructure"')
    expect(html).not.toContain("Actions for folder Not in a folder")
    expect(row(html, ">host1<")).toMatch(/type="checkbox"[^>]*checked=""/)
    expect(row(html, ">host1<")).toContain('draggable="true"')
    expect(row(html, "Close Infrastructure")).toContain('draggable="true"')
    expect(row(html, "Close Not in a folder")).not.toContain('draggable="true"')
  })
  it("labelOf names the checkbox, the ref without it", () => {
    const selection = { selected: new Set<string>(), onSelect: () => {} }
    expect(table(["f1", "f2"], { selection })).toContain('aria-label="Select host1"')
    expect(table(["f1", "f2"], { selection: { ...selection, labelOf: (ref) => `${ref} disk` } })).toContain('aria-label="Select host1 disk"')
  })
  it("busy group shows the orb", () => {
    const html = table(["f1"], { busyKey: "f2" })
    expect(row(html, "Remote access")).toContain('data-state="thinking"')
    expect(row(html, "Remote access")).toContain('aria-label="Working"')
    expect(row(html, "Close Infrastructure")).not.toContain('data-state="thinking"')
  })
  it("busy item shows the orb", () => {
    const busy = row(table(["f1", "f2"], { busyKey: "host1" }), ">host1<")
    expect(busy).toContain('data-state="thinking"')
    expect(busy).toContain('aria-label="Working"')
  })
})

const strip = (list: Item[], tone: Tone = "blaze") =>
  renderToStaticMarkup(
    <AttentionStrip<Item>
      rows={list}
      tone={tone}
      rowTone={(t) => (t.down ? "blaze" : "ink2")}
      refOf={(t) => t.node}
      renderItem={(t) => t.node}
      pathOf={(t) => (t.node === "host1" ? ["Infrastructure", "Remote access"] : [])}
      timeOf={() => "for 3 h"}
    />,
  )

describe("attention strip", () => {
  it("strip lists rows with path and time", () => {
    const html = strip([...items, { node: "host2", down: true }])
    expect(html).toContain("Needs attention")
    expect(html).toMatch(/font-mono[^>]*>2</)
    expect(html).toContain("Infrastructure › Remote access")
    expect(html).toContain("Not in a folder")
    expect(html).toContain("for 3 h")
    expect(html).toMatch(/<section[^>]*border border-blaze/)
    expect(html).not.toContain("border-l-")
  })
  it("the border follows the tone it is given", () => {
    const quiet = [{ node: "host2", down: false }]
    expect(strip(quiet, "ochre")).toMatch(/<section[^>]*border border-ochre/)
    expect(strip(quiet, "ink2")).toMatch(/<section[^>]*border border-rule-strong/)
    expect(strip(quiet, "ochre")).not.toContain("blaze")
  })
  it("a blaze row takes the blaze wash and the time leads in ink", () => {
    const html = strip([...items, { node: "host2", down: false }])
    const li = html.match(/<li[^>]*>/g)!
    expect(li[0]).toContain("bg-blaze-wash")
    expect(li[1]).not.toContain("bg-blaze-wash")
    expect(html).toMatch(/font-mono font-semibold text-ink"[^>]*>for 3 h</)
  })
  it("on a phone the item is clipped to its column, so it never runs into the time", () => {
    expect(strip(items)).toMatch(/<div class="min-w-0 max-sm:-m-1 max-sm:overflow-hidden max-sm:p-1">/)
  })
  it("empty strip is one quiet line", () => {
    const html = strip([])
    expect(html).toContain("Nothing needs attention")
    expect(html).not.toContain("blaze")
  })
})
