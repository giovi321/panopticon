import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent, type PointerEvent, type ReactNode } from "react"
import { Copy, GripVertical, MoreHorizontal, SlidersHorizontal, Trash2 } from "lucide-react"
import { Button } from "@/components/ui/button"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { COLUMNS, GAP_X_PX, GAP_Y_PX, ROW_PX, moveTo, resizeTo, rowsUsed, step, type Card, type SizeLimits } from "@/lib/dashboard"
import { cn } from "@/lib/utils"
import { cardType, titleOf, type DashboardData } from "@/dashboard/registry"
import { CardBody } from "@/dashboard/view"

const PITCH_Y = ROW_PX + GAP_Y_PX

export function limitsOf(card: Card): SizeLimits {
  const t = cardType(card.type)
  return t ? { min: t.size.min, maxH: t.size.maxH } : { min: { w: 1, h: 1 }, maxH: 40 }
}

export const cellStyle = (c: Card) => ({ "--x": c.x + 1, "--y": c.y + 1, "--w": c.w, "--h": c.h }) as CSSProperties

type Drag = {
  id: string
  kind: "move" | "resize"
  origin: Card[]
  preview: Card[]
  grabX: number
  grabY: number
  // Floating plate of a move, in px from the grid's top left.
  left: number
  top: number
  width: number
  height: number
}

const ARROWS: Record<string, "up" | "down" | "left" | "right"> = { ArrowUp: "up", ArrowDown: "down", ArrowLeft: "left", ArrowRight: "right" }

