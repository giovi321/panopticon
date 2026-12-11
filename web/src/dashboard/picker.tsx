import { useState } from "react"
import { Plus, Search } from "lucide-react"
import { Dialog } from "@/components/ui/dialog"
import { cardTypes, type CardType } from "@/dashboard/registry"

// CardPicker is "Add card": a sheet from the right (from the bottom on a
// phone) listing the card types by group, with a search field and a line
// drawing of each. Choosing one adds it at the first free place and opens
// its settings.
export function CardPicker({ open, onClose, onPick }: { open: boolean; onClose: () => void; onPick: (t: CardType) => void }) {
  const [q, setQ] = useState("")
  const needle = q.trim().toLowerCase()
  const types = cardTypes().filter((t) => !needle || `${t.label} ${t.description} ${t.group}`.toLowerCase().includes(needle))
  const groups = [...new Set(types.map((t) => t.group))]
  return (
    <Dialog open={open} onClose={onClose} title="Add card" side="right">
      <div className="p-4">
        <label className="relative block">
          <span className="sr-only">Search cards</span>
          <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-ink-2" aria-hidden />
          <input
            type="search"
            autoFocus
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder="Search cards"
            className="h-9 w-full rounded-sm border border-rule-strong bg-surface pr-2.5 pl-8 text-sm placeholder:text-ink-3 hover:border-ink"
          />
        </label>
        {groups.length === 0 && <p className="mt-4 text-sm text-ink-2">No card matches "{q}".</p>}
        {groups.map((g) => (
          <section key={g} className="mt-4" aria-labelledby={`pick-${g}`}>
            <h3 id={`pick-${g}`} className="mb-1.5 text-xs font-semibold text-ink-2">
              {g}
            </h3>
            <ul className="space-y-1.5">
              {types
                .filter((t) => t.group === g)
                .map((t) => (
                  <li key={t.type}>
                    <button
                      type="button"
                      onClick={() => onPick(t)}
                      className="group grid w-full grid-cols-[4.5rem_minmax(0,1fr)_auto] items-center gap-3 border border-rule-strong bg-surface p-2 text-left hover:border-ink hover:bg-sunk"
                    >
                      <span className="flex h-12 items-center justify-center border border-rule bg-ground">
                        <t.Thumb />
                      </span>
                      <span className="min-w-0">
                        <span className="block font-semibold">{t.label}</span>
                        <span className="block text-xs text-ink-2">{t.description}</span>
                      </span>
                      <span className="inline-flex h-8 items-center gap-1.5 rounded-sm border border-rule-strong px-2.5 text-[0.8125rem] font-semibold group-hover:border-ink">
                        <Plus className="size-3.5" aria-hidden />
                        Add
                      </span>
                    </button>
                  </li>
                ))}
            </ul>
          </section>
        ))}
      </div>
    </Dialog>
  )
}
