import { useLayoutEffect, useRef } from "react"
import { ArrowDown, ArrowUp, Plus, SlidersHorizontal, Trash2 } from "lucide-react"
import { Button } from "@/components/ui/button"
import { swap, type Card } from "@/lib/dashboard"
import { cardType, titleOf, type DashboardData } from "@/dashboard/registry"

// PhoneList is edit mode below 1024 px: the cards as an ordered list with
// move up, move down, settings and remove. A phone shows the cards in this
// order; moving one here also places the wide grid again in this order
// (decision 41.4: no separate phone order).
export function PhoneList({
  cards,
  data,
  onChange,
  onSettings,
  onRemove,
  onAdd,
  announce,
}: {
  cards: Card[]
  data: DashboardData
  onChange: (cards: Card[]) => void
  onSettings: (id: string) => void
  onRemove: (id: string) => void
  onAdd: () => void
  announce: (msg: string) => void
}) {
  const list = useRef<HTMLOListElement>(null)
  const refocus = useRef<string | null>(null)
  useLayoutEffect(() => {
    if (!refocus.current) return
    const el = list.current?.querySelector<HTMLButtonElement>(refocus.current)
    // At the end of the list the button is disabled: fall back to the other.
    if (el && !el.disabled) el.focus()
    else list.current?.querySelector<HTMLElement>(refocus.current.replace(/data-(up|down)/, (m) => (m === "data-up" ? "data-down" : "data-up")))?.focus()
    refocus.current = null
  })

  const move = (c: Card, i: number, dir: -1 | 1) => {
    onChange(swap(cards, c.id, dir))
    refocus.current = `[data-${dir < 0 ? "up" : "down"}="${c.id}"]`
    announce(`${titleOf(c)} is now ${i + dir + 1} of ${cards.length}`)
  }

  return (
    <div>
      <p className="mb-3 text-sm text-ink-2">Cards show in this order on a phone. Moving one also moves it on a wide screen.</p>
      <ol className="space-y-2" aria-label="Dashboard cards, in order">
        {cards.map((c, i) => {
          const t = cardType(c.type)
          const title = titleOf(c)
          return (
            <li key={c.id} className="flex min-h-14 items-center gap-1 border border-rule-strong bg-surface py-1.5 pr-1.5 pl-3">
              <span className="min-w-0 flex-1">
                <span className="block truncate font-semibold">{title}</span>
                <span className="block truncate text-xs text-ink-2">
                  {t?.summary?.(t.read(c.settings), data) ?? t?.label ?? c.type}
                  <span className="font-mono"> · {c.w} × {c.h}</span>
                </span>
              </span>
              <Button type="button" variant="ghost" size="icon" className="size-10" data-up={c.id} disabled={i === 0} onClick={() => move(c, i, -1)} aria-label={`Move ${title} up`}>
                <ArrowUp aria-hidden />
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                className="size-10"
                data-down={c.id}
                disabled={i === cards.length - 1}
                onClick={() => move(c, i, 1)}
                aria-label={`Move ${title} down`}
              >
                <ArrowDown aria-hidden />
              </Button>
              <Button type="button" variant="ghost" size="icon" className="size-10" onClick={() => onSettings(c.id)} aria-label={`Settings of ${title}`}>
                <SlidersHorizontal aria-hidden />
              </Button>
              <Button type="button" variant="ghost" size="icon" className="size-10 text-blaze hover:text-blaze" onClick={() => onRemove(c.id)} aria-label={`Remove ${title}`}>
                <Trash2 aria-hidden />
              </Button>
            </li>
          )
        })}
      </ol>
      {cards.length === 0 && <p className="border border-dashed border-rule-strong p-4 text-sm text-ink-2">No cards. Add one to start.</p>}
      <Button type="button" variant="outline" className="mt-3 w-full" onClick={onAdd}>
        <Plus aria-hidden />
        Add card
      </Button>
    </div>
  )
}
