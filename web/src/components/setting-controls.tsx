import { useState } from "react"
import { ArrowLeft, ArrowRight, Minus, Plus, X } from "lucide-react"
import { Input, Select } from "@/components/ui/input"
import { ReadValue, useReadOnly } from "@/components/read-only"
import { addTokens, DURATION_UNITS, durationSeconds, joinDuration, joinTokens, splitDuration, stepNumber, tokens, type DurationUnit } from "@/lib/setting-controls"
import { cn } from "@/lib/utils"

// The controls of a setting row, one per kind of value. Each takes and gives
// the text the plain field would hold, so drafts and saves stay as they were.

type Base = { id: string; label: string; value: string; onChange: (v: string) => void; invalid?: boolean; describedBy?: string }

const box = "h-9 rounded-sm border border-rule-strong bg-surface text-[0.8125rem] text-ink hover:border-ink aria-[invalid=true]:border-blaze"

// DurationField: a number and a unit. A value it cannot show (sub-second, a
// mix it cannot split) stays a text field, so nothing is lost.
export function DurationField({ id, label, value, onChange, invalid, describedBy }: Base) {
  const secs = durationSeconds(value)
  const [unit, setUnit] = useState<DurationUnit>(() => (secs === null ? "m" : splitDuration(secs).unit))
  const ro = useReadOnly()
  if (secs === null && value.trim() !== "") {
    return <Input id={id} value={value} onChange={(e) => onChange(e.target.value)} aria-invalid={invalid || undefined} aria-describedby={describedBy} className="max-w-[12rem]" spellCheck={false} autoComplete="off" />
  }
  const shown = secs === null ? { n: NaN, unit } : splitDuration(secs, unit)
  if (ro) return <ReadValue id={id} mono value={value} />
  const n = Number.isNaN(shown.n) ? "" : String(shown.n)
  return (
    <div role="group" aria-label={label} className="flex max-w-[16rem] items-stretch">
      <input
        id={id}
        inputMode="numeric"
        autoComplete="off"
        value={n}
        aria-invalid={invalid || undefined}
        aria-describedby={describedBy}
        onChange={(e) => {
          const t = e.target.value.replace(/[^\d]/g, "")
          onChange(t === "" ? "" : joinDuration(Number(t), shown.unit))
        }}
        className={cn(box, "w-20 min-w-0 rounded-r-none px-2.5 font-mono tabular")}
      />
      <select
        aria-label={`${label} unit`}
        value={shown.unit}
        onChange={(e) => {
          const u = e.target.value as DurationUnit
          setUnit(u)
          if (n !== "") onChange(joinDuration(Number(n), u))
        }}
        className={cn(box, "-ml-px rounded-l-none px-2 text-[0.875rem]")}
      >
        {DURATION_UNITS.map((u) => (
          <option key={u.unit} value={u.unit}>
            {u.label}
          </option>
        ))}
      </select>
    </div>
  )
}

// NumberField: a number with step buttons and its unit after it.
export function NumberField({ id, label, value, onChange, invalid, describedBy, min, max, float, unit }: Base & { min?: number; max?: number; float?: boolean; unit?: string | null }) {
  const ro = useReadOnly()
  if (ro) return <ReadValue id={id} mono value={unit ? `${value} ${unit}` : value} />
  const step = (d: number) => onChange(stepNumber(value, d, min, max, float))
  const num = Number(value)
  return (
    <div className="flex items-center gap-2">
      <div role="group" aria-label={label} className="flex items-stretch">
        <button type="button" tabIndex={-1} aria-label={`Less ${label}`} disabled={min !== undefined && num <= min} onClick={() => step(-1)} className={cn(box, "grid w-9 place-items-center rounded-r-none text-ink-2 hover:bg-sunk hover:text-ink disabled:opacity-40")}>
          <Minus aria-hidden className="size-3.5" />
        </button>
        <input
          id={id}
          inputMode={float ? "decimal" : "numeric"}
          autoComplete="off"
          value={value}
          aria-invalid={invalid || undefined}
          aria-describedby={describedBy}
          onChange={(e) => onChange(e.target.value.replace(float ? /[^\d.]/g : /[^\d]/g, ""))}
          onKeyDown={(e) => {
            if (e.key === "ArrowUp") {
              e.preventDefault()
              step(1)
            } else if (e.key === "ArrowDown") {
              e.preventDefault()
              step(-1)
            }
          }}
          className={cn(box, "-mx-px w-24 min-w-0 rounded-none px-2.5 text-center font-mono tabular")}
        />
        <button type="button" tabIndex={-1} aria-label={`More ${label}`} disabled={max !== undefined && num >= max} onClick={() => step(1)} className={cn(box, "grid w-9 place-items-center rounded-l-none text-ink-2 hover:bg-sunk hover:text-ink disabled:opacity-40")}>
          <Plus aria-hidden className="size-3.5" />
        </button>
      </div>
      {unit && <span className="text-[0.8125rem] text-ink-2">{unit}</span>}
    </div>
  )
}

