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
  keyOf,
  timeOf,
  tone,
  rowTone,
}: {
  rows: T[]
  refOf: (t: T) => string
  renderItem: (t: T) => ReactNode // the item as in the tree, compact
  pathOf: (t: T) => string[] // [] means Not in a folder
  keyOf?: (t: T) => string // on a phone it follows the path, not the item
  timeOf: (t: T) => string // parts joined by " · "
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
        {rows.map((t) => {
          const path = pathOf(t).join(" › ") || "Not in a folder"
          const key = keyOf?.(t)
          // On a phone the first part of the time stays beside the item.
          const [time, ...more] = timeOf(t).split(" · ")
          return (
            <li
              key={refOf(t)}
              className={cn(
                "grid min-h-10 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-0.5 border-t border-rule px-3 py-1.5 text-sm sm:flex sm:flex-wrap sm:gap-x-4 sm:gap-y-1",
                rowTone(t) === "blaze" && "bg-blaze-wash",
              )}
            >
              {/* Clipped on a phone, so a long name never runs into the time. The padding keeps the focus ring whole. */}
              <div className="min-w-0 max-sm:-m-1 max-sm:overflow-hidden max-sm:p-1">{renderItem(t)}</div>
              <span className="text-xs text-ink-3 max-sm:col-span-2 max-sm:row-start-2 max-sm:truncate" title={[path, key, ...more].filter(Boolean).join(" · ")}>
                {path}
                {key && (
                  <span className="sm:hidden">
                    {" · "}
                    <span className="font-mono">{key}</span>
                  </span>
                )}
                {more.length > 0 && <span className="sm:hidden"> · {more.join(" · ")}</span>}
              </span>
              <span className="max-sm:col-start-2 max-sm:row-start-1 max-sm:whitespace-nowrap tabular ml-auto text-right font-mono font-semibold text-ink">
                {time}
                {more.length > 0 && <span className="max-sm:hidden"> · {more.join(" · ")}</span>}
              </span>
            </li>
          )
        })}
      </ul>
    </section>
  )
}
