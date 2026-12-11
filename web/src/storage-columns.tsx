import { useCallback, useEffect, useRef, useState } from "react"
import { ArrowDown, ArrowUp, GripVertical } from "lucide-react"
import { Switch } from "@/components/ui/switch"
import { cn } from "@/lib/utils"
import type { DiskChain } from "@/lib/disks"
import {
  COLUMN_PREF_KEY,
  DEFAULT_COLUMNS,
  PHYSICAL_COLUMNS,
  chooserOrder,
  moveColumn,
  readColumnPrefs,
  toggleColumn,
  type ColumnId,
  type ColumnLayout,
  type ColumnPrefs,
} from "@/lib/storage"

const NARROW_QUERY = "(max-width: 639px)"

// The layout the table is drawn in: a phone has its own column choice.
export function useColumnLayout(): ColumnLayout {
  const [narrow, setNarrow] = useState(() => typeof matchMedia === "function" && matchMedia(NARROW_QUERY).matches)
  useEffect(() => {
    if (typeof matchMedia !== "function") return
    const m = matchMedia(NARROW_QUERY)
    const on = () => setNarrow(m.matches)
    on()
    m.addEventListener("change", on)
    return () => m.removeEventListener("change", on)
  }, [])
  return narrow ? "narrow" : "desktop"
}

// The signed-in user's column choice, kept on the server
// (GET and PUT /api/prefs/storage.physical.columns) so a PC and a phone
// agree. Each change is saved at once; until it loads, and when the server
// has nothing or is unreachable, the default shows.
export function useColumnPrefs(): { prefs: ColumnPrefs; save: (p: ColumnPrefs) => void; reset: (layout: ColumnLayout) => void; failed: boolean } {
  const [prefs, setPrefs] = useState<ColumnPrefs>(() => readColumnPrefs(null))
  const [failed, setFailed] = useState(false)
  const touched = useRef(false)
  useEffect(() => {
    let live = true
    fetch(`/api/prefs/${COLUMN_PREF_KEY}`, { headers: { Accept: "application/json" } })
      .then((r) => (r.ok ? r.json() : null))
      .then((v) => {
        if (live && !touched.current && v) setPrefs(readColumnPrefs(v))
      })
      .catch(() => {})
    return () => {
      live = false
    }
  }, [])
  const save = useCallback((p: ColumnPrefs) => {
    touched.current = true
    setPrefs(p)
    fetch(`/api/prefs/${COLUMN_PREF_KEY}`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(p) })
      .then((r) => setFailed(!r.ok))
      .catch(() => setFailed(true))
  }, [])
  const reset = useCallback(
    (layout: ColumnLayout) => save({ ...prefs, [layout]: [...DEFAULT_COLUMNS[layout]] }),
    [prefs, save],
  )
  return { prefs, save, reset, failed }
}

