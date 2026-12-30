import type { ComponentProps, ReactNode } from "react"
import { describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { BulkBar } from "@/components/outline/bulk-bar"
import { deleteFolderText, FolderMenu } from "@/components/outline/folder-menu"
import { FolderPicker } from "@/components/outline/folder-picker"
import { MoveDialog } from "@/components/outline/move-dialog"
import type { Folder } from "@/lib/folders"

// The real menu content lives in a portal that a static render leaves out.
const content = vi.hoisted(() => ({ props: {} as Record<string, unknown> }))
vi.mock("@/components/ui/dropdown-menu", () => {
  const Pass = ({ children }: { children?: ReactNode }) => <>{children}</>
  const Content = ({ children, ...props }: { children?: ReactNode }) => {
    content.props = props
    return <>{children}</>
  }
  return { DropdownMenu: Pass, DropdownMenuTrigger: Pass, DropdownMenuContent: Content, DropdownMenuItem: Pass, DropdownMenuSeparator: () => null }
})

const folders: Folder[] = [
  { id: 1, parentId: null, name: "Infrastructure", position: 0 },
  { id: 2, parentId: 1, name: "Remote access", position: 0 },
  { id: 3, parentId: null, name: "Public sites", position: 0 },
]

const dialog = (over: Partial<ComponentProps<typeof MoveDialog>> = {}) =>
  renderToStaticMarkup(
    <MoveDialog
      open
      title="Move 3 checks"
      folders={folders}
      counts={{ 1: 11, 2: 3 }}
      moving={{ kind: "items", refs: ["host1/web"] }}
      busy={false}
      error={null}
      onMove={() => {}}
      onCreate={() => {}}
      onClose={() => {}}
      {...over}
    />,
  )

const buttons = (html: string) => html.match(/<button[\s>].*?<\/button>/g) ?? []
const button = (html: string, text: string) => buttons(html).find((b) => b.includes(text)) ?? ""
const disabled = / disabled=""/

describe("move dialog", () => {
  it("lists the tree with counts and Not in a folder", () => {
    const html = dialog()
    expect(html).toContain("Move 3 checks")
    expect(button(html, "Infrastructure")).toContain(">11<")
    expect(button(html, "Remote access")).toContain("padding-left:32px")
    expect(button(html, "Not in a folder")).not.toMatch(disabled)
    expect(html).not.toContain("Top level")
    expect(button(html, ">Move<")).toMatch(disabled) // nothing is chosen yet
    expect(html).toContain("New folder at the top level")
    expect(button(html, ">Create<")).toMatch(disabled)
  })
  it("moving a folder disables itself and its children", () => {
    const html = dialog({ moving: { kind: "folder", id: 1 } })
    expect(button(html, "Infrastructure")).toMatch(disabled)
    expect(button(html, "Infrastructure")).toContain("this folder")
    expect(button(html, "Remote access")).toMatch(disabled)
    expect(button(html, "Remote access")).toContain("inside this folder")
    expect(button(html, "Public sites")).not.toMatch(disabled)
  })
  it("moving a folder offers Top level", () => {
    const html = dialog({ moving: { kind: "folder", id: 2 } })
    expect(button(html, "Top level")).not.toMatch(disabled)
    expect(html).not.toContain("Not in a folder")
  })
  it("busy shows the orb beside Move", () => {
    expect(dialog()).not.toContain('data-state="thinking"')
    const html = dialog({ busy: true })
    expect(html).toMatch(/>Move<\/button><span[^>]*aria-label="Moving"[^>]*data-state="thinking"/)
    expect(button(html, "Public sites")).toMatch(disabled)
  })
  it("puts the error in blaze under the buttons", () => {
    const html = dialog({ error: "name already used" })
    expect(html).toMatch(/>Move<\/button><p role="alert"[^>]*text-blaze[^>]*>name already used</)
  })
  it("renders nothing while closed", () => {
    expect(dialog({ open: false })).toBe("")
  })
})

describe("deleteFolderText", () => {
  it("names the parent the contents move to", () => {
    expect(deleteFolderText(folders[1], folders)).toBe(
      'Delete "Remote access"? Its folders and items move to "Infrastructure". A folder with the same name there merges with it.',
    )
  })
  it("says top level and Not in a folder for a top-level folder", () => {
    expect(deleteFolderText(folders[0], folders)).toBe(
      'Delete "Infrastructure"? Its folders move to the top level and its items to Not in a folder. A folder with the same name there merges with it.',
    )
  })
})

const menu = (canNest: boolean) =>
  renderToStaticMarkup(
    <FolderMenu name="Infrastructure" canNest={canNest} onRename={() => {}} onNewInside={() => {}} onMove={() => {}} onDelete={() => {}} />,
  )

describe("FolderMenu", () => {
  it("passes onCloseAutoFocus to the menu content", () => {
    const onCloseAutoFocus = () => {}
    const none = () => {}
    renderToStaticMarkup(
      <FolderMenu name="Infrastructure" canNest onRename={none} onNewInside={none} onMove={none} onDelete={none} onCloseAutoFocus={onCloseAutoFocus} />,
    )
    expect(content.props.onCloseAutoFocus).toBe(onCloseAutoFocus)
  })
  it("has the four actions behind a named trigger", () => {
    const html = menu(true)
    expect(html).toContain('aria-label="Actions for folder Infrastructure"')
    for (const item of ["Rename", "New folder inside", "Move", "Delete"]) expect(html).toContain(item)
  })
  it("hides New folder inside at level 6", () => {
    const html = menu(false)
    expect(html).not.toContain("New folder inside")
    expect(html).toContain("Rename")
  })
})

describe("BulkBar", () => {
  it("says how many are selected", () => {
    const html = renderToStaticMarkup(<BulkBar count={3} onMove={() => {}} onClear={() => {}} />)
    expect(html).toContain("3 selected")
    expect(html).toContain("Move to folder")
    expect(html).toContain("Clear selection")
  })
})

describe("FolderPicker", () => {
  it("offers Not in a folder and the indented tree", () => {
    const html = renderToStaticMarkup(<FolderPicker id="folder" folders={folders} value={2} onChange={() => {}} />)
    expect(html).toContain('id="folder"')
    expect(html).toContain('<option value="">Not in a folder</option>')
    expect(html).toContain('<option value="2" selected="">\u00a0\u00a0Remote access</option>')
  })
})