// EditGrid is the wide edit mode: cards on the 12-column grid, moved by the
// grip (pointer, or Space and the arrow keys) and resized from the corner
// (pointer, or the arrow keys on the handle). Other cards make room as the
// card moves; nothing is saved until Done.
export function EditGrid({
  cards,
  data,
  onChange,
  onSettings,
  onRemove,
  onDuplicate,
  announce,
}: {
  cards: Card[]
  data: DashboardData
  onChange: (cards: Card[]) => void
  onSettings: (id: string) => void
  onRemove: (id: string) => void
  onDuplicate: (id: string) => void
  announce: (msg: string) => void
}) {
  const grid = useRef<HTMLDivElement>(null)
  const [drag, setDrag] = useState<Drag | null>(null)
  const [lifted, setLifted] = useState<{ id: string; origin: Card[] } | null>(null)
  // The DOM order stays as it was when editing started, so moving a card
  // does not move its element and focus stays on the grip.
  const order = useRef<string[]>([])
  for (const c of cards) if (!order.current.includes(c.id)) order.current.push(c.id)
  const shown = drag ? drag.preview : cards
  const byId = new Map(shown.map((c) => [c.id, c]))
  const domCards = order.current.map((id) => byId.get(id)).filter((c): c is Card => !!c)
  const rows = rowsUsed(shown) + 4

  const pitchX = () => {
    const w = grid.current?.getBoundingClientRect().width ?? 1200
    return (w - (COLUMNS - 1) * GAP_X_PX) / COLUMNS + GAP_X_PX
  }

  const where = (c: Card) => `column ${c.x + 1}, row ${c.y + 1}`
  const sizeWords = (c: Card) => `${c.w} columns by ${c.h} rows`

  // Keep focus on the grip that moved.
  const refocus = useRef<string | null>(null)
  useLayoutEffect(() => {
    if (!refocus.current) return
    grid.current?.querySelector<HTMLElement>(refocus.current)?.focus()
    refocus.current = null
  })

  const startMove = (e: PointerEvent<HTMLButtonElement>, card: Card) => {
    if (e.button !== 0 || !grid.current) return
    e.preventDefault()
    const cell = e.currentTarget.closest<HTMLElement>(".dash-cell")!.getBoundingClientRect()
    const g = grid.current.getBoundingClientRect()
    setDrag({
      id: card.id,
      kind: "move",
      origin: cards,
      preview: cards,
      grabX: e.clientX - cell.left,
      grabY: e.clientY - cell.top,
      left: cell.left - g.left,
      top: cell.top - g.top,
      width: cell.width,
      height: cell.height,
    })
  }

  const startResize = (e: PointerEvent<HTMLButtonElement>, card: Card) => {
    if (e.button !== 0 || !grid.current) return
    e.preventDefault()
    setDrag({ id: card.id, kind: "resize", origin: cards, preview: cards, grabX: 0, grabY: 0, left: 0, top: 0, width: 0, height: 0 })
  }

  const onPointerMove = (e: { clientX: number; clientY: number }) => {
    if (!drag || !grid.current) return
    const g = grid.current.getBoundingClientRect()
    const px = pitchX()
    if (e.clientY > window.innerHeight - 48) window.scrollBy(0, 16)
    else if (e.clientY < 72) window.scrollBy(0, -16)
    const card = drag.origin.find((c) => c.id === drag.id)!
    if (drag.kind === "move") {
      const left = e.clientX - g.left - drag.grabX
      const top = e.clientY - g.top - drag.grabY
      setDrag({ ...drag, left, top, preview: moveTo(drag.origin, drag.id, left / px, top / PITCH_Y) })
    } else {
      const w = (e.clientX - g.left - card.x * px + GAP_X_PX) / px
      const h = (e.clientY - g.top - card.y * PITCH_Y + GAP_Y_PX) / PITCH_Y
      setDrag({ ...drag, preview: resizeTo(drag.origin, drag.id, w, h, limitsOf(card)) })
    }
  }

  const endDrag = () => {
    if (!drag) return
    const c = drag.preview.find((k) => k.id === drag.id)!
    onChange(drag.preview)
    announce(drag.kind === "move" ? `${titleOf(c)} moved to ${where(c)}` : `${titleOf(c)} is ${sizeWords(c)}`)
    setDrag(null)
  }

  const onGripKey = (e: KeyboardEvent<HTMLButtonElement>, card: Card) => {
    const isLifted = lifted?.id === card.id
    if (e.key === " " || e.key === "Enter") {
      e.preventDefault()
      if (isLifted) {
        setLifted(null)
        announce(`${titleOf(card)} dropped at ${where(card)}`)
      } else {
        setLifted({ id: card.id, origin: cards })
        announce(`${titleOf(card)} lifted at ${where(card)}. Arrow keys move it, Space drops it, Escape puts it back.`)
      }
      return
    }
    if (!isLifted) return
    if (e.key === "Escape") {
      e.preventDefault()
      onChange(lifted.origin)
      setLifted(null)
      refocus.current = `[data-grip="${card.id}"]`
      announce(`${titleOf(card)} put back`)
      return
    }
    const dir = ARROWS[e.key]
    if (!dir) return
    e.preventDefault()
    const next = step(cards, card.id, dir)
    const moved = next.find((c) => c.id === card.id)!
    onChange(next)
    refocus.current = `[data-grip="${card.id}"]`
    announce(`${where(moved)}`)
  }

  const onResizeKey = (e: KeyboardEvent<HTMLButtonElement>, card: Card) => {
    const dir = ARROWS[e.key]
    if (!dir) return
    e.preventDefault()
    const dw = dir === "right" ? 1 : dir === "left" ? -1 : 0
    const dh = dir === "down" ? 1 : dir === "up" ? -1 : 0
    const next = resizeTo(cards, card.id, card.w + dw, card.h + dh, limitsOf(card))
    const c = next.find((k) => k.id === card.id)!
    onChange(next)
    refocus.current = `[data-resize="${card.id}"]`
    announce(sizeWords(c))
  }

  // While a pointer drag runs, the window takes the pointer: the grip that
  // started a move is replaced by the drop target, so it cannot.
  const live = useRef({ onPointerMove, endDrag })
  live.current = { onPointerMove, endDrag }
  const dragging = drag !== null
  useEffect(() => {
    if (!dragging) return
    const move = (e: globalThis.PointerEvent) => live.current.onPointerMove(e)
    const up = () => live.current.endDrag()
    const cancel = () => setDrag(null)
    const key = (e: globalThis.KeyboardEvent) => e.key === "Escape" && setDrag(null)
    window.addEventListener("pointermove", move)
    window.addEventListener("pointerup", up)
    window.addEventListener("pointercancel", cancel)
    window.addEventListener("keydown", key)
    return () => {
      window.removeEventListener("pointermove", move)
      window.removeEventListener("pointerup", up)
      window.removeEventListener("pointercancel", cancel)
      window.removeEventListener("keydown", key)
    }
  }, [dragging])

  // A lifted card drops when focus leaves its grip.
  useEffect(() => {
    if (!lifted) return
    const el = grid.current?.querySelector(`[data-grip="${lifted.id}"]`)
    const out = () => setLifted(null)
    el?.addEventListener("blur", out)
    return () => el?.removeEventListener("blur", out)
  }, [lifted])

  const moving = drag?.kind === "move" ? drag.origin.find((c) => c.id === drag.id) : undefined

  return (
    <div
      ref={grid}
      className="dash-grid"
      data-mode="edit"
      style={{ minHeight: rows * PITCH_Y - GAP_Y_PX }}
      aria-label="Dashboard cards"
      role="group"
    >
      {Array.from({ length: COLUMNS }, (_, i) => (
        <span key={i} className="dash-guide" aria-hidden style={{ gridColumn: i + 1, gridRow: `1 / span ${rows}` }} />
      ))}
      {domCards.map((c) =>
        drag?.kind === "move" && c.id === drag.id ? (
          <div key={c.id} className="dash-cell dash-drop" style={cellStyle(c)} aria-hidden>
            <span>Drop here</span>
          </div>
        ) : (
          <EditCard
            key={c.id}
            card={c}
            data={data}
            lifted={lifted?.id === c.id}
            resizing={drag?.kind === "resize" && drag.id === c.id}
            onGripDown={(e) => startMove(e, c)}
            onResizeDown={(e) => startResize(e, c)}
            onGripKey={(e) => onGripKey(e, c)}
            onResizeKey={(e) => onResizeKey(e, c)}
            onSettings={() => onSettings(c.id)}
            onRemove={() => onRemove(c.id)}
            onDuplicate={() => onDuplicate(c.id)}
          />
        ),
      )}
      {drag?.kind === "move" && moving && (
        <div className="dash-float" style={{ left: drag.left, top: drag.top, width: drag.width, height: drag.height }} aria-hidden>
          <EditPlate card={moving} data={data} />
        </div>
      )}
    </div>
  )
}