// Segmented: a short choice as one row of buttons.
export function Segmented({ id, label, value, onChange, options, describedBy }: Base & { options: string[] }) {
  const ro = useReadOnly()
  if (ro) return <ReadValue id={id} mono value={value} />
  return (
    <div id={id} role="group" aria-label={label} aria-describedby={describedBy} className="inline-flex">
      {options.map((o) => (
        <button key={o} type="button" aria-pressed={o === value} onClick={() => onChange(o)} className="seg font-mono">
          {o}
        </button>
      ))}
    </div>
  )
}

// SelectField: a longer choice.
export function SelectField({ id, value, onChange, options, invalid, describedBy }: Base & { options: string[] }) {
  return (
    <Select id={id} value={value} onChange={(e) => onChange(e.target.value)} aria-invalid={invalid || undefined} aria-describedby={describedBy} className="max-w-[20rem] font-mono">
      {options.map((o) => (
        <option key={o} value={o}>
          {o}
        </option>
      ))}
    </Select>
  )
}

// TimeField: a time of day, "HH:MM".
export function TimeField({ id, value, onChange, invalid, describedBy }: Base) {
  return <Input id={id} type="time" value={value} onChange={(e) => onChange(e.target.value)} aria-invalid={invalid || undefined} aria-describedby={describedBy} className="w-32 [color-scheme:light_dark]" />
}

// TokenField: a list of entries as chips. Enter or a comma adds what was
// typed, Backspace in the empty field removes the last chip. suggestions are
// known values offered as one-click additions; ordered lists can be
// reordered, since their order is the order of use.
export function TokenField({ id, label, value, onChange, invalid, describedBy, suggestions = [], ordered, placeholder }: Base & { suggestions?: string[]; ordered?: boolean; placeholder?: string }) {
  const [typed, setTyped] = useState("")
  const ro = useReadOnly()
  const list = tokens(value)
  if (ro) return <ReadValue id={id} mono value={value} />
  const set = (l: string[]) => onChange(joinTokens(l))
  const commit = () => {
    if (typed.trim()) set(addTokens(list, typed))
    setTyped("")
  }
  const move = (i: number, d: number) => {
    const l = [...list]
    ;[l[i], l[i + d]] = [l[i + d], l[i]]
    set(l)
  }
  const offer = suggestions.filter((s) => !list.includes(s))
  return (
    <div className="max-w-[36rem]">
      <div
        className={cn("flex min-h-9 flex-wrap items-center gap-1.5 rounded-sm border border-rule-strong bg-surface px-1.5 py-1 hover:border-ink focus-within:border-ink", invalid && "border-blaze")}
        onClick={(e) => (e.currentTarget.querySelector("input") as HTMLInputElement | null)?.focus()}
      >
        {list.map((t, i) => (
          <span key={t} className="inline-flex h-7 max-w-full items-center gap-0.5 rounded-sm border border-rule-strong bg-sunk pl-2 font-mono text-[0.8125rem]">
            {ordered && <span className="mr-1 text-ink-3 tabular">{i + 1}</span>}
            <span className="truncate">{t}</span>
            {ordered && i > 0 && (
              <button type="button" aria-label={`Move ${t} earlier`} onClick={() => move(i, -1)} className="grid size-6 place-items-center text-ink-3 hover:text-ink">
                <ArrowLeft aria-hidden className="size-3.5" />
              </button>
            )}
            {ordered && i < list.length - 1 && (
              <button type="button" aria-label={`Move ${t} later`} onClick={() => move(i, 1)} className="grid size-6 place-items-center text-ink-3 hover:text-ink">
                <ArrowRight aria-hidden className="size-3.5" />
              </button>
            )}
            <button type="button" aria-label={`Remove ${t}`} onClick={() => set(list.filter((x) => x !== t))} className="grid size-6 place-items-center text-ink-3 hover:text-ink">
              <X aria-hidden className="size-3.5" />
            </button>
          </span>
        ))}
        <input
          id={id}
          value={typed}
          aria-label={label}
          aria-invalid={invalid || undefined}
          aria-describedby={describedBy}
          placeholder={list.length === 0 ? (placeholder ?? "Type and press Enter") : "Add"}
          spellCheck={false}
          autoComplete="off"
          onChange={(e) => {
            const v = e.target.value
            if (v.includes(",")) {
              set(addTokens(list, v))
              setTyped("")
            } else setTyped(v)
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault()
              e.stopPropagation()
              commit()
            } else if (e.key === "Backspace" && typed === "" && list.length > 0) {
              set(list.slice(0, -1))
            }
          }}
          onBlur={commit}
          className="h-7 min-w-[6rem] flex-1 bg-transparent px-1 font-mono text-[0.8125rem] text-ink placeholder:font-sans placeholder:text-ink-3 focus-visible:outline-none"
        />
      </div>
      {offer.length > 0 && (
        <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-[0.75rem] text-ink-3">
          <span>Add</span>
          {offer.map((s) => (
            <button key={s} type="button" onClick={() => set([...list, s])} className="inline-flex h-6 items-center gap-1 rounded-sm border border-dashed border-rule-strong px-1.5 font-mono text-ink-2 hover:border-ink hover:text-ink">
              <Plus aria-hidden className="size-3" />
              {s}
            </button>
          ))}
        </div>
      )}
    </div>
  )
}
