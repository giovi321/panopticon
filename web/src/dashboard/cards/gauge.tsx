import { useCallback, useEffect, useRef, useState, type ReactNode } from "react"
import { GripVertical, Plus, SlidersHorizontal, X } from "lucide-react"
import { Gauge } from "@/components/gauge"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { useJSON } from "@/lib/data"
import { Picker, usePickCatalog } from "@/components/picker"
import { gaugeCount, gaugeNodes, gaugeTitle, moveGauge, newGaugeItem, readGauge, writeGauge, type GaugeItem, type GaugeSettings } from "@/lib/cards"
import { capPx } from "@/lib/dashboard"
import { BOARD_PX, gaugeGrid, gaugeLayout, gaugesFit, isWideWindow } from "@/lib/gauge-layout"
import { cn } from "@/lib/utils"
import { gaugeScale, levelsFor, withFallback, type Levels } from "@/lib/gauge"
import { fmt } from "@/lib/series"
import type { Rule, RuleItem, RuleNode } from "@/lib/rules"
import { CardPlate } from "@/dashboard/plate"
import { FieldLabel } from "@/dashboard/pickers"
import { customTitle, type CardEditorProps, type CardType, type DashboardData } from "@/dashboard/registry"

// Gauge: values of any nodes on dials, each against the levels of
// the rules that select it (or the owner's own), with the value now.

// resolved works out what one gauge draws: the item's value and unit and
// the levels, the owner's overrides first, then the rules.
export function resolved(g: GaugeItem, items: RuleItem[], rules: Rule[] | null, info?: RuleNode) {
  const it = items.find((i) => i.node === g.node && i.key === g.key)
  const unit = g.unit || it?.unit || ""
  const fromRules = withFallback(levelsFor(rules, g.node, g.key, info), unit)
  const levels: Levels = {
    ...fromRules,
    warn: g.warn ?? fromRules.warn,
    crit: g.crit ?? fromRules.crit,
  }
  const value = it?.num ?? null
  const [lo, hi] = gaugeScale(value, levels, unit, g.min, g.max)
  return { value, unit, levels, fromRules, lo, hi, label: g.label || it?.name || g.key }
}

// levelWords says where a gauge's levels come from, for the editor.
export function levelWords(l: Levels): string {
  if (l.warn === null && l.crit === null) return "No rule selects this item, so no value is marked."
  const parts = [l.warn !== null ? `warning at ${fmt(l.warn)}` : "", l.crit !== null ? `critical at ${fmt(l.crit)}` : ""].filter(Boolean).join(", ")
  return `${l.from ? `From the rule "${l.from}"` : "From the table's 90 % mark"}: ${parts}.`
}

const rulesOf = (data: DashboardData) => (Array.isArray(data.rules.data) ? (data.rules.data as unknown as Rule[]) : null)

// useBodySize measures the box the dials live in.
function useBodySize() {
  const ro = useRef<ResizeObserver | null>(null)
  const [size, setSize] = useState({ w: 0, h: 0 })
  // A callback ref: the box mounts and unmounts with the card's state, and
  // each mount is observed anew.
  const ref = useCallback((el: HTMLDivElement | null) => {
    ro.current?.disconnect()
    ro.current = null
    if (!el) return
    const o = new ResizeObserver(([e]) => setSize({ w: Math.round(e.contentRect.width), h: Math.round(e.contentRect.height) }))
    o.observe(el)
    ro.current = o
  }, [])
  useEffect(() => () => ro.current?.disconnect(), [])
  return { ref, ...size }
}

