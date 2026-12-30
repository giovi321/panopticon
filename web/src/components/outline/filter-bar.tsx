// The filter bar above the Checks and Rules outline: search, state chips,
// pickers and the Tree by switch. It holds no filter state of its own.

import { useState } from "react"
import { ReadOnlyProvider } from "@/components/read-only"
import { Button } from "@/components/ui/button"
import { Input, Select } from "@/components/ui/input"
import type { Folder } from "@/lib/folders"
import { folderOptions, type FilterState, type ScreenModel } from "@/lib/outline"
import { cn } from "@/lib/utils"

export const CHIP =
  "inline-flex h-7 items-center gap-1.5 rounded-sm border border-rule-strong bg-surface px-[9px] text-xs font-semibold text-ink transition-colors duration-150 hover:border-ink aria-[pressed=false]:hover:bg-sunk aria-pressed:border-ink aria-pressed:bg-ink aria-pressed:text-ground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"

export function FilterBar<T>({
  model,
  items,
  folders,
  state,
  onChange,
  placeholder,
}: {
  model: ScreenModel<T>
  items: T[]
  folders: Folder[]
  state: FilterState
  onChange: (s: FilterState) => void
  placeholder: string
}) {
  const [open, setOpen] = useState(false)
  const set = (change: Partial<FilterState>) => onChange({ ...state, ...change })
  const families = [...new Set(model.chips.map((c) => c.family))]
  const active = model.pickers.filter((p) => state[p.key] !== null).length + (state.folder !== null ? 1 : 0)

  // Chips stay in the model's order, so that the query of a saved view matches
  // whatever order they were pressed in.
  const toggle = (id: string) => {
    const on = (c: string) => (c === id ? !state.chips.includes(c) : state.chips.includes(c))
    set({ chips: model.chips.map((c) => c.id).filter(on) })
  }

  // Viewers search, filter and save views, wherever a screen mounts this.
  return (
    <ReadOnlyProvider value={false}>
      <div className="flex flex-wrap items-center gap-2">
        <div className="w-full sm:w-[300px]">
          <Input
            type="search"
            mono={false}
            className="h-8"
            aria-label={placeholder}
            placeholder={placeholder}
            value={state.q}
            onChange={(e) => set({ q: e.target.value })}
            onKeyDown={(e) => {
              if (e.key !== "Escape") return
              e.preventDefault()
              set({ q: "" })
            }}
          />
        </div>

        <div className="flex flex-wrap items-center gap-y-2 max-sm:gap-x-2">
          {families.map((family, i) => (
            <div key={family} role="group" aria-label={family} className={cn("flex flex-wrap gap-1", i > 0 && "border-rule-strong sm:ml-2 sm:border-l sm:pl-2")}>
              {model.chips
                .filter((c) => c.family === family)
                .map((c) => (
                  <button key={c.id} type="button" aria-pressed={state.chips.includes(c.id)} onClick={() => toggle(c.id)} className={CHIP}>
                    {c.label}
                  </button>
                ))}
            </div>
          ))}
        </div>

        <Button type="button" variant="outline" size="sm" className="sm:hidden" aria-expanded={open} onClick={() => setOpen(!open)}>
          {active > 0 ? (
            <>
              Filters <span className="tabular font-mono">{active}</span>
            </>
          ) : (
            "Filters"
          )}
        </Button>

        <div className={cn("w-full grid-cols-2 gap-2 sm:flex sm:w-auto sm:flex-wrap", open ? "grid" : "hidden")}>
          {model.pickers.map((p) => {
            const options = p.options(items)
            const value = state[p.key]
            // A value from the address that no item offers still has to show.
            if (value !== null && !options.some((o) => o.value === value)) options.push({ value, label: value })
            return (
              <Select key={p.key} aria-label={p.label} className="h-8 sm:w-auto sm:max-w-[14rem]" value={value ?? ""} onChange={(e) => set({ [p.key]: e.target.value || null })}>
                <option value="">{p.label}</option>
                {options.map((o) => (
                  <option key={o.value} value={o.value}>
                    {o.label}
                  </option>
                ))}
              </Select>
            )
          })}
          <Select
            aria-label="Folder"
            className="h-8 sm:w-auto sm:max-w-[14rem]"
            value={String(state.folder ?? "")}
            onChange={(e) => {
              const v = e.target.value
              set({ folder: v === "" ? null : v === "none" ? "none" : Number(v) })
            }}
          >
            <option value="">Folder</option>
            {folderOptions(folders).map((o) => (
              <option key={o.value} value={o.value}>
                {"\u00a0\u00a0".repeat(o.depth) + o.label}
              </option>
            ))}
            <option value="none">Not in a folder</option>
          </Select>
        </div>

        <div className="flex items-center gap-2 sm:ml-auto">
          <span aria-hidden className="text-xs font-semibold text-ink-2">
            Tree by
          </span>
          <div role="group" aria-label="Tree by" className="flex">
            {model.groupings.map((g) => (
              <button key={g.id} type="button" aria-pressed={state.tree === g.id} onClick={() => set({ tree: g.id })} className="seg">
                {g.label}
              </button>
            ))}
          </div>
        </div>
      </div>
    </ReadOnlyProvider>
  )
}
