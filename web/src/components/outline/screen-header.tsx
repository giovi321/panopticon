// The title line of the Checks and Rules screens. On a phone the write buttons
// stay on it, compact, and the counts take the line below.

import type { ReactNode } from "react"

export function ScreenHeader({ title, counts, actions }: { title: string; counts?: ReactNode; actions?: ReactNode }) {
  return (
    <div className="mb-3 flex flex-wrap items-center gap-x-4 gap-y-2 max-sm:gap-x-2">
      <h2 className="text-xl font-bold tracking-[-0.01em]">{title}</h2>
      {counts && (
        <p className="text-sm text-ink-2 max-sm:order-last max-sm:w-full" aria-live="polite">
          {counts}
        </p>
      )}
      {actions && <div className="ml-auto flex flex-wrap items-center justify-end gap-2 max-sm:gap-1 max-sm:[&_button]:px-2">{actions}</div>}
    </div>
  )
}