function GaugeView({ settings, data, headingId, preview }: { settings: GaugeSettings; data: DashboardData; headingId: string; preview?: { w: number; h: number; cardW: number; cardH: number } }) {
  const items = useJSON<RuleItem[]>("/api/items", data.tick)
  const nodes = useJSON<RuleNode[]>("/api/nodes", data.tick)
  const rules = rulesOf(data)
  const body = useBodySize()
  const infoOf = (id: string) => nodes.data?.find((n) => n.id === id)
  const nameOf = (id: string) => infoOf(id)?.name ?? id
  const n = settings.gauges.length
  // The preview lays out by the card's grid size, as the editor counts, and
  // is only scaled to its pane; the board measures its own body.
  const grid = preview ? gaugeLayout(preview.cardW, preview.cardH, n, boardWidth()) : gaugeGrid(body.w, body.h, n)
  const hidden = preview || body.w > 0 ? n - grid.shown : 0
  const title = gaugeTitle(settings, nameOf)
  const plate = (
    <CardPlate wrapHead headingId={headingId} title={title} count={n ? gaugeCount(settings, (id) => infoOf(id)?.kind ?? "", hidden) : undefined}>
      {n === 0 ? (
        <p className="text-sm text-ink-2">Choose values in the card settings.</p>
      ) : items.error ? (
        <p className="text-sm text-blaze">Could not load the items: {items.error}</p>
      ) : (
        <div ref={body.ref} className="relative h-full min-h-0">
          {(preview || body.w > 0) && (
            <div className="absolute inset-0 grid content-center items-center gap-x-2 gap-y-3 overflow-hidden" style={{ gridTemplateColumns: `repeat(${grid.cols}, minmax(0, 1fr))` }}>
              {settings.gauges.slice(0, grid.shown).map((g) => {
                if (!items.data) return <span key={`${g.node}/${g.key}`} aria-hidden className="skeleton mx-auto h-16! w-20" />
                const r = resolved(g, items.data, rules, infoOf(g.node))
                return (
                  <figure key={`${g.node}/${g.key}`} className="grid min-w-0 justify-items-center gap-0.5">
                    <Gauge value={r.value} levels={r.levels} lo={r.lo} hi={r.hi} unit={r.unit} label={r.label} size={grid.dial} />
                    <figcaption className="max-w-full truncate text-center text-xs font-semibold text-ink-2" title={`${r.label} (${g.key})`}>
                      {r.label}
                    </figcaption>
                    <span className="max-w-full truncate font-mono text-[0.75rem] text-ink-3" title={g.node}>
                      {nameOf(g.node)}
                    </span>
                  </figure>
                )
              })}
            </div>
          )}
        </div>
      )}
    </CardPlate>
  )
  // In the settings preview the card is drawn at its board size, then scaled
  // down to the pane.
  return preview ? <ScaledBox w={preview.w} h={preview.h}>{plate}</ScaledBox> : plate
}

// ScaledBox draws its children w by h px and scales the drawing to the
// width of its parent, never up.
function ScaledBox({ w, h, children }: { w: number; h: number; children: ReactNode }) {
  const [avail, setAvail] = useState(0)
  const ro = useRef<ResizeObserver | null>(null)
  const ref = useCallback((el: HTMLDivElement | null) => {
    ro.current?.disconnect()
    ro.current = null
    if (!el) return
    const o = new ResizeObserver(([e]) => setAvail(e.contentRect.width))
    o.observe(el)
    ro.current = o
  }, [])
  useEffect(() => () => ro.current?.disconnect(), [])
  const k = avail > 0 ? Math.min(1, avail / w) : 1
  return (
    <div ref={ref} className="w-full" style={{ height: h * k }}>
      <div style={{ width: w, height: h, transform: `scale(${k})`, transformOrigin: "top left" }}>{children}</div>
    </div>
  )
}

function NumberField({ id, label, value, placeholder, onChange }: { id: string; label: string; value: number | null; placeholder: string; onChange: (v: number | null) => void }) {
  return (
    <div className="min-w-0">
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Input
        id={id}
        type="number"
        step="any"
        value={value ?? ""}
        placeholder={placeholder}
        onChange={(e) => onChange(e.target.value === "" ? null : Number(e.target.value))}
      />
    </div>
  )
}

// boardWidth is the width the board's cards are laid out in: the dashboard
// element's content width, or the wide view's.
function boardWidth(): number {
  if (!isWideWindow(window.innerWidth)) return BOARD_PX
  const el = document.querySelector<HTMLElement>("[data-dashboard]")
  if (!el) return BOARD_PX
  const cs = getComputedStyle(el)
  const w = el.clientWidth - (parseFloat(cs.paddingLeft) || 0) - (parseFloat(cs.paddingRight) || 0)
  return w > 0 ? w : BOARD_PX
}

// previewBoxOf is the size in px a card of w columns and h rows has on the
// board, worked out as gaugesFit does.
function previewBoxOf(w: number, h: number): { w: number; h: number } {
  const col = (boardWidth() - 11 * 32) / 12
  return { w: Math.round(w * col + (w - 1) * 32), h: capPx(h) }
}

