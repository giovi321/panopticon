import { useMemo, useState } from "react"
import { X } from "lucide-react"
import { SignInAgain } from "@/components/sign-in-again"
import { Switch } from "@/components/ui/switch"
import { Input, Select } from "@/components/ui/input"
import { Picker, usePickCatalog } from "@/components/picker"
import { TimeChart, type ChartLine } from "@/components/time-chart"
import { useJSON } from "@/lib/data"
import { MAX_LINES, readSeries, type SeriesSettings } from "@/lib/cards"
import { levelsFor } from "@/lib/gauge"
import { level, type Rule, type RuleNode } from "@/lib/rules"
import { sourceLabel, sourceOption, type HistorySources } from "@/lib/ruletest"
import { sourceChoices } from "@/lib/history-sources"
import { RANGES, fmt, rangeOf, seriesURL, stats, useSeries, type Series } from "@/lib/series"
import { cn } from "@/lib/utils"
import { CardPlate } from "@/dashboard/plate"
import { FieldLabel, Segmented } from "@/dashboard/pickers"
import { customTitle, type CardType, type DashboardData } from "@/dashboard/registry"

// Time series: one item of up to six nodes over the last hour to 7 days,
// from the history sources (own history by default). One line in ink, the
// others grey, each named at its end; the rule's level as a dashed limit.

const POINTS = 180

const rulesOf = (data: DashboardData) => (Array.isArray(data.rules.data) ? (data.rules.data as unknown as Rule[]) : null)

// chartLimit is the warning level (else the critical one) of the rules that
// select the item on any of the chart's nodes, the lowest of them.
export function chartLimit(rules: Rule[] | null, nodes: string[], key: string, infos: RuleNode[]): { value: number; rule: string } | null {
  let best: { value: number; rule: string } | null = null
  for (const n of nodes) {
    const l = levelsFor(rules, n, key, infos.find((i) => i.id === n))
    const v = l.warn ?? l.crit
    if (v !== null && !l.below && (best === null || v < best.value)) best = { value: v, rule: l.from ?? "" }
  }
  return best
}

// orderLines puts the ink line first in the style order and keeps the rest
// in the card's node order, so a line keeps its look when another node is
// added or removed.
export function orderLines(series: Series[], nodes: string[], ink: string, names: Map<string, string>): ChartLine[] {
  const rest = nodes.filter((n) => n !== ink)
  const styleOf = (n: string) => (n === ink ? 0 : 1 + rest.indexOf(n))
  return series
    .filter((s) => nodes.includes(s.node))
    .map((s) => ({ series: s, name: names.get(s.node) ?? s.node, style: styleOf(s.node) }))
    .sort((a, b) => a.style - b.style)
}

