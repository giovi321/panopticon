import type { ReactNode } from "react"
import { cn } from "@/lib/utils"

// CardPlate is the sheet-white plate with a 40 px header that card types use
// when they are not a section of their own (the stat tile, the estate stack
// light): the name, a short count and at most one link out.
export function CardPlate({
  headingId,
  title,
  count,
  link,
  className,
  wrapHead,
  children,
}: {
  headingId: string
  title: string
  count?: ReactNode
  link?: { href: string; label: string }
  className?: string
  // wrapHead lets the count drop to a second line, whole, instead of being cut.
  wrapHead?: boolean
  children: ReactNode
}) {
  return (
    <section aria-labelledby={headingId} className={cn("card-plate flex h-full min-w-0 flex-col border border-rule-strong bg-surface", className)}>
      <div className={cn("card-plate-head flex shrink-0 items-baseline gap-x-2 border-b border-rule px-3 pt-2.5", wrapHead ? "min-h-10 flex-wrap pb-1.5" : "h-10")}>
        <h2 id={headingId} className="truncate text-[0.9375rem] font-bold">
          {title}
        </h2>
        {count && (
          <span className={cn("text-xs text-ink-2", wrapHead ? "shrink-0" : "truncate")} title={typeof count === "string" ? count : undefined}>
            {count}
          </span>
        )}
        {link && (
          <a href={link.href} className="ml-auto shrink-0 text-xs font-semibold text-ink underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
            {link.label}
          </a>
        )}
      </div>
      <div className="min-h-0 flex-1 px-3 py-2.5">{children}</div>
    </section>
  )
}
