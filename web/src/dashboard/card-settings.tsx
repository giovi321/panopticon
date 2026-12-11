import { useState, type KeyboardEvent } from "react"
import { Copy, Minus, Plus, RotateCcw, SlidersHorizontal, Trash2 } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Dialog } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { COLUMNS, MAX_CARD_CSS, checkCSS, previewSelector, scopeCSS, type Card, type CardSettings } from "@/lib/dashboard"
import { cn } from "@/lib/utils"
import { cardType, normalizeCard, type CardType, type DashboardData } from "@/dashboard/registry"
import { limitsOf } from "@/dashboard/edit-grid"
import { CardBody } from "@/dashboard/view"

type Tab = "card" | "size" | "advanced"

// CardSettingsDialog edits one card: its title and the type's own settings,
// its size, and (in advanced mode) its CSS, with a live preview on the
// right. "Save card" puts the change in the draft; Done saves the dashboard.
export function CardSettingsDialog({
  card,
  advanced,
  data,
  onSave,
  onRemove,
  onDuplicate,
  onClose,
}: {
  card: Card
  advanced: boolean
  data: DashboardData
  onSave: (c: Card) => void
  onRemove: () => void
  onDuplicate: (c: Card) => void
  onClose: () => void
}) {
  const t = cardType(card.type)
  const [raw, setRaw] = useState<CardSettings>(card.settings)
  const [w, setW] = useState(card.w)
  const [h, setH] = useState(card.h)
  const [css, setCSS] = useState(card.css)
  const [tab, setTab] = useState<Tab>("card")
  const lim = limitsOf(card)
  const cssError = checkCSS(css, MAX_CARD_CSS)
  const tabs: { id: Tab; label: string }[] = [
    { id: "card", label: "Card" },
    { id: "size", label: "Size" },
    ...(advanced ? [{ id: "advanced" as Tab, label: "Advanced" }] : []),
  ]
  const draft: Card = { ...card, settings: raw, w, h, css }
  const typed = t?.read(raw)
  const defaultTitle = t ? t.title(t.read({ ...raw, title: undefined })) : card.type
  const idp = `cs-${card.id}`

  const onTabKey = (e: KeyboardEvent) => {
    const i = tabs.findIndex((x) => x.id === tab)
    const j = e.key === "ArrowRight" ? (i + 1) % tabs.length : e.key === "ArrowLeft" ? (i - 1 + tabs.length) % tabs.length : -1
    if (j < 0) return
    e.preventDefault()
    setTab(tabs[j].id)
    document.getElementById(`${idp}-tab-${tabs[j].id}`)?.focus()
  }

  const applied = (): Card => {
    const settings = { ...normalizeCard({ ...card, settings: raw }).settings }
    if (typeof settings.title !== "string" || !settings.title.trim()) delete settings.title
    return { ...card, settings, w, h, css: css.trim() ? css : "" }
  }
  const save = () => onSave(applied())

  return (
    <Dialog
      open
      onClose={onClose}
      title={`Card settings: ${t?.label ?? card.type}`}
      titleIcon={<SlidersHorizontal className="size-4 text-ink-2" aria-hidden />}
      className="w-[min(60rem,calc(100vw-2rem))]"
      footer={
        <>
          <Button type="button" variant="ghost" className="text-blaze hover:text-blaze" onClick={onRemove}>
            <Trash2 aria-hidden />
            Remove card
          </Button>
          <Button type="button" variant="ghost" onClick={() => onDuplicate(applied())} disabled={!!cssError}>
            <Copy aria-hidden />
            Duplicate
          </Button>
          <span className="ml-auto" />
          <Button type="button" variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="button" onClick={save} disabled={!!cssError}>
            Save card
          </Button>
        </>
      }
    >
      <div className="grid min-h-0 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.1fr)]">
        <div className="min-w-0 border-rule lg:border-r">
          <div role="tablist" aria-label="Card settings" className="flex gap-5 border-b border-rule px-4" onKeyDown={onTabKey}>
            {tabs.map((x) => (
              <button
                key={x.id}
                type="button"
                role="tab"
                id={`${idp}-tab-${x.id}`}
                aria-selected={tab === x.id}
                aria-controls={`${idp}-panel`}
                tabIndex={tab === x.id ? 0 : -1}
                onClick={() => setTab(x.id)}
                className={cn(
                  "-mb-px border-b-[3px] pt-2.5 pb-2 text-sm",
                  tab === x.id ? "border-ink font-bold text-ink" : "border-transparent font-semibold text-ink-2 hover:text-ink",
                )}
              >
                {x.label}
              </button>
            ))}
          </div>
          <div role="tabpanel" id={`${idp}-panel`} aria-labelledby={`${idp}-tab-${tab}`} className="space-y-5 p-4">
            {tab === "card" && (
              <>
                <div>
                  <label htmlFor={`${idp}-title`} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
                    Title
                  </label>
                  <Input
                    id={`${idp}-title`}
                    mono={false}
                    maxLength={60}
                    value={typeof raw.title === "string" ? raw.title : ""}
                    placeholder={defaultTitle}
                    onChange={(e) => setRaw({ ...raw, title: e.target.value })}
                  />
                  <p className="mt-1 text-[0.75rem] text-ink-3">Empty uses "{defaultTitle}".</p>
                </div>
                {t?.Editor && typed && <t.Editor idPrefix={idp} settings={typed} data={data} size={{ w, h }} onChange={(next) => setRaw(stored(t, raw, next))} />}
              </>
            )}
            {tab === "size" && (
              <>
                <Stepper id={`${idp}-w`} label="Width in columns" value={w} min={lim.min.w} max={COLUMNS} onChange={setW} />
                <Stepper id={`${idp}-h`} label="Height in rows" value={h} min={lim.min.h} max={lim.maxH} onChange={setH} />
                <p className="text-sm text-ink-2">
                  A wide screen has 12 columns and rows of 56 px. The height is the most a card takes: a chart, gauge, stack light or map is
                  always this high; a list is as high as its content up to this height and folds the rest behind Show all. On a phone a card
                  takes the full width, or half when it is 3 columns wide or less.
                </p>
              </>
            )}
            {tab === "advanced" && (
              <>
                <div>
                  <label htmlFor={`${idp}-css`} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
                    CSS for this card
                  </label>
                  <textarea
                    id={`${idp}-css`}
                    value={css}
                    onChange={(e) => setCSS(e.target.value)}
                    spellCheck={false}
                    rows={10}
                    placeholder={":scope { border-color: var(--ochre); }\nh2 { font-size: 1rem; }"}
                    aria-invalid={cssError ? true : undefined}
                    aria-describedby={`${idp}-css-help`}
                    className="block w-full resize-y rounded-sm border border-rule-strong bg-surface p-2.5 font-mono text-[0.8125rem] leading-5 text-ink placeholder:text-ink-3 hover:border-ink aria-[invalid=true]:border-blaze"
                  />
                  <p id={`${idp}-css-help`} className={cn("mt-1 text-[0.8125rem]", cssError ? "font-semibold text-blaze" : "text-ink-3")}>
                    {cssError ?? "Rules apply inside this card only; :scope is the card. url() may point only at this server or a data:image. @import is refused."}
                  </p>
                </div>
                <Button type="button" variant="outline" size="sm" disabled={!css} onClick={() => setCSS("")}>
                  <RotateCcw aria-hidden />
                  Reset card style
                </Button>
              </>
            )}
          </div>
        </div>
        <aside aria-label="Preview" className="min-w-0 bg-ground p-4">
          <p className="mb-2 text-xs font-semibold text-ink-2">Preview</p>
          {advanced && !cssError && <style>{scopeCSS(css, previewSelector(card.id))}</style>}
          <div data-card-preview={card.id} className="dash-preview" style={{ minHeight: Math.min(h, 8) * 56 }} inert>
            <CardBody card={draft} data={data} preview />
          </div>
        </aside>
      </div>
    </Dialog>
  )
}

