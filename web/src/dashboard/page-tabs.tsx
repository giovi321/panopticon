import type { ReactNode } from "react"
import { cn } from "@/lib/utils"
import { pageHref, type DashboardPage } from "@/lib/dashboard-pages"

const TAB = "inline-flex h-10 items-center border-b-2 px-3 text-sm whitespace-nowrap"

// PageTabs is the strip of dashboard pages above the grid. While a draft is
// open the other tabs are inert, so a click cannot drop it. actions follow
// the active tab; trailing sits at the right end, outside the scrolling list.
export function PageTabs({
  pages,
  active,
  editing,
  actions,
  trailing,
}: {
  pages: DashboardPage[]
  active: string
  editing: boolean
  actions?: ReactNode
  trailing?: ReactNode
}) {
  const ordered = [...pages].sort((a, b) => a.position - b.position)
  return (
    <div className="mb-4 flex items-center gap-3 border-b border-rule">
      <nav aria-label="Dashboard pages" className="-mb-px flex min-w-0 flex-1 items-center overflow-x-auto whitespace-nowrap">
        {ordered.map((pg) =>
          pg.id === active ? (
            <span key={pg.id} className="inline-flex items-center">
              <a href={pageHref(pg.id)} aria-current="page" className={cn(TAB, "border-ink font-bold text-ink")}>
                {pg.name}
              </a>
              {actions}
            </span>
          ) : editing ? (
            <span key={pg.id} role="link" aria-disabled="true" className={cn(TAB, "cursor-not-allowed border-transparent font-semibold text-ink-2 opacity-60")}>
              {pg.name}
            </span>
          ) : (
            <a key={pg.id} href={pageHref(pg.id)} className={cn(TAB, "border-transparent font-semibold text-ink-2 hover:text-ink")}>
              {pg.name}
            </a>
          ),
        )}
      </nav>
      {trailing && <div className="flex shrink-0 items-center">{trailing}</div>}
    </div>
  )
}
