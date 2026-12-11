import { useCallback, useMemo, useState, type CSSProperties } from "react"
import { capPx, placeView, type Card } from "@/lib/dashboard"
import { cardType, type DashboardData } from "@/dashboard/registry"
import { CardBody } from "@/dashboard/view"
import { cellStyle } from "@/dashboard/edit-grid"
import { FoldCell } from "@/dashboard/fold"

const isFill = (c: Card) => (cardType(c.type)?.sizing ?? "fill") === "fill"

function Cell({
  card,
  data,
  top,
  expanded,
  onToggle,
  onExpand,
  onHeight,
}: {
  card: Card
  data: DashboardData
  top?: number
  expanded: boolean
  onToggle: (id: string) => void
  onExpand: (id: string) => void
  onHeight: (id: string, px: number) => void
}) {
  const fill = isFill(card)
  const cap = capPx(card.h)
  const style = { ...cellStyle(card) } as Record<string, string | number>
  if (top !== undefined) style["--top"] = `${top}px`
  if (fill) style.height = cap
  const height = useCallback((px: number) => onHeight(card.id, px), [onHeight, card.id])
  return (
    <div className="dash-cell" style={style as CSSProperties} data-narrow={card.w <= 3} data-card={card.id} data-sizing={fill ? "fill" : "content"}>
      {fill ? (
        <CardBody card={card} data={data} />
      ) : (
        <FoldCell cap={cap} expanded={expanded} onToggle={() => onToggle(card.id)} onExpand={() => onExpand(card.id)} onHeight={height}>
          <CardBody card={card} data={data} />
        </FoldCell>
      )}
    </div>
  )
}

export function ViewGrid({
  cards,
  data,
  wide,
  expanded,
  onToggle,
  onExpand,
}: {
  cards: Card[]
  data: DashboardData
  wide: boolean
  expanded: ReadonlySet<string>
  onToggle: (id: string) => void
  onExpand: (id: string) => void
}) {
  const [heights, setHeights] = useState<Record<string, number>>({})
  const onHeight = useCallback((id: string, px: number) => setHeights((h) => (h[id] === px ? h : { ...h, [id]: px })), [])
  const placed = useMemo(
    () => (wide ? placeView(cards, (c) => (isFill(c) ? capPx(c.h) : (heights[c.id] ?? capPx(c.h)))) : null),
    [wide, cards, heights],
  )
  const style = placed ? ({ "--board-h": `${placed.height}px` } as CSSProperties) : undefined
  return (
    <div className="dash-grid" data-mode="view" style={style}>
      {cards.map((c) => (
        <Cell
          key={c.id}
          card={c}
          data={data}
          top={placed?.tops[c.id]}
          expanded={expanded.has(c.id)}
          onToggle={onToggle}
          onExpand={onExpand}
          onHeight={onHeight}
        />
      ))}
    </div>
  )
}