function GaugeEditor({ idPrefix, settings, onChange, data, size }: CardEditorProps<GaugeSettings>) {
  const { catalog, loading, error } = usePickCatalog(data.tick)
  const nodes = useJSON<RuleNode[]>("/api/nodes", data.tick)
  const items = useJSON<RuleItem[]>("/api/items", data.tick)
  const rules = rulesOf(data)
  const [draft, setDraft] = useState(false)
  const [open, setOpen] = useState<string | null>(null)
  const [drag, setDrag] = useState<{ from: number; to: number } | null>(null)
  const list = settings.gauges
  // ids keep a row's identity when its item changes or rows move.
  const ids = useRef<number[]>([])
  const nextId = useRef(0)
  while (ids.current.length < list.length) ids.current.push(nextId.current++)
  if (ids.current.length > list.length) ids.current = ids.current.slice(0, list.length)
  const fit = gaugesFit(size.w, size.h, boardWidth())
  const count = list.length + (draft ? 1 : 0)
  const full = count >= fit
  const set = (i: number, g: GaugeItem) => onChange({ ...settings, gauges: list.map((x, j) => (j === i ? g : x)) })
  const move = (from: number, to: number) => {
    ids.current = moveGauge(ids.current, from, to)
    onChange({ ...settings, gauges: moveGauge(list, from, to) })
  }
  const taken = (v: { node: string; key?: string }, except = -1) => list.some((g, j) => j !== except && g.node === v.node && g.key === v.key)
  const draftId = `${idPrefix}-new`
  useEffect(() => {
    if (draft) document.getElementById(draftId)?.focus()
  }, [draft, draftId])

  const rowAt = (x: number, y: number) => {
    const el = document.elementFromPoint(x, y)?.closest<HTMLElement>("[data-gauge-row]")
    return el && el.dataset.idprefix === idPrefix ? Number(el.dataset.gaugeRow) : -1
  }

  return (
    <fieldset className="min-w-0 space-y-3">
      <legend className="mb-1 flex w-full items-baseline justify-between text-[0.75rem] font-semibold text-ink-2">
        <span>Gauges {list.length}</span>
        <span className="font-mono font-normal text-ink-3">
          {fit} fit at {size.w} × {size.h}
        </span>
      </legend>
      {count === 0 && <p className="text-sm text-ink-2">No gauge yet. Add one for each value to show.</p>}
      {list.map((g, i) => {
        const r = resolved(g, items.data ?? [], rules, nodes.data?.find((n) => n.id === g.node))
        const p = `${idPrefix}-g${i}`
        const rowKey = String(ids.current[i])
        const above = i > 0 ? list[i - 1].node : undefined
        return (
          <div
            key={rowKey}
            data-gauge-row={i}
            data-idprefix={idPrefix}
            className={cn("border border-rule-strong bg-surface p-2.5", drag && drag.to === i && drag.from !== i && "border-ink")}
          >
            <div className="flex items-end gap-2">
              <button
                type="button"
                aria-label={`Move ${r.label}`}
                title="Drag to move, or Alt and the arrow keys"
                className="inline-flex size-9 shrink-0 cursor-grab touch-none items-center justify-center rounded-sm border border-rule-strong text-ink-2 hover:border-ink hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ink"
                onPointerDown={(e) => {
                  e.currentTarget.setPointerCapture(e.pointerId)
                  setDrag({ from: i, to: i })
                }}
                onPointerMove={(e) => {
                  if (!drag) return
                  const to = rowAt(e.clientX, e.clientY)
                  if (to >= 0 && to !== drag.to) setDrag({ from: drag.from, to })
                }}
                onPointerUp={() => {
                  if (drag) move(drag.from, drag.to)
                  setDrag(null)
                }}
                onPointerCancel={() => setDrag(null)}
                onKeyDown={(e) => {
                  if (!e.altKey || (e.key !== "ArrowUp" && e.key !== "ArrowDown")) return
                  e.preventDefault()
                  const to = e.key === "ArrowUp" ? i - 1 : i + 1
                  if (to < 0 || to >= list.length) return
                  move(i, to)
                  requestAnimationFrame(() => document.getElementById(`${idPrefix}-g${to}-move`)?.focus())
                }}
                id={`${p}-move`}
              >
                <GripVertical className="size-4" aria-hidden />
              </button>
              <div className="min-w-0 flex-1">
                <Picker
                  id={`${p}-item`}
                  mode="item"
                  numbersOnly
                  thisNode={above}
                  catalog={catalog}
                  loading={loading}
                  error={error}
                  value={{ node: g.node, key: g.key }}
                  onChange={(v) => {
                    if (!v || !v.key || taken(v, i)) return
                    set(i, { ...g, node: v.node, key: v.key })
                  }}
                />
              </div>
              <Button
                type="button"
                variant="outline"
                size="icon"
                className="size-9"
                aria-expanded={open === rowKey}
                aria-controls={`${p}-more`}
                aria-label={`Label, scale and levels of ${r.label}`}
                title="Label, scale and levels"
                onClick={() => setOpen(open === rowKey ? null : rowKey)}
              >
                <SlidersHorizontal aria-hidden />
              </Button>
              <Button type="button" variant="outline" size="icon" className="size-9" aria-label={`Remove the ${r.label} gauge`} onClick={() => {
                  ids.current = ids.current.filter((_, j) => j !== i)
                  onChange({ ...settings, gauges: list.filter((_, j) => j !== i) })
                }}>
                <X aria-hidden />
              </Button>
            </div>
            <p className="mt-1.5 text-[0.75rem] text-ink-3">{levelWords(r.fromRules)}</p>
            {open === rowKey && (
              <div id={`${p}-more`} className="mt-2">
                <div className="grid grid-cols-2 gap-2.5">
                  <div className="col-span-2 min-w-0">
                    <FieldLabel htmlFor={`${p}-label`}>Label</FieldLabel>
                    <Input id={`${p}-label`} mono={false} maxLength={40} value={g.label} placeholder={r.label} onChange={(e) => set(i, { ...g, label: e.target.value })} />
                  </div>
                  <NumberField id={`${p}-min`} label="Dial from" value={g.min} placeholder="0" onChange={(min) => set(i, { ...g, min })} />
                  <NumberField id={`${p}-max`} label="Dial to" value={g.max} placeholder={fmt(r.hi)} onChange={(max) => set(i, { ...g, max })} />
                  <NumberField id={`${p}-warn`} label="Warning at" value={g.warn} placeholder={r.fromRules.warn === null ? "none" : fmt(r.fromRules.warn)} onChange={(warn) => set(i, { ...g, warn })} />
                  <NumberField id={`${p}-crit`} label="Critical at" value={g.crit} placeholder={r.fromRules.crit === null ? "none" : fmt(r.fromRules.crit)} onChange={(crit) => set(i, { ...g, crit })} />
                  <div className="col-span-2 min-w-0">
                    <FieldLabel htmlFor={`${p}-unit`}>Unit</FieldLabel>
                    <Input id={`${p}-unit`} maxLength={12} className="w-28" value={g.unit} placeholder={r.unit || "none"} onChange={(e) => set(i, { ...g, unit: e.target.value })} />
                  </div>
                </div>
                <p className="mt-1.5 text-[0.75rem] text-ink-3">Empty fields follow the item and the rules that select it.</p>
              </div>
            )}
          </div>
        )
      })}
      {draft && (
        <div className="flex items-end gap-2 border border-rule-strong bg-surface p-2.5">
          <div className="min-w-0 flex-1">
            <Picker
              id={draftId}
              mode="item"
              numbersOnly
              thisNode={list.length ? list[list.length - 1].node : undefined}
              catalog={catalog}
              loading={loading}
              error={error}
              value={null}
              placeholder="Choose a value"
              onChange={(v) => {
                if (!v || !v.key || taken(v)) return
                onChange({ ...settings, gauges: [...list, newGaugeItem(v.node, v.key)] })
                setDraft(false)
              }}
            />
          </div>
          <Button type="button" variant="outline" size="icon" className="size-9" aria-label="Cancel the new gauge" onClick={() => setDraft(false)}>
            <X aria-hidden />
          </Button>
        </div>
      )}
      <Button type="button" variant="outline" size="sm" disabled={full || draft} onClick={() => setDraft(true)}>
        <Plus aria-hidden />
        Add gauge
      </Button>
      {full && (
        <p className="text-[0.75rem] text-ink-3">
          The card is full at {size.w} × {size.h}. Make it taller or wider in Size to add more.
        </p>
      )}
    </fieldset>
  )
}