function SeriesView({ settings, data, headingId, preview }: { settings: SeriesSettings; data: DashboardData; headingId: string; preview?: boolean }) {
  const [table, setTable] = useState(false)
  const url = settings.key && settings.nodes.length ? seriesURL({ nodes: settings.nodes, keys: [settings.key], range: settings.range, points: POINTS, source: settings.source }) : ""
  const res = useSeries(url, settings.range, data.tick)
  const nodes = useJSON<RuleNode[]>("/api/nodes", data.tick)
  const history = useJSON<HistorySources>("/api/history/sources", 0)
  const names = useMemo(() => new Map((nodes.data ?? []).map((n) => [n.id, n.name])), [nodes.data])
  const range = rangeOf(settings.range)
  const all = res.data?.series ?? []
  const drawn = all.filter((s) => s.source !== "none")
  const lines = orderLines(drawn, settings.nodes, settings.ink, names)
  const unit = all.find((s) => s.unit)?.unit
  const itemName = all.find((s) => s.name)?.name ?? settings.key
  const limit = settings.limit ? chartLimit(rulesOf(data), settings.nodes, settings.key, nodes.data ?? []) : null
  const title = settings.title ?? `${itemName || "Time series"}, ${range.words}`
  const missing = all.filter((s) => s.source === "none")
  const label = `${itemName}${unit ? ` in ${unit}` : ""} over the ${range.words} for ${settings.nodes.length} ${settings.nodes.length === 1 ? "node" : "nodes"}`
  const summary = lines
    .map((l) => {
      const st = stats(l.series)
      return `${l.name}: now ${fmt(st.last)}, from ${fmt(st.min)} to ${fmt(st.max)}`
    })
    .join("; ")

  return (
    <CardPlate headingId={headingId} title={title} count={settings.nodes.length ? `${settings.nodes.length} ${settings.nodes.length === 1 ? "node" : "nodes"}` : undefined}>
      {!url ? (
        <p className="text-sm text-ink-2">Choose an item and at least one node in the card settings.</p>
      ) : res.signedOut ? (
        <SignInAgain />
      ) : res.off ? (
        <p className="text-sm text-ink-2">No history source is configured, so there is nothing to draw. Keep the own history on under Settings &gt; History sources, or add a Home Assistant or OpenObserve integration under Settings &gt; Integrations and list it there.</p>
      ) : res.error && !res.data ? (
        <p className="text-sm text-blaze">Could not load the history: {res.error}</p>
      ) : !res.data ? (
        <span aria-hidden className="skeleton h-full! min-h-16 w-full" />
      ) : lines.length === 0 ? (
        <p className="text-sm text-ink-2">No history for {settings.key} yet. {missing[0]?.note}</p>
      ) : (
        <div className="flex h-full min-h-0 flex-col">
          <p className="sr-only">
            {label}. {summary}.{limit ? ` Limit ${fmt(limit.value)}.` : ""}
          </p>
          <div className={cn("min-h-0 flex-1", preview ? "h-56 flex-none" : "min-h-44")}>
            {table ? (
              <SeriesTable lines={lines} unit={unit} />
            ) : (
              <TimeChart lines={lines} from={res.data.from} to={res.data.to} unit={unit} limit={limit?.value ?? null} label={label} fixed={{ min: settings.yMin, max: settings.yMax }} />
            )}
          </div>
          <div className="mt-1 flex items-baseline gap-3 text-[0.6875rem] text-ink-3">
            <span className="min-w-0 truncate">
              {sourceLine(lines.map((l) => l.series), res.data?.labels ?? history.data?.labels)}
              {missing.length > 0 && `; nothing for ${missing.map((m) => names.get(m.node) ?? m.node).join(", ")}`}
            </span>
            <button type="button" className="ml-auto shrink-0 font-semibold text-ink underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink" onClick={() => setTable(!table)}>
              {table ? "Show chart" : "Show table"}
            </button>
          </div>
        </div>
      )}
    </CardPlate>
  )
}

function sourceLine(series: Series[], labels?: Record<string, string>): string {
  const by = new Map<string, number>()
  for (const s of series) by.set(s.source, (by.get(s.source) ?? 0) + 1)
  const parts = [...by.keys()].map((k) => sourceLabel(k, labels))
  return `From ${parts.join(" and ")}`
}

