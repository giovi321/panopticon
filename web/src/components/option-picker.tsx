import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from "react"
import { Check, ChevronDown, Search } from "lucide-react"
import { Dialog } from "@/components/ui/dialog"
import { Button } from "@/components/ui/button"
import { ReadValue, useReadOnly } from "@/components/read-only"
import { useMedia } from "@/components/picker"
import { filterOptions, type PickOption } from "@/lib/option-picker"
import { cn } from "@/lib/utils"

// OptionPicker picks one value, or several, from a known list: channels, time
// zones. Closed it is a field-shaped button; open it is a panel under it with a
// search line, and a full-screen dialog on a phone, like the node picker.

type Props = {
  id: string
  label: string
  options: PickOption[]
  multi?: boolean
  value: string[]
  onChange: (v: string[]) => void
  // emptyLabel: what an empty value means ("Every telegram and webhook channel").
  emptyLabel: string
  loading?: boolean
  error?: string | null
  invalid?: boolean
  describedBy?: string
  className?: string
}

export function OptionPicker(p: Props) {
  const ro = useReadOnly()
  const phone = useMedia("(max-width: 639px)")
  const [open, setOpen] = useState(false)
  const [q, setQ] = useState("")
  const [active, setActive] = useState(0)
  const trigger = useRef<HTMLButtonElement>(null)
  const search = useRef<HTMLInputElement>(null)
  const uid = useId()
  const list = `${uid}-list`
  const rows = useMemo(() => filterOptions(p.options, q), [p.options, q])
  const picked = new Set(p.value)
  const byValue = new Map(p.options.map((o) => [o.value, o]))
  const shown = p.value.map((v) => byValue.get(v)?.label ?? v).join(", ")

  useEffect(() => {
    if (!open) return
    setActive(Math.max(0, rows.findIndex((r) => picked.has(r.value) && !r.disabled)))
    search.current?.focus()
    // Only when the panel opens or the query changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, q])
  useEffect(() => {
    if (open) document.getElementById(`${uid}-opt-${active}`)?.scrollIntoView({ block: "nearest" })
  }, [open, active, uid])

  if (ro) return <ReadValue id={p.id} mono value={shown || p.emptyLabel} />

  const close = (refocus = true) => {
    setOpen(false)
    setQ("")
    if (refocus) trigger.current?.focus()
  }
  const pick = (o: PickOption | undefined) => {
    if (!o || o.disabled) return
    if (!p.multi) {
      p.onChange([o.value])
      close()
      return
    }
    p.onChange(picked.has(o.value) ? p.value.filter((v) => v !== o.value) : [...p.value, o.value])
  }
  const onKey = (e: KeyboardEvent) => {
    const n = rows.length
    if (e.key === "ArrowDown") setActive((i) => Math.min(n - 1, i + 1))
    else if (e.key === "ArrowUp") setActive((i) => Math.max(0, i - 1))
    else if (e.key === "Home") setActive(0)
    else if (e.key === "End") setActive(n - 1)
    else if (e.key === "Enter") pick(rows[active])
    else if (e.key === "Escape") close()
    else return
    e.preventDefault()
    e.stopPropagation()
  }

  const panel = (
    <div className={cn("flex min-h-0 flex-col bg-surface", phone ? "h-full" : "max-h-[22rem]")}>
      <div className="flex h-10 shrink-0 items-center gap-2 border-b border-rule px-2.5">
        <Search aria-hidden className="size-4 shrink-0 text-ink-3" />
        <input
          ref={search}
          role="combobox"
          aria-label={`Search ${p.label.toLowerCase()}`}
          aria-expanded
          aria-controls={list}
          aria-activedescendant={rows[active] ? `${uid}-opt-${active}` : undefined}
          value={q}
          onChange={(e) => setQ(e.target.value)}
          onKeyDown={onKey}
          placeholder="Search"
          spellCheck={false}
          autoComplete="off"
          className="h-full min-w-0 flex-1 bg-transparent text-[0.9375rem] text-ink placeholder:text-ink-3 focus-visible:outline-none"
        />
        <kbd className="border border-rule-strong px-1 font-mono text-[0.6875rem] text-ink-3">Esc</kbd>
      </div>
      {p.error ? (
        <p className="px-3 py-6 text-sm text-blaze">Could not load the list: {p.error}</p>
      ) : p.loading ? (
        <p className="px-3 py-6 text-sm text-ink-2">Loading</p>
      ) : rows.length === 0 ? (
        <p className="px-3 py-6 text-sm text-ink-2">{q ? `Nothing matches "${q}"` : "Nothing to pick yet"}</p>
      ) : (
        <ul id={list} role="listbox" aria-label={p.label} aria-multiselectable={p.multi || undefined} className="min-h-0 flex-1 overflow-y-auto py-1">
          {rows.map((o, i) => {
            const on = picked.has(o.value)
            return (
              <li
                key={o.value}
                id={`${uid}-opt-${i}`}
                role="option"
                aria-selected={on}
                aria-disabled={o.disabled || undefined}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => pick(o)}
                onMouseMove={() => !o.disabled && setActive(i)}
                className={cn(
                  "flex min-h-10 items-center gap-2.5 px-3 py-1.5",
                  o.disabled ? "cursor-default opacity-60" : cn("cursor-pointer", i === active ? "bg-sunk" : "hover:bg-sunk"),
                )}
              >
                {p.multi ? (
                  <span aria-hidden className={cn("grid size-4 shrink-0 place-content-center rounded-sm border", on ? "border-ink bg-ink text-surface" : "border-rule-strong")}>
                    {on && <Check className="size-3" strokeWidth={3} />}
                  </span>
                ) : (
                  <Check aria-hidden className={cn("size-4 shrink-0", on ? "text-ink" : "invisible")} />
                )}
                <span className="min-w-0 flex-1">
                  <span className="block truncate font-mono text-[0.8125rem] font-medium">{o.label}</span>
                  {o.note && <span className="block text-xs text-ink-3">{o.note}</span>}
                </span>
                {o.meta && <span className="tabular shrink-0 font-mono text-xs text-ink-2">{o.meta}</span>}
              </li>
            )
          })}
        </ul>
      )}
      {p.multi && (
        <div className="flex shrink-0 items-center justify-between gap-3 border-t border-rule px-2 py-1.5">
          <Button type="button" variant="ghost" size="sm" disabled={p.value.length === 0} onMouseDown={(e) => e.preventDefault()} onClick={() => p.onChange([])}>
            Clear
          </Button>
          <Button type="button" variant="outline" size="sm" onClick={() => close()}>
            Done
          </Button>
        </div>
      )}
    </div>
  )

  return (
    <div
      className={cn("relative min-w-0", p.className)}
      onBlur={(e) => {
        if (!open || phone) return
        const to = e.relatedTarget as Node | null
        if (!to || !e.currentTarget.contains(to)) close(false)
      }}
    >
      <button
        ref={trigger}
        id={p.id}
        type="button"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-describedby={p.describedBy}
        aria-invalid={p.invalid ? true : undefined}
        onClick={() => (open ? close() : setOpen(true))}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown") {
            e.preventDefault()
            setOpen(true)
          }
        }}
        className="flex h-9 w-full items-center gap-2 rounded-sm border border-rule-strong bg-surface px-2.5 text-left text-[0.8125rem] hover:border-ink aria-[invalid=true]:border-blaze"
      >
        <span className={cn("min-w-0 flex-1 truncate", shown ? "font-mono tabular text-ink" : "text-ink-2")}>{shown || p.emptyLabel}</span>
        <ChevronDown aria-hidden className="size-4 shrink-0 text-ink-2" />
      </button>
      {open && !phone && <div className="absolute inset-x-0 top-full z-50 mt-1 min-w-[18rem] border border-rule-strong bg-surface">{panel}</div>}
      {phone && (
        <Dialog open={open} onClose={() => close()} title={p.label} className="h-dvh! max-h-dvh! w-screen! max-w-none! border-0!">
          <div className="flex h-full min-h-0 flex-col">{panel}</div>
        </Dialog>
      )}
    </div>
  )
}
