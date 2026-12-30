// The filter bar above the Checks and Rules outline: search, state chips,
// pickers and the Tree by switch. It holds no filter state of its own.

import { useState } from "react"
import { ChevronDown } from "lucide-react"
import { ReadOnlyProvider } from "@/components/read-only"
import { Button } from "@/components/ui/button"
import { DropdownMenu, DropdownMenuContent, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import type { Folder } from "@/lib/folders"
import { folderOptions, type FilterState, type ScreenModel } from "@/lib/outline"
import { cn } from "@/lib/utils"

export const CHIP =
  "inline-flex h-7 items-center gap-1.5 rounded-sm border border-rule-strong bg-surface px-[9px] text-xs font-semibold text-ink transition-colors duration-150 hover:border-ink aria-[pressed=false]:hover:bg-sunk aria-pressed:border-ink aria-pressed:bg-ink aria-pressed:text-ground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"

// A picker as a chip: its label while unset, pressed as "label: value" when set.
// The empty value clears it.
function PickerChip({
  label,
  value,
  options,
  onChange,
}: {
  label: string
  value: string
  options: { value: string; label: string; depth?: number }[]
  onChange: (v: string) => void
}) {
  const chosen = options.find((o) => o.value === value)
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          data-set={chosen ? "true" : undefined}
          className={cn(CHIP, "max-w-full sm:max-w-[14rem]", chosen ? "border-ink bg-ink text-ground" : "hover:bg-sunk")}
        >
          <span className="truncate">{chosen ? `${label}: ${chosen.label}` : label}</span>
          <ChevronDown aria-hidden className="size-3.5 shrink-0" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start">
        <DropdownMenuRadioGroup value={value} onValueChange={onChange}>
          <DropdownMenuRadioItem value="">Any</DropdownMenuRadioItem>
          {options.map((o) => (
            <DropdownMenuRadioItem key={o.value} value={o.value} style={o.depth ? { paddingLeft: `${0.5 + o.depth}rem` } : undefined}>
              {o.label}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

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
  // What the phone disclosure holds and has set: chips, pickers and folder.
  const active = state.chips.length + model.pickers.filter((p) => state[p.key] !== null).length + (state.folder !== null ? 1 : 0)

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
        {/* On a phone only Filters fits beside the search; Tree by takes the next line. */}
        <div className="min-w-0 grow basis-[calc(100%-7rem)] sm:w-[300px] sm:flex-none">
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

        <Button type="button" variant="outline" size="sm" className="sm:hidden" aria-expanded={open} onClick={() => setOpen(!open)}>
          {active > 0 ? (
            <>
              Filters <span className="tabular font-mono">{active}</span>
            </>
          ) : (
            "Filters"
          )}
        </Button>

        {/* Behind Filters on a phone; from sm up its two parts sit in the bar itself. */}
        <div data-disclosure className={cn("w-full flex-col gap-2 sm:contents", open ? "flex" : "hidden")}>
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

          <div className="flex flex-wrap gap-2">
            {model.pickers.map((p) => {
              const options = p.options(items)
              const value = state[p.key]
              // A value from the address that no item offers still has to show.
              if (value !== null && !options.some((o) => o.value === value)) options.push({ value, label: value })
              return <PickerChip key={p.key} label={p.label} value={value ?? ""} options={options} onChange={(v) => set({ [p.key]: v || null })} />
            })}
            <PickerChip
              label="Folder"
              value={String(state.folder ?? "")}
              options={[
                ...folderOptions(folders).map((o) => ({ value: String(o.value), label: o.label, depth: o.depth })),
                { value: "none", label: "Not in a folder" },
              ]}
              onChange={(v) => set({ folder: v === "" ? null : v === "none" ? "none" : Number(v) })}
            />
          </div>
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