// The "Columns" button above the table and its panel: every column with a
// switch, the chosen ones reorderable by drag or by the up and down buttons.
export function ColumnChooser({
  layout,
  prefs,
  onChange,
  onReset,
  failed,
}: {
  layout: ColumnLayout
  prefs: ColumnPrefs
  onChange: (p: ColumnPrefs) => void
  onReset: () => void
  failed: boolean
}) {
  const [open, setOpen] = useState(false)
  const [drag, setDrag] = useState<number | null>(null)
  const ids = prefs[layout]
  const set = (next: ColumnId[]) => onChange({ ...prefs, [layout]: next })
  const rows = chooserOrder(ids)
  return (
    <div className="relative">
      <button
        type="button"
        aria-expanded={open}
        aria-controls="storage-columns-panel"
        onClick={() => setOpen((o) => !o)}
        className="h-8 border border-rule-strong bg-surface px-3 text-[0.8125rem] font-semibold hover:border-ink"
      >
        Columns
      </button>
      {open && (
        <div id="storage-columns-panel" role="group" aria-label="Table columns" className="absolute left-0 top-9 z-20 w-72 max-w-[calc(100vw-2rem)] border border-rule-strong bg-surface p-2">
          <p className="px-1 pb-1 text-xs text-ink-2">{layout === "narrow" ? "Columns on a phone" : "Columns on a wide screen"}</p>
          <ul>
            {rows.map(({ id, on }, i) => {
              const col = PHYSICAL_COLUMNS.find((c) => c.id === id)!
              return (
                <li
                  key={id}
                  draggable={on}
                  onDragStart={() => setDrag(i)}
                  onDragOver={(e) => on && drag !== null && e.preventDefault()}
                  onDrop={() => {
                    if (drag !== null && on) set(moveColumn(ids, drag, i))
                    setDrag(null)
                  }}
                  onDragEnd={() => setDrag(null)}
                  className={cn("flex items-center gap-1 border-b border-rule py-0.5 last:border-b-0", drag === i && "bg-sunk")}
                >
                  <GripVertical aria-hidden className={cn("size-4 shrink-0 text-ink-2", on ? "cursor-grab" : "opacity-30")} />
                  <Switch id={`col-${id}`} aria-label={col.label} checked={on} onCheckedChange={(v) => set(toggleColumn(ids, id, v))} />
                  <label htmlFor={`col-${id}`} className="min-w-0 flex-1 text-[0.8125rem]">
                    {col.label}
                  </label>
                  {on && (
                    <>
                      <button
                        type="button"
                        aria-label={`Move ${col.label} up`}
                        disabled={i === 0}
                        onClick={() => set(moveColumn(ids, i, i - 1))}
                        className="grid size-7 place-items-center text-ink-2 hover:text-ink disabled:opacity-30"
                      >
                        <ArrowUp aria-hidden className="size-4" />
                      </button>
                      <button
                        type="button"
                        aria-label={`Move ${col.label} down`}
                        disabled={i === ids.length - 1}
                        onClick={() => set(moveColumn(ids, i, i + 1))}
                        className="grid size-7 place-items-center text-ink-2 hover:text-ink disabled:opacity-30"
                      >
                        <ArrowDown aria-hidden className="size-4" />
                      </button>
                    </>
                  )}
                </li>
              )
            })}
          </ul>
          <div className="flex items-center justify-between pt-2">
            <button type="button" onClick={onReset} className="text-[0.8125rem] underline underline-offset-2 hover:text-ink-2">
              Reset to default
            </button>
            {failed && <span role="status" className="text-xs text-ochre">Not saved</span>}
          </div>
        </div>
      )}
    </div>
  )
}

const CHIP = "inline-flex max-w-full items-center gap-1 rounded-sm border px-1.5 py-px font-mono text-xs leading-4 break-all"
const ARRAY_TONE: Record<string, string> = { "": "border-rule-strong text-ink-2", warning: "border-ochre text-ochre", critical: "border-blaze text-blaze" }

function layerWord(l: string): string {
  return l.startsWith("lvm") ? "lvm" : l
}

// The chips of one drive, a row per chain: the array chip (a link to the
// array's stack in the normal view), then the mount chip with the layer word
// inside it. Rows wrap inside the cell.
export function DriveChips({ chains, onOpenStack }: { chains: DiskChain[]; onOpenStack?: (component: string) => void }) {
  if (chains.length === 0) return null
  return (
    <ul className="mt-1 space-y-1" aria-label="Holds">
      {chains.map((c, i) => {
        const mounts = c.mounts.length > 2 ? [`${c.mounts.length} mounts`] : c.mounts
        const label = [c.array, c.level].filter(Boolean).join(" · ")
        const tone = ARRAY_TONE[c.stateLevel && c.stateLevel !== "ok" ? c.stateLevel : ""]
        const words = [...new Set((c.layers ?? []).map(layerWord))]
        return (
          <li key={`${c.array ?? ""}-${i}`} className="flex flex-wrap gap-1">
            {c.passed && <span className={cn(CHIP, ARRAY_TONE[""])}>passed to {c.passed}</span>}
            {label &&
              (c.component && onOpenStack ? (
                <a
                  href={`#/storage`}
                  onClick={(e) => {
                    e.preventDefault()
                    onOpenStack(c.component!)
                  }}
                  className={cn(CHIP, tone, "hover:border-ink hover:text-ink")}
                >
                  {label}
                </a>
              ) : (
                <span className={cn(CHIP, tone)}>{label}</span>
              ))}
            {!c.passed && (
              <span className={cn(CHIP, ARRAY_TONE[""])}>
                {mounts.length === 0 ? "not mounted" : mounts.join(" ")}
                {words.map((w) => (
                  <span key={w} className="font-sans text-[0.6875rem] text-ink-2">
                    {w}
                  </span>
                ))}
              </span>
            )}
          </li>
        )
      })}
    </ul>
  )
}