export const gaugeCard: CardType<GaugeSettings> = {
  type: "gauge",
  label: "Gauge",
  description: "Values of any nodes against their limits",
  group: "Figures",
  size: { initial: { w: 5, h: 3 }, min: { w: 2, h: 2 }, maxH: 8 },
  read: (raw) => readGauge(raw, customTitle(raw)),
  write: writeGauge,
  title: (s, nameOf) => gaugeTitle(s, nameOf ?? ((id) => id)),
  summary: (s) => {
    const k = gaugeNodes(s).length
    return s.gauges.length ? `${s.gauges.length} ${s.gauges.length === 1 ? "value" : "values"} of ${k} ${k === 1 ? "node" : "nodes"}` : "no gauge chosen"
  },
  Thumb: () => (
    <svg viewBox="0 0 72 48" aria-hidden className="thumb">
      <path d="M22 38a16 16 0 1 1 28 0" />
      <path d="M22 38a16 16 0 0 1 9-20" className="thumb-accent" strokeWidth={3} />
      <path d="M48 21l4-3" className="thumb-accent" />
    </svg>
  ),
  View: ({ card, settings, data, headingId, preview }) => <GaugeView settings={settings} data={data} headingId={headingId} preview={preview ? { ...previewBoxOf(card.w, card.h), cardW: card.w, cardH: card.h } : undefined} />,
  Editor: (p) => <GaugeEditor {...p} />,
}
