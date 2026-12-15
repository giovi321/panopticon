import { ArrowDown, ArrowUp, Plus, X } from "lucide-react"
import { Button } from "@/components/ui/button"
import { moveItem } from "@/lib/history-sources"
import { entryProblems, type EntryErrors, type MapRow } from "@/lib/integrations"
import { cn } from "@/lib/utils"

// KeyMapEditor edits the key map of an OpenObserve instance: one row per
// entry, a key glob and the PromQL that serves the keys it matches. The first
// entry that matches an item wins, so the order matters. A server message for
// a row or one of its fields is shown under it.

type Props = {
  id: string
  rows: MapRow[]
  onChange: (rows: MapRow[]) => void
  errors?: EntryErrors
  readOnly?: boolean
  keyPlaceholder?: string
  queryPlaceholder?: string
}

const fieldCls = "w-full rounded-sm border border-rule-strong bg-surface px-2.5 py-1.5 text-[0.8125rem] text-ink placeholder:text-ink-3 hover:border-ink aria-[invalid=true]:border-blaze"

export function KeyMapEditor({ id, rows, onChange, errors = {}, readOnly, keyPlaceholder = "fs_usage/*", queryPlaceholder = '100 - 100 * {stream}{instance="{node}",mount="{match}"}' }: Props) {
  const set = (i: number, patch: Partial<MapRow>) => onChange(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)))
  if (readOnly) {
    if (rows.length === 0) return <p id={id} className="text-[0.8125rem] text-ink-2">No entries</p>
    return (
      <ol id={id} className="border border-rule-strong bg-surface">
        {rows.map((r, i) => (
          <li key={i} className="grid gap-0.5 border-b border-rule px-3 py-2 last:border-b-0">
            <span className="font-mono text-[0.8125rem] font-medium">{r.key}</span>
            <span className="break-all font-mono text-[0.75rem] text-ink-2">{r.query}</span>
          </li>
        ))}
      </ol>
    )
  }
  return (
    <div id={id} className="grid gap-2">
      {rows.length > 0 && (
        <ol aria-label="Key map entries, the first match wins" className="grid gap-2">
          {rows.map((r, i) => {
            const e = errors[i] ?? {}
            return (
              <li key={i} className={cn("grid gap-2 border border-rule-strong bg-surface p-2.5", entryProblems({ [i]: e }) > 0 && "border-blaze")}>
                <div className="flex items-center justify-between gap-2">
                  <span className="text-[0.75rem] font-semibold text-ink-2">Entry {i + 1}</span>
                  <span className="flex items-center">
                    <button type="button" aria-label={`Move entry ${i + 1} earlier`} disabled={i === 0} onClick={() => onChange(moveItem(rows, i, -1))} className="grid size-7 place-items-center rounded-sm text-ink-3 hover:bg-sunk hover:text-ink disabled:opacity-30">
                      <ArrowUp aria-hidden className="size-3.5" />
                    </button>
                    <button type="button" aria-label={`Move entry ${i + 1} later`} disabled={i === rows.length - 1} onClick={() => onChange(moveItem(rows, i, 1))} className="grid size-7 place-items-center rounded-sm text-ink-3 hover:bg-sunk hover:text-ink disabled:opacity-30">
                      <ArrowDown aria-hidden className="size-3.5" />
                    </button>
                    <button type="button" aria-label={`Remove entry ${i + 1}`} onClick={() => onChange(rows.filter((_, j) => j !== i))} className="grid size-7 place-items-center rounded-sm text-ink-3 hover:bg-sunk hover:text-ink">
                      <X aria-hidden className="size-3.5" />
                    </button>
                  </span>
                </div>
                <div>
                  <label htmlFor={`${id}-${i}-key`} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
                    Key
                  </label>
                  <input
                    id={`${id}-${i}-key`}
                    value={r.key}
                    placeholder={keyPlaceholder}
                    spellCheck={false}
                    autoComplete="off"
                    aria-invalid={e.key ? true : undefined}
                    aria-describedby={e.key ? `${id}-${i}-key-err` : undefined}
                    onChange={(ev) => set(i, { key: ev.target.value })}
                    className={cn(fieldCls, "h-9 font-mono")}
                  />
                  {e.key && (
                    <p id={`${id}-${i}-key-err`} className="mt-1 text-[0.8125rem] font-semibold text-blaze">
                      {e.key}
                    </p>
                  )}
                </div>
                <div>
                  <label htmlFor={`${id}-${i}-query`} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
                    Query
                  </label>
                  <textarea
                    id={`${id}-${i}-query`}
                    value={r.query}
                    rows={2}
                    placeholder={queryPlaceholder}
                    spellCheck={false}
                    aria-invalid={e.query ? true : undefined}
                    aria-describedby={e.query ? `${id}-${i}-query-err` : undefined}
                    onChange={(ev) => set(i, { query: ev.target.value })}
                    className={cn(fieldCls, "font-mono")}
                  />
                  {e.query && (
                    <p id={`${id}-${i}-query-err`} className="mt-1 text-[0.8125rem] font-semibold text-blaze">
                      {e.query}
                    </p>
                  )}
                </div>
                {e.entry && <p className="text-[0.8125rem] font-semibold text-blaze">{e.entry}</p>}
              </li>
            )
          })}
        </ol>
      )}
      <div>
        <Button type="button" size="sm" variant="outline" onClick={() => onChange([...rows, { key: "", query: "" }])}>
          <Plus aria-hidden className="size-3.5" />
          Add entry
        </Button>
      </div>
    </div>
  )
}
