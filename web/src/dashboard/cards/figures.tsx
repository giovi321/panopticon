import { Switch } from "@/components/ui/switch"
import { cn } from "@/lib/utils"
import { customTitle, type CardType } from "@/dashboard/registry"
import { METRICS, ZERO_IS_QUIET, figure, type Figure, type Metric } from "@/dashboard/cards/stat"
import { useFoldCount } from "@/dashboard/fold"

// Figures: a compact strip of the stat metrics that shows only the ones
// that are not zero, and one quiet line when all of them are.

type FiguresSettings = { title?: string; metrics: Metric[] }

const readMetrics = (list: unknown): Metric[] => {
  if (!Array.isArray(list)) return [...ZERO_IS_QUIET]
  return ZERO_IS_QUIET.filter((m) => list.includes(m))
}

export const figuresCard: CardType<FiguresSettings> = {
  type: "figures",
  label: "Figures strip",
  description: "Only the figures that are not zero, one line when all are",
  group: "Figures",
  sizing: "content",
  size: { initial: { w: 6, h: 1 }, min: { w: 3, h: 1 }, maxH: 3 },
  read: (raw) => ({ title: customTitle(raw), metrics: readMetrics(raw.metrics) }),
  title: (s) => s.title ?? "Figures",
  summary: (s) => `${s.metrics.length} ${s.metrics.length === 1 ? "figure" : "figures"}`,
  Thumb: () => (
    <svg viewBox="0 0 72 48" aria-hidden className="thumb">
      <path d="M6 18h60v14H6z" />
      <text x="12" y="29" className="thumb-text">
        2
      </text>
      <path d="M32 25h10M48 25h10" />
    </svg>
  ),
  View: ({ settings, data, headingId }) => {
    const all = settings.metrics.map((m) => ({ m, f: figure(m, data, true) }))
    const loading = all.some((x) => x.f === null)
    const failed = data.hosts.error || data.issues.error
    const shown = all.filter((x): x is { m: Metric; f: Figure } => x.f !== null && !x.f.quiet)
    useFoldCount(loading ? undefined : shown.length, { one: "figure", many: "figures" })
    return (
      <section aria-labelledby={headingId} className="card-plate flex h-full min-w-0 items-center border border-rule-strong bg-surface px-3 py-2">
        <h2 id={headingId} className="sr-only">
          {settings.title ?? "Figures"}
        </h2>
        {failed ? (
          <p className="text-sm text-blaze">Could not load: {failed}</p>
        ) : loading ? (
          <span aria-hidden className="skeleton h-6! w-40" />
        ) : shown.length === 0 ? (
          <p className="text-sm text-ink-3">All clear: nothing open, every host answers and reports on time</p>
        ) : (
          <ul className="flex min-w-0 flex-wrap items-baseline gap-x-6 gap-y-1">
            {shown.map(({ m, f }) => (
              <li key={m} className="flex min-w-0 items-baseline gap-2" title={f.context}>
                <span className={cn("tabular font-mono text-2xl font-bold leading-none", f.tone === "blaze" && "text-blaze", f.tone === "ochre" && "text-ochre")}>{f.value}</span>
                <span className="text-sm font-semibold">{METRICS.find((x) => x.id === m)!.heading}</span>
                <span className="max-w-64 truncate text-xs text-ink-2">{f.context}</span>
              </li>
            ))}
          </ul>
        )}
      </section>
    )
  },
  Editor: ({ idPrefix, settings, onChange }) => (
    <fieldset className="space-y-3">
      <legend className="mb-1 text-[0.75rem] font-semibold text-ink-2">Figures in the strip</legend>
      {ZERO_IS_QUIET.map((m) => (
        <div key={m} className="flex items-center justify-between gap-3 text-sm">
          <label htmlFor={`${idPrefix}-${m}`} className="font-semibold">
            {METRICS.find((x) => x.id === m)!.label}
          </label>
          <Switch
            id={`${idPrefix}-${m}`}
            checked={settings.metrics.includes(m)}
            onCheckedChange={(on) => onChange({ ...settings, metrics: ZERO_IS_QUIET.filter((x) => (x === m ? on : settings.metrics.includes(x))) })}
          />
        </div>
      ))}
    </fieldset>
  ),
}
