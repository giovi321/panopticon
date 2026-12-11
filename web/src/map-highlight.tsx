import { useEffect, useId, useRef } from "react"
import { Box, Clock, Funnel, Layers, PanelsTopLeft, Search, Server, TriangleAlert, Unlink, Wrench, X } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { cn } from "@/lib/utils"
import { EMPTY, PRESETS, active, tagLabel, type Highlight, type PresetId } from "@/lib/highlight"

const PRESET_ICON: Record<PresetId, typeof Server> = {
  hosts: Server,
  vms: Layers,
  containers: Box,
  stacks: PanelsTopLeft,
  issues: TriangleAlert,
  down: X,
  stale: Clock,
  maint: Wrench,
  unbound: Unlink,
}

export type Change = (next: Highlight, how?: "push" | "type") => void

const chip =
  "inline-flex h-7 max-w-[16rem] items-center gap-1 rounded-sm border border-rule-strong bg-surface px-2 text-[0.75rem] font-semibold text-ink hover:border-ink hover:bg-sunk focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"

// HighlightBar sits in the map's title plate: the Highlight button, the
// conditions in force as removable chips, how many nodes they light and Clear.
export function HighlightBar({
  hl,
  lit,
  total,
  open,
  onOpen,
  onChange,
  buttonRef,
}: {
  hl: Highlight
  lit: number
  total: number
  open: boolean
  onOpen: (o: boolean) => void
  onChange: Change
  buttonRef: React.RefObject<HTMLButtonElement | null>
}) {
  const on = active(hl)
  const label = (id: PresetId) => PRESETS.find((p) => p.id === id)!.label
  const drop = (patch: Partial<Highlight>) => onChange({ ...hl, ...patch })
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      <Button
        ref={buttonRef}
        variant="outline"
        size="sm"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={open ? "map-hl-pop" : undefined}
        data-on={on}
        className="h-7 px-2.5 data-[on=true]:border-ink data-[on=true]:bg-ink data-[on=true]:text-surface data-[on=true]:hover:bg-ink/88"
        onClick={() => onOpen(!open)}
      >
        <Funnel aria-hidden className="!size-3.5" />
        Highlight
      </Button>
      {on && (
        <>
          <ul className="contents" aria-label="Highlight conditions">
            {hl.presets.map((p) => (
              <li key={p} className="contents">
                <button type="button" className={chip} aria-label={`Remove ${label(p)}`} onClick={() => drop({ presets: hl.presets.filter((x) => x !== p) })}>
                  {label(p)}
                  <X aria-hidden className="size-3 shrink-0 text-ink-2" />
                </button>
              </li>
            ))}
            {hl.tags.map((t) => (
              <li key={t} className="contents">
                <button type="button" className={cn(chip, "font-mono font-medium")} aria-label={`Remove ${tagLabel(t)}`} onClick={() => drop({ tags: hl.tags.filter((x) => x !== t) })}>
                  <span className="truncate">{tagLabel(t)}</span>
                  <X aria-hidden className="size-3 shrink-0 text-ink-2" />
                </button>
              </li>
            ))}
            {hl.text.trim() && (
              <li className="contents">
                <button type="button" className={cn(chip, "font-mono font-medium")} aria-label={`Remove the text ${hl.text.trim()}`} onClick={() => drop({ text: "" })}>
                  <span className="truncate">&ldquo;{hl.text.trim()}&rdquo;</span>
                  <X aria-hidden className="size-3 shrink-0 text-ink-2" />
                </button>
              </li>
            )}
            {hl.any && (
              <li className="contents">
                <button type="button" className={chip} aria-label="Remove match any: match all conditions" onClick={() => drop({ any: false })}>
                  Match any
                  <X aria-hidden className="size-3 shrink-0 text-ink-2" />
                </button>
              </li>
            )}
            {hl.chain && (
              <li className="contents">
                <button type="button" className={chip} aria-label="Remove also what they run on" onClick={() => drop({ chain: false })}>
                  Also what they run on
                  <X aria-hidden className="size-3 shrink-0 text-ink-2" />
                </button>
              </li>
            )}
          </ul>
          <span role="status" className="whitespace-nowrap px-1 text-[0.8125rem] text-ink-2">
            <span className="tabular font-mono font-bold text-ink">{lit}</span> of <span className="tabular">{total}</span> lit
          </span>
          <Button variant="ghost" size="sm" className="h-7 px-2" onClick={() => onChange({ ...EMPTY, presets: [], tags: [] })}>
            Clear
          </Button>
        </>
      )}
    </div>
  )
}