function SeriesTable({ lines, unit }: { lines: ChartLine[]; unit?: string }) {
  return (
    <div className="h-full overflow-auto">
      <table className="w-full text-left text-[0.8125rem]">
        <caption className="sr-only">Values per node{unit ? `, in ${unit}` : ""}</caption>
        <thead>
          <tr className="border-b border-rule-strong text-[0.75rem] text-ink-2">
            <th scope="col" className="py-1 pr-2 font-semibold">
              Node
            </th>
            {["Now", "Low", "High", "Mean"].map((h) => (
              <th key={h} scope="col" className="py-1 pl-2 text-right font-semibold">
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {lines.map((l) => {
            const st = stats(l.series)
            return (
              <tr key={l.series.item} className="border-b border-rule">
                <th scope="row" className="py-1 pr-2 font-mono font-medium">
                  {l.name}
                </th>
                {[st.last, st.min, st.max, st.mean].map((v, i) => (
                  <td key={i} className="tabular py-1 pl-2 text-right font-mono">
                    {fmt(v)}
                  </td>
                ))}
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

function SeriesEditor({ idPrefix, settings, onChange, data }: { idPrefix: string; settings: SeriesSettings; onChange: (s: SeriesSettings) => void; data: DashboardData }) {
  const { catalog, loading, error } = usePickCatalog(0)
  const sources = useJSON<HistorySources>("/api/history/sources", 0)
  const order = sources.data?.order ?? []
  const labels = sources.data?.labels
  const names = new Map(catalog.nodes.map((n) => [n.id, n.name]))
  const limit = chartLimit(rulesOf(data), settings.nodes, settings.key, catalog.nodes)
  const withKey = new Set(catalog.items.filter((i) => i.kind === "number" && i.key === settings.key).map((i) => i.node))
  const addable = catalog.nodes.map((n) => n.id).filter((id) => withKey.has(id) && !settings.nodes.includes(id))
  const setNodes = (nodes: string[]) => onChange({ ...settings, nodes, ink: nodes.includes(settings.ink) ? settings.ink : (nodes[0] ?? "") })
  return (
    <div className="space-y-4">
      <div className="space-y-4">
        <div className="min-w-0">
          <FieldLabel htmlFor={`${idPrefix}-key`}>Item</FieldLabel>
          <Picker
            id={`${idPrefix}-key`}
            mode="key"
            numbersOnly
            catalog={catalog}
            loading={loading}
            error={error}
            value={settings.key ? { node: "", key: settings.key } : null}
            placeholder="Choose an item"
            onChange={(v) => v && v.key && onChange({ ...settings, key: v.key })}
          />
        </div>
        <div>
          <p className="mb-1 text-[0.75rem] font-semibold text-ink-2">Range</p>
          <Segmented label="Range" value={settings.range} options={RANGES.map((r) => ({ id: r.id, label: r.label }))} onChange={(range) => onChange({ ...settings, range })} />
        </div>
      </div>
      <div>
        <p id={`${idPrefix}-nodes-l`} className="mb-1 text-[0.75rem] font-semibold text-ink-2">
          Nodes
        </p>
        <ul aria-labelledby={`${idPrefix}-nodes-l`} className="flex flex-wrap gap-1.5">
          {settings.nodes.map((n) => (
            <li key={n} className="inline-flex h-8 items-center gap-1 border border-rule-strong bg-surface pl-2 font-mono text-[0.8125rem]">
              {names.get(n) ?? n}
              <button type="button" className="grid size-7 place-content-center text-ink-2 hover:text-ink" aria-label={`Remove ${names.get(n) ?? n}`} onClick={() => setNodes(settings.nodes.filter((x) => x !== n))}>
                <X className="size-3.5" aria-hidden />
              </button>
            </li>
          ))}
        </ul>
        {settings.nodes.length < MAX_LINES && (
          <div className="mt-2 flex items-center gap-2">
            <label htmlFor={`${idPrefix}-add`} className="sr-only">
              Node to add
            </label>
            <div className="min-w-0 flex-1">
              <Picker
                id={`${idPrefix}-add`}
                mode="node"
                catalog={catalog}
                loading={loading}
                error={error}
                only={addable}
                value={null}
                placeholder={settings.key ? "Add a node" : "Choose an item first"}
                disabled={!settings.key}
                describedBy={`${idPrefix}-nodes-l`}
                onChange={(v) => v && v.node && setNodes([...settings.nodes, v.node])}
              />
            </div>
          </div>
        )}
        <p className="mt-1 text-[0.75rem] text-ink-3">Up to {MAX_LINES} lines. One is drawn in ink, the rest in grey.</p>
      </div>
      {settings.nodes.length > 1 && (
        <div>
          <FieldLabel htmlFor={`${idPrefix}-ink`}>Line drawn in ink</FieldLabel>
          <Picker
            id={`${idPrefix}-ink`}
            mode="node"
            catalog={catalog}
            loading={loading}
            error={error}
            only={settings.nodes}
            value={settings.ink ? { node: settings.ink } : null}
            onChange={(v) => v && v.node && onChange({ ...settings, ink: v.node })}
          />
        </div>
      )}
      <div>
        <FieldLabel htmlFor={`${idPrefix}-source`}>History from</FieldLabel>
        <Select id={`${idPrefix}-source`} value={settings.source} onChange={(e) => onChange({ ...settings, source: e.target.value })}>
          {sourceChoices(sources.data).map((s) => (
            <option key={s} value={s}>
              {sourceOption(s, order, labels)}
            </option>
          ))}
          {settings.source !== "auto" && !order.includes(settings.source) && <option value={settings.source}>{sourceOption(settings.source, order, labels)} (not configured)</option>}
        </Select>
        {sources.data && !sources.data.enabled && <p className="mt-1 text-[0.75rem] font-semibold text-blaze">No history source is configured on this Panopticon.</p>}
      </div>
      <div>
        <p className="mb-1 text-[0.75rem] font-semibold text-ink-2">Value axis</p>
        <div className="grid grid-cols-2 gap-2.5">
          {([["yMin", "Lowest value"], ["yMax", "Highest value"]] as const).map(([k, label]) => (
            <div key={k} className="min-w-0">
              <FieldLabel htmlFor={`${idPrefix}-${k}`}>{label}</FieldLabel>
              <Input
                id={`${idPrefix}-${k}`}
                type="number"
                step="any"
                value={settings[k] ?? ""}
                placeholder="from the data"
                onChange={(e) => onChange({ ...settings, [k]: e.target.value === "" ? null : Number(e.target.value) })}
              />
            </div>
          ))}
        </div>
        <p className="mt-1 text-[0.75rem] text-ink-3">Empty fields scale to the data. Fix both to compare cards on the same axis.</p>
      </div>
      <div className="flex items-center justify-between gap-3 text-sm">
        <label htmlFor={`${idPrefix}-limit`}>
          <span className="block font-semibold">Limit line</span>
          <span className="block text-xs text-ink-2">
            {limit ? (
              <>
                From the rule "{limit.rule || "table mark"}" <span className="font-mono">{level(`[VALUE] > ${limit.value}`)}</span>
              </>
            ) : (
              "No rule selects this item"
            )}
          </span>
        </label>
        <Switch id={`${idPrefix}-limit`} checked={settings.limit} onCheckedChange={(on) => onChange({ ...settings, limit: on })} />
      </div>
    </div>
  )
}

export const timeseriesCard: CardType<SeriesSettings> = {
  type: "timeseries",
  label: "Time series",
  description: "One item over 1 h to 7 d, for up to six nodes",
  group: "Figures",
  size: { initial: { w: 6, h: 5 }, min: { w: 3, h: 3 }, maxH: 12 },
  read: (raw) => readSeries(raw, customTitle(raw)),
  title: (s) => s.title ?? (s.key ? `${s.key}, ${rangeOf(s.range).words}` : "Time series"),
  summary: (s) => (s.nodes.length ? `${s.nodes.length} ${s.nodes.length === 1 ? "node" : "nodes"}` : "no node chosen"),
  Thumb: () => (
    <svg viewBox="0 0 72 48" aria-hidden className="thumb">
      <path d="M6 14h60" className="thumb-dash" />
      <path d="M6 36l10-6 8 4 10-14 8 10 10-6 14 4" className="thumb-accent" />
      <path d="M6 40l12-2 10 1 12-4 12 2 14-1" />
    </svg>
  ),
  View: ({ settings, data, headingId, preview }) => <SeriesView settings={settings} data={data} headingId={headingId} preview={preview} />,
  Editor: (p) => <SeriesEditor {...p} />,
}