// stored is the card's settings after the editor changed them: the type's
// own stored form when it has one (the card's title input stays as typed),
// else the old settings with the changes laid over them.
function stored(t: CardType, raw: CardSettings, next: CardSettings): CardSettings {
  if (!t.write) return { ...raw, ...next }
  const out = t.write(next)
  if (raw.title !== undefined) out.title = raw.title
  return out
}

function Stepper({ id, label, value, min, max, onChange }: { id: string; label: string; value: number; min: number; max: number; onChange: (v: number) => void }) {
  const set = (v: number) => onChange(Math.max(min, Math.min(max, Math.round(v) || min)))
  return (
    <div>
      <label htmlFor={id} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
        {label}
      </label>
      <div className="flex items-center gap-1.5">
        <Button type="button" variant="outline" size="icon" className="size-9" onClick={() => set(value - 1)} disabled={value <= min} aria-label={`${label}: one less`}>
          <Minus aria-hidden />
        </Button>
        <Input id={id} type="number" min={min} max={max} value={value} onChange={(e) => set(Number(e.target.value))} className="w-16 text-center" />
        <Button type="button" variant="outline" size="icon" className="size-9" onClick={() => set(value + 1)} disabled={value >= max} aria-label={`${label}: one more`}>
          <Plus aria-hidden />
        </Button>
        <span className="ml-1 text-xs text-ink-3">
          {min} to {max}
        </span>
      </div>
    </div>
  )
}