// HighlightPopover: the conditions. A popover under the button on a wide
// screen, a bottom sheet over the lower part of the map on a phone. It is not
// modal: the map stays live behind it and shows each change at once.
export function HighlightPopover({
  hl,
  counts,
  maintUnknown,
  tags,
  onChange,
  onClose,
  buttonRef,
}: {
  hl: Highlight
  counts: Record<PresetId, number>
  maintUnknown: boolean
  tags: string[]
  onChange: Change
  onClose: (refocus: boolean) => void
  buttonRef: React.RefObject<HTMLButtonElement | null>
}) {
  const box = useRef<HTMLDivElement>(null)
  const text = useRef<HTMLInputElement>(null)
  const ids = useId()

  useEffect(() => {
    // The text field first on a desk; on a phone that would raise the
    // keyboard over the presets, so the sheet itself takes focus.
    if (window.matchMedia("(min-width: 640px)").matches) text.current?.focus()
    else box.current?.focus()
    const down = (e: PointerEvent) => {
      const t = e.target as Node
      if (box.current?.contains(t) || buttonRef.current?.contains(t)) return
      onClose(false)
    }
    document.addEventListener("pointerdown", down)
    return () => document.removeEventListener("pointerdown", down)
  }, [onClose, buttonRef])

  const toggle = <T,>(xs: T[], x: T) => (xs.includes(x) ? xs.filter((y) => y !== x) : [...xs, x])
  const lbl = "text-[0.75rem] font-semibold text-ink-2"

  return (
    <>
      <div aria-hidden className="fixed inset-0 z-30 bg-ink/20 sm:hidden" />
      <div
        id="map-hl-pop"
        ref={box}
        role="dialog"
        aria-label="Highlight"
        tabIndex={-1}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            e.stopPropagation()
            onClose(true)
          }
        }}
        className={cn(
          "pointer-events-auto z-40 border-rule-strong bg-surface text-ink outline-none",
          "fixed inset-x-0 bottom-0 max-h-[70dvh] overflow-y-auto border-t",
          "sm:absolute sm:inset-x-auto sm:bottom-auto sm:left-0 sm:top-[calc(100%+0.375rem)] sm:max-h-[calc(100dvh-10rem)] sm:w-[26.25rem] sm:rounded-sm sm:border",
        )}
      >
        <div className="flex items-center gap-2 border-b border-rule px-3 py-2.5 sm:hidden">
          <h3 className="flex-1 text-[0.9375rem] font-bold">Highlight</h3>
          <Button variant="ghost" size="sm" onClick={() => onChange({ ...EMPTY, presets: [], tags: [] })} disabled={!active(hl) && !hl.any && !hl.chain}>
            Clear
          </Button>
          <Button size="sm" className="bg-ink text-surface hover:bg-ink/88" onClick={() => onClose(true)}>
            Done
          </Button>
        </div>

        <div className="border-b border-rule px-3 py-2.5">
          <label htmlFor={`${ids}-q`} className="sr-only">
            Text in the name, id, kind, address or a tag
          </label>
          <span className="relative block">
            <Search aria-hidden className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-ink-2" />
            <Input
              ref={text}
              id={`${ids}-q`}
              type="search"
              mono={false}
              value={hl.text}
              maxLength={200}
              onChange={(e) => onChange({ ...hl, text: e.target.value }, "type")}
              placeholder="Name, id, kind, address or tag"
              autoComplete="off"
              spellCheck={false}
              className="pl-8"
            />
          </span>
        </div>

        <div className="grid gap-2 border-b border-rule px-3 py-2.5">
          <span id={`${ids}-p`} className={lbl}>
            Presets
          </span>
          <div role="group" aria-labelledby={`${ids}-p`} className="grid grid-cols-2 gap-1.5">
            {PRESETS.map((p) => {
              const I = PRESET_ICON[p.id]
              const pressed = hl.presets.includes(p.id)
              const unknown = p.id === "maint" && maintUnknown
              return (
                <button
                  key={p.id}
                  type="button"
                  aria-pressed={pressed}
                  title={unknown ? "Maintenance windows could not be loaded" : undefined}
                  onClick={() => onChange({ ...hl, presets: toggle(hl.presets, p.id) })}
                  className="group flex h-8 min-w-0 items-center gap-2 rounded-sm border border-rule-strong bg-surface px-2 text-left text-[0.8125rem] font-semibold hover:border-ink hover:bg-sunk focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring aria-pressed:border-ink aria-pressed:bg-ink aria-pressed:text-surface"
                >
                  <I aria-hidden strokeWidth={1.75} className="size-3.5 shrink-0 text-ink-2 group-aria-pressed:text-surface" />
                  <span className="min-w-0 flex-1 truncate">{p.label}</span>
                  <span className="tabular font-mono text-[0.75rem] font-medium text-ink-3 group-aria-pressed:text-surface">
                    {unknown ? "?" : counts[p.id]}
                  </span>
                </button>
              )
            })}
          </div>
        </div>

        <div className="grid gap-2 border-b border-rule px-3 py-2.5">
          <span id={`${ids}-t`} className={lbl}>
            Tags
          </span>
          {tags.length === 0 ? (
            <p className="text-[0.8125rem] text-ink-3">No node on the map has a tag yet</p>
          ) : (
            <div role="group" aria-labelledby={`${ids}-t`} className="flex max-h-40 flex-wrap gap-1.5 overflow-y-auto">
              {tags.map((t) => (
                <button
                  key={t}
                  type="button"
                  aria-pressed={hl.tags.includes(t)}
                  onClick={() => onChange({ ...hl, tags: toggle(hl.tags, t) })}
                  className={cn(chip, "font-mono font-medium aria-pressed:border-ink aria-pressed:bg-ink aria-pressed:text-surface")}
                >
                  <span className="truncate">{tagLabel(t)}</span>
                </button>
              ))}
            </div>
          )}
        </div>

        <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2 px-3 py-2.5">
          <span role="group" aria-label="Combine the conditions" className="flex">
            <button type="button" className="seg" aria-pressed={!hl.any} onClick={() => onChange({ ...hl, any: false })}>
              Match all
            </button>
            <button type="button" className="seg" aria-pressed={hl.any} onClick={() => onChange({ ...hl, any: true })}>
              Match any
            </button>
          </span>
          <span className="flex items-center gap-1">
            <Switch
              checked={hl.chain}
              onCheckedChange={(v) => onChange({ ...hl, chain: v })}
              aria-labelledby={`${ids}-c`}
              aria-describedby={`${ids}-cd`}
            />
            <span id={`${ids}-c`} className="text-[0.8125rem]">
              Also light what they run on
            </span>
            <span id={`${ids}-cd`} className="sr-only">
              Shows what each match runs on, is powered by or reaches the network via, at half strength
            </span>
          </span>
        </div>
      </div>
    </>
  )
}
