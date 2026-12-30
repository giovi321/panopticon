// The outline of the Checks and Rules screens: folder or group rows that open in
// place, with the screen's own item rows under them. It holds no open state,
// selection or folders of its own.

import { Children, cloneElement, isValidElement, useRef, useState, type DragEvent, type ReactElement, type ReactNode } from "react"
import { ChevronDown, ChevronRight } from "lucide-react"
import { ThinkingOrb } from "@/components/thinking-orb"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { canDrop, decodeDrag, DRAG_TYPE, encodeDrag, type DragPayload } from "@/lib/drag"
import type { Folder } from "@/lib/folders"
import type { Group, Outline, ScreenModel, Tone } from "@/lib/outline"
import { cn } from "@/lib/utils"

export type OutlineCtx = { depth: number; indent: number } // indent = 12 + 24 * depth px

const indentOf = (depth: number) => 12 + 24 * depth

const TONE: Record<Tone, string> = { blaze: "font-bold text-blaze", ochre: "font-bold text-ochre", ink2: "text-ink-2" }

type RowProps = { children?: ReactNode; className?: string }

export function OutlineTable<T>({
  model,
  outline,
  open,
  onToggle,
  head,
  columns,
  renderItem,
  folderMenu,
  busyKey,
  selection,
  drag,
  emptyText,
  filtered,
  onClearFilters,
}: {
  model: ScreenModel<T>
  outline: Outline<T>
  open: Set<string>
  onToggle: (key: string) => void
  head: ReactNode // the header cells
  columns: number // how many, without the checkbox column
  // A <TableRow> itself, not a component around one: the table adds the checkbox
  // cell, the drag handlers and the orb to it.
  renderItem: (t: T, ctx: OutlineCtx) => ReactNode
  folderMenu?: (g: Group<T>) => ReactNode // admin only, Folder tree only
  busyKey?: string | null // group key or item ref with a write in flight
  // admin, Folder tree; labelOf names an item in its checkbox label
  selection?: { selected: Set<string>; onSelect: (ref: string, on: boolean) => void; labelOf?: (ref: string) => string }
  drag?: {
    folders: Folder[] // all of them, filtered out or not
    onDropItems: (refs: string[], folderId: number | null) => void
    onDropFolder: (id: number, parentId: number | null) => void
  }
  emptyText: string
  filtered: boolean // a filter is set: only then does an empty body say emptyText
  onClearFilters: () => void
}) {
  // The group the user last opened: only the rows under it animate in.
  const [opened, setOpened] = useState<string | null>(null)
  const [over, setOver] = useState<string | null>(null) // the drop target under the pointer
  // The payload in flight: a browser hides the data of a drag until the drop.
  const dragged = useRef<DragPayload | null>(null)
  const span = columns + (selection ? 1 : 0)
  const orb = <ThinkingOrb state="thinking" size={16} className="ml-2 align-middle" label="Working" />

  const start = (payload: DragPayload) => (e: DragEvent) => {
    e.dataTransfer.effectAllowed = "move"
    e.dataTransfer.setData(DRAG_TYPE, encodeDrag(payload))
    dragged.current = payload
  }

  const end = () => {
    dragged.current = null
    setOver(null)
  }

  const dropTarget = (key: string, folderId: number | null) => ({
    onDragOver: (e: DragEvent) => {
      const p = dragged.current
      if (!e.dataTransfer.types.includes(DRAG_TYPE) || !p || !canDrop(p, folderId, drag!.folders)) return
      e.preventDefault()
      setOver(key)
    },
    onDragLeave: (e: DragEvent) => {
      // Moving between the cells of one row is not leaving it.
      if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setOver(null)
    },
    onDrop: (e: DragEvent) => {
      e.preventDefault()
      setOver(null)
      const p = decodeDrag(e.dataTransfer.getData(DRAG_TYPE))
      if (!p || !canDrop(p, folderId, drag!.folders)) return
      if (p.kind === "items") drag!.onDropItems(p.refs, folderId)
      else drag!.onDropFolder(p.id, folderId)
    },
  })

  const itemRow = (t: T, depth: number, entering: boolean): ReactNode => {
    const ref = model.ref(t)
    const row = renderItem(t, { depth, indent: indentOf(depth) })
    if (!isValidElement(row)) return row
    const props = row.props as RowProps
    const cells = Children.toArray(props.children)
    if (busyKey === ref && isValidElement(cells[0])) {
      const first = cells[0] as ReactElement<RowProps>
      cells[0] = cloneElement(first, undefined, first.props.children, orb)
    }
    if (selection)
      cells.unshift(
        <TableCell key="select" className="w-10">
          <Checkbox aria-label={`Select ${selection.labelOf?.(ref) ?? ref}`} checked={selection.selected.has(ref)} onCheckedChange={(on) => selection.onSelect(ref, on)} />
        </TableCell>,
      )
    // Dragging a ticked item moves every ticked item.
    const refs = selection?.selected.has(ref) ? [...selection.selected] : [ref]
    return cloneElement(
      row as ReactElement<Record<string, unknown>>,
      {
        key: `item:${ref}`,
        "aria-level": depth + 1,
        "aria-selected": selection ? selection.selected.has(ref) : undefined,
        className: cn(props.className, entering && "outline-enter"),
        ...(drag && { draggable: true, onDragStart: start({ kind: "items", refs }), onDragEnd: end }),
      },
      ...cells,
    )
  }

  const groupRows = (g: Group<T>, entering: boolean): ReactNode[] => {
    const isOpen = open.has(g.key)
    const id = g.folder?.id ?? null
    const Caret = isOpen ? ChevronDown : ChevronRight
    const inner = entering || opened === g.key
    const rows: ReactNode[] = [
      <TableRow
        key={`group:${g.key}`}
        aria-level={g.depth + 1}
        aria-expanded={isOpen}
        className={cn(entering && "outline-enter", over === g.key && "outline-2 -outline-offset-2 outline-ink")}
        {...(drag && g.folder && { draggable: true, onDragStart: start({ kind: "folder", id: g.folder.id }), onDragEnd: end })}
        {...(drag && (g.folder || g.key === "none") && dropTarget(g.key, id))}
      >
        {selection && <TableCell className="w-10" />}
        <TableCell colSpan={columns} className="h-10" style={{ paddingLeft: indentOf(g.depth) }}>
          <div className="flex items-center gap-2 max-sm:[contain:inline-size]">
            <button
              type="button"
              aria-label={`${isOpen ? "Close" : "Open"} ${g.label}`}
              onClick={() => {
                setOpened(isOpen ? null : g.key)
                onToggle(g.key)
              }}
              className={cn(
                "flex min-w-0 items-center gap-1.5 rounded-sm text-left",
                g.key === "none" ? "font-semibold text-ink-2" : "font-bold",
              )}
            >
              <Caret aria-hidden className="size-4 shrink-0 text-ink-2" />
              <span className="min-w-0 max-sm:line-clamp-2 max-sm:[overflow-wrap:anywhere] sm:break-words" title={g.label}>
                {g.label}
              </span>
            </button>
            {g.folder && folderMenu?.(g)}
            {busyKey === g.key && orb}
            <span className="tabular ml-auto whitespace-nowrap pl-2 font-mono">
              {g.rollup.word && (
                <>
                  <span className={TONE[g.rollup.tone]}>{g.rollup.word}</span> ·{" "}
                </>
              )}
              {g.folder && g.rollup.total === 0 ? <span className="text-ink-3">empty</span> : g.rollup.total}
            </span>
          </div>
        </TableCell>
      </TableRow>,
    ]
    if (!isOpen) return rows
    for (const sub of g.groups) rows.push(...groupRows(sub, inner))
    rows.push(...g.items.map((t) => itemRow(t, g.depth + 1, inner)))
    if (g.folder && g.groups.length === 0 && g.items.length === 0)
      rows.push(
        <TableRow key={`empty:${g.key}`} aria-level={g.depth + 2} className={cn(inner && "outline-enter")}>
          {selection && <TableCell className="w-10" />}
          <TableCell colSpan={columns} className="h-10 text-ink-3" style={{ paddingLeft: indentOf(g.depth + 1) }}>
            Empty folder
          </TableCell>
        </TableRow>,
      )
    return rows
  }

  const body = outline.flat ? outline.flat.map((t) => itemRow(t, 0, false)) : outline.groups.flatMap((g) => groupRows(g, false))

  return (
    <div className="rounded-sm border border-rule-strong bg-surface">
      <Table role="treegrid">
        <TableHeader>
          <TableRow>
            {selection && (
              <TableHead className="w-10">
                <span className="sr-only">Select</span>
              </TableHead>
            )}
            {head}
          </TableRow>
        </TableHeader>
        <TableBody>
          {body.length > 0 || !filtered ? (
            body
          ) : (
            <TableRow>
              <TableCell colSpan={span} className="h-10">
                <div className="flex flex-wrap items-center gap-3 text-ink-2">
                  {emptyText}
                  <Button type="button" variant="outline" size="sm" onClick={onClearFilters}>
                    Clear filters
                  </Button>
                </div>
              </TableCell>
            </TableRow>
          )}
        </TableBody>
      </Table>
    </div>
  )
}
