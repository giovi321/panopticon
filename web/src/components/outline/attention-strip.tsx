// The sheet above the outline that lifts every item needing attention out of
// its folder, so that a closed folder hides nothing.

import type { ReactNode } from "react"
import type { Tone } from "@/lib/outline"
import { cn } from "@/lib/utils"

const BORDER: Record<Tone, string> = { blaze: "border-blaze", ochre: "border-ochre", ink2: "border-rule-strong" }

export function AttentionStrip<T>({
  rows,
  refOf,
  renderItem,
  pathOf,
  timeOf,
  tone,
  rowTone,
}: {
  rows: T[]
  refOf: (t: T) => string
  renderItem: (t: T) => ReactNode // the item as in the tree, compact
  pathOf: (t: T) => string[] // [] means Not in a folder
  timeOf: (t: T) => string
  tone: Tone // the worst of the rows: it colours the border
  rowTone: (t: T) => Tone // a blaze row takes the blaze wash
}) {
  if (rows.length === 0)
    return (
      <section aria-label="Needs attention" className="rounded-sm border border-rule-strong bg-surface px-3 py-2.5 text-sm text-ink-2">
        Nothing needs attention
      </section>
    )
  return (
    <section aria-label="Needs attention" className={cn("rounded-sm bg-surface border", BORDER[tone])}>
      <h2 className="flex items-baseline gap-2 px-3 pt-2 pb-1.5 text-xs font-bold text-ink">
        Needs attention <span className="tabular font-mono font-normal text-ink-2">{rows.length}</span>
      </h2>
      <ul>
        {rows.map((t) => (
          <li key={refOf(t)} className={cn("flex min-h-10 flex-wrap items-center gap-x-4 gap-y-1 border-t border-rule px-3 py-1.5 text-sm", rowTone(t) === "blaze" && "bg-blaze-wash")}>
            <div className="min-w-0">{renderItem(t)}</div>
            <span className="text-xs text-ink-3">{pathOf(t).join(" › ") || "Not in a folder"}</span>
            <span className="tabular ml-auto font-mono font-semibold text-ink">{timeOf(t)}</span>
          </li>
        ))}
      </ul>
    </section>
  )
}
