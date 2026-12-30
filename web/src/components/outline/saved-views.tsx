// The row of saved views under the filter bar. The list is the parent's; this
// only keeps the name field that saves the current filter as a view.

import { useEffect, useRef, useState } from "react"
import { X } from "lucide-react"
import { CHIP } from "@/components/outline/filter-bar"
import { ReadOnlyProvider } from "@/components/read-only"
import { ThinkingOrb } from "@/components/thinking-orb"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { VIEW_NAME_MAX, type SavedView } from "@/lib/outline"
import { cn } from "@/lib/utils"

export function SavedViews({
  views,
  current,
  saving,
  error,
  onPick,
  onSave,
  onRemove,
}: {
  views: { view: SavedView; count: number; builtIn: boolean }[]
  current: string
  saving: boolean
  error: string | null
  onPick: (query: string) => void
  onSave: (name: string) => void
  onRemove: (name: string) => void
}) {
  const [naming, setNaming] = useState(false)
  const [name, setName] = useState("")
  const wasSaving = useRef(saving)

  const close = () => {
    setNaming(false)
    setName("")
  }

  // The name field closes once a save has gone through, and stays with its
  // text after one that failed.
  useEffect(() => {
    if (wasSaving.current && !saving && !error) close()
    wasSaving.current = saving
  }, [saving, error])

  // Viewers search, filter and save views, wherever a screen mounts this.
  return (
    <ReadOnlyProvider value={false}>
      <div>
        {/* One sideways-scrolling line on a phone; it wraps while a name is typed. The padding keeps the focus rings whole, and the faded right edge says there is more. */}
        <div className={cn("flex flex-wrap items-center gap-2", !naming && "max-sm:-m-1 max-sm:flex-nowrap max-sm:overflow-x-auto max-sm:p-1 max-sm:pr-8 max-sm:*:shrink-0 max-sm:[scrollbar-width:none] max-sm:[&::-webkit-scrollbar]:hidden max-sm:[mask-image:linear-gradient(to_right,black_calc(100%-2rem),transparent)]")}>
          <span className="text-xs font-semibold text-ink-2">Views</span>
          {views.map(({ view, count, builtIn }) => {
            const pressed = view.query === current
            return (
              <span key={`${builtIn ? "built-in" : "saved"}:${view.name}`} className="inline-flex max-w-full">
                <button type="button" aria-pressed={pressed} onClick={() => onPick(view.query)} className={cn(CHIP, "min-w-0", !builtIn && "rounded-r-none")}>
                  <span className="truncate">{view.name}</span> <span className="tabular font-mono font-normal">{count}</span>
                </button>
                {!builtIn && (
                  <button
                    type="button"
                    aria-label={`Remove view ${view.name}`}
                    title={`Remove view ${view.name}`}
                    disabled={saving}
                    onClick={() => onRemove(view.name)}
                    className={cn(CHIP, "-ml-px rounded-l-none px-1.5 text-ink-2 disabled:opacity-50")}
                  >
                    <X aria-hidden className="size-3.5" />
                  </button>
                )}
              </span>
            )
          })}
          {naming ? (
            <form
              className="flex flex-wrap items-center gap-2"
              onSubmit={(e) => {
                e.preventDefault()
                if (name.trim() && !saving) onSave(name.trim())
              }}
            >
              <Input
                autoFocus
                mono={false}
                className="h-8 w-48"
                aria-label="View name"
                placeholder="View name"
                maxLength={VIEW_NAME_MAX}
                value={name}
                onChange={(e) => setName(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Escape") close()
                }}
              />
              <Button type="submit" size="sm" disabled={saving || !name.trim()}>
                Save
              </Button>
              <Button type="button" variant="ghost" size="sm" onClick={close}>
                Cancel
              </Button>
            </form>
          ) : (
            <button type="button" onClick={() => setNaming(true)} className={cn(CHIP, "text-ink-2")}>
              Save this view
            </button>
          )}
          {saving && <ThinkingOrb state="thinking" size={16} label="Saving" />}
        </div>
        {error && (
          <p role="alert" className="mt-1 text-[0.8125rem] font-semibold text-blaze">
            {error}
          </p>
        )}
      </div>
    </ReadOnlyProvider>
  )
}