function EditPlate({ card, data, header }: { card: Card; data: DashboardData; header?: ReactNode }) {
  return (
    <>
      {header ?? (
        <div className="dash-edit-head">
          <GripVertical className="size-4 text-ink-2" aria-hidden />
          <span className="truncate font-bold">{titleOf(card)}</span>
        </div>
      )}
      <div className="dash-edit-body" inert data-card={card.id}>
        <CardBody card={card} data={data} />
      </div>
    </>
  )
}

function EditCard({
  card,
  data,
  lifted,
  resizing,
  onGripDown,
  onResizeDown,
  onGripKey,
  onResizeKey,
  onSettings,
  onRemove,
  onDuplicate,
}: {
  card: Card
  data: DashboardData
  lifted: boolean
  resizing: boolean
  onGripDown: (e: PointerEvent<HTMLButtonElement>) => void
  onResizeDown: (e: PointerEvent<HTMLButtonElement>) => void
  onGripKey: (e: KeyboardEvent<HTMLButtonElement>) => void
  onResizeKey: (e: KeyboardEvent<HTMLButtonElement>) => void
  onSettings: () => void
  onRemove: () => void
  onDuplicate: () => void
}) {
  const title = titleOf(card)
  const summary = cardType(card.type)?.summary?.(cardType(card.type)!.read(card.settings), data)
  const head = (
    <div className="dash-edit-head">
      <button
        type="button"
        className="dash-grip"
        data-grip={card.id}
        aria-pressed={lifted}
        aria-label={`Move ${title}`}
        aria-describedby="dash-grip-help"
        onPointerDown={onGripDown}
        onKeyDown={onGripKey}
      >
        <GripVertical className="size-4" aria-hidden />
      </button>
      <span className="min-w-0 truncate">
        <span className="font-bold">{title}</span>
        {summary && <span className="ml-2 text-xs text-ink-2">{summary}</span>}
      </span>
      <span className="ml-auto shrink-0 border border-rule-strong px-1.5 font-mono text-[0.6875rem] leading-[1.125rem] text-ink-2" aria-hidden>
        {card.w} × {card.h}
      </span>
      <Button type="button" variant="ghost" size="icon" className="size-7 shrink-0" onClick={onDuplicate} aria-label={`Duplicate ${title}`} title="Duplicate">
        <Copy aria-hidden />
      </Button>
      <Button type="button" variant="ghost" size="icon" className="size-7 shrink-0" onClick={onSettings} aria-label={`Settings of ${title}`}>
        <SlidersHorizontal aria-hidden />
      </Button>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button type="button" variant="ghost" size="icon" className="size-7 shrink-0" aria-label={`More for ${title}`}>
            <MoreHorizontal aria-hidden />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-44">
          <DropdownMenuItem onSelect={onSettings}>
            <SlidersHorizontal aria-hidden />
            Card settings
          </DropdownMenuItem>
          <DropdownMenuItem onSelect={onDuplicate}>
            <Copy aria-hidden />
            Duplicate
          </DropdownMenuItem>
          <DropdownMenuItem onSelect={onRemove} className="text-blaze focus:text-blaze">
            <Trash2 aria-hidden />
            Remove card
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  )
  return (
    <div className={cn("dash-cell dash-edit", lifted && "is-lifted", resizing && "is-resizing")} style={cellStyle(card)}>
      <EditPlate card={card} data={data} header={head} />
      {resizing && (
        <span className="dash-size-badge" aria-hidden>
          {card.w} × {card.h}
        </span>
      )}
      <button
        type="button"
        className="dash-resize"
        data-resize={card.id}
        aria-label={`Resize ${title}, ${card.w} columns by ${card.h} rows`}
        aria-describedby="dash-resize-help"
        onPointerDown={onResizeDown}
        onKeyDown={onResizeKey}
      />
    </div>
  )
}
