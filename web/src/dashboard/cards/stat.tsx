import { Select } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { ago, sortIssues, splitInformational, type Issue } from "@/lib/issues"
import type { Host } from "@/lib/hosts"
import { cn } from "@/lib/utils"
import { CardPlate } from "@/dashboard/plate"
import { customTitle, type CardType, type DashboardData } from "@/dashboard/registry"

// Stat tile: one figure with a line of context. The figure takes a signal
// colour only when it asks for a decision: blaze for down and critical,
// ochre for stale and warning.

export type Metric = "hosts.total" | "hosts.down" | "hosts.stale" | "hosts.oldest" | "issues.open" | "issues.critical" | "rules.enabled"

type StatSettings = { title?: string; metric: Metric; hideZero: boolean }

export type Figure = {
  value: string
  unit?: string
  context: string
  tone?: "blaze" | "ochre"
  mono?: boolean
  // quiet: the figure is 0 on a metric where 0 is the good answer and the
  // owner asked for zeros to be hidden.
  quiet?: boolean
}

// ZERO_IS_QUIET lists the metrics where 0 means nothing to look at. The
// other metrics (hosts up, oldest report, rules switched on) never collapse.
export const ZERO_IS_QUIET: Metric[] = ["issues.open", "issues.critical", "hosts.down", "hosts.stale"]

// countWords joins the non-zero parts of a count line: "3 warning" rather
// than "0 critical, 3 warning".
export function countWords(parts: [number, string][], hideZero: boolean): string {
  return parts
    .filter(([n]) => !hideZero || n > 0)
    .map(([n, w]) => `${n} ${w}`)
    .join(", ")
}

export const METRICS: { id: Metric; label: string; heading: string }[] = [
  { id: "issues.open", label: "Open issues", heading: "Open issues" },
  { id: "issues.critical", label: "Critical issues", heading: "Critical" },
  { id: "hosts.total", label: "Hosts up", heading: "Hosts" },
  { id: "hosts.down", label: "Hosts down", heading: "Hosts down" },
  { id: "hosts.stale", label: "Hosts stale or warning", heading: "Stale or warning" },
  { id: "hosts.oldest", label: "Oldest report", heading: "Oldest report" },
  { id: "rules.enabled", label: "Rules switched on", heading: "Rules" },
]

const names = (hs: Host[]) => hs.slice(0, 2).map((h) => h.name).join(", ") + (hs.length > 2 ? ` and ${hs.length - 2} more` : "")

// figure computes the tile from the shared data; null while it loads.
export function figure(metric: Metric, data: DashboardData, hideZero = true): Figure | null {
  const f = rawFigure(metric, data, hideZero)
  return f && hideZero && f.value === "0" && ZERO_IS_QUIET.includes(metric) ? { ...f, quiet: true } : f
}

function rawFigure(metric: Metric, data: DashboardData, hideZero: boolean): Figure | null {
  const hosts = data.hosts.data
  const issues = data.issues.data
  if (metric.startsWith("hosts.")) {
    if (!hosts) return null
    const down = hosts.filter((h) => h.state === "down")
    const stale = hosts.filter((h) => h.state === "stale" || h.state === "warning")
    switch (metric) {
      case "hosts.total": {
        const up = hosts.filter((h) => h.state === "up").length
        return { value: String(up), unit: `of ${hosts.length}`, context: hosts.length === up ? "All hosts up" : `${hosts.length - up} not up`, mono: true }
      }
      case "hosts.down":
        return { value: String(down.length), context: down.length ? `${names(down)}` : "Every host answers", tone: down.length ? "blaze" : undefined, mono: true }
      case "hosts.stale":
        return { value: String(stale.length), context: stale.length ? names(stale) : "Every host reports on time", tone: stale.length ? "ochre" : undefined, mono: true }
      case "hosts.oldest": {
        const seen = hosts.filter((h) => h.lastSeen).sort((a, b) => Date.parse(a.lastSeen!) - Date.parse(b.lastSeen!))
        const oldest = seen[0]
        if (!oldest) return { value: "–", context: "No host has reported yet" }
        const tone = oldest.state === "down" ? "blaze" : oldest.state === "stale" || oldest.state === "warning" ? "ochre" : undefined
        return { value: ago(oldest.lastSeen), context: oldest.name, tone, mono: true }
      }
    }
  }
  if (metric.startsWith("issues.")) {
    if (!issues) return null
    const open: Issue[] = splitInformational(sortIssues(issues)).regular
    const crit = open.filter((p) => p.severity === "critical")
    if (metric === "issues.critical") {
      return { value: String(crit.length), context: crit.length ? crit[0].title : "Nothing critical open", tone: crit.length ? "blaze" : undefined, mono: true }
    }
    const warn = open.length - crit.length
    return {
      value: String(open.length),
      context: open.length ? countWords([[crit.length, "critical"], [warn, "warning"]], hideZero) : "Nothing open",
      tone: crit.length ? "blaze" : warn ? "ochre" : undefined,
      mono: true,
    }
  }
  const rules = data.rules.data
  if (!Array.isArray(rules)) return null
  const on = rules.filter((r) => r.enabled).length
  return { value: String(on), unit: `of ${rules.length}`, context: on ? "Rules that can raise an issue" : "No rule can raise an issue", mono: true }
}

const metricOf = (raw: unknown): Metric => (METRICS.some((m) => m.id === raw) ? (raw as Metric) : "issues.open")

export const statCard: CardType<StatSettings> = {
  type: "stat",
  label: "Stat tile",
  description: "One figure with a line of context",
  group: "Figures",
  sizing: "content",
  size: { initial: { w: 3, h: 2 }, min: { w: 2, h: 2 }, maxH: 6 },
  read: (raw) => ({ title: customTitle(raw), metric: metricOf(raw.metric), hideZero: raw.hideZero !== false }),
  title: (s) => s.title ?? METRICS.find((m) => m.id === s.metric)!.heading,
  summary: (s) => METRICS.find((m) => m.id === s.metric)!.label.toLowerCase(),
  Thumb: () => (
    <svg viewBox="0 0 72 48" aria-hidden className="thumb">
      <path d="M8 12h22M8 38h34" />
      <text x="8" y="31" className="thumb-text">
        37
      </text>
    </svg>
  ),
  View: ({ settings, data, headingId }) => {
    const f = figure(settings.metric, data, settings.hideZero)
    const failed = settings.metric.startsWith("hosts.") ? data.hosts.error : settings.metric.startsWith("issues.") ? data.issues.error : data.rules.error
    return (
      <CardPlate headingId={headingId} title={statCard.title(settings)}>
        {failed ? (
          <p className="text-sm text-blaze">Could not load: {failed}</p>
        ) : !f ? (
          <span aria-hidden className="skeleton mt-1 h-8! w-16" />
        ) : f.quiet ? (
          <p className="flex items-baseline gap-2 text-ink-3">
            <span className="tabular font-mono text-base">{f.value}</span>
            <span className="min-w-0 truncate text-xs" title={f.context}>
              {f.context}
            </span>
          </p>
        ) : (
          <>
            <p className="flex items-baseline gap-1.5 leading-none">
              <span className={cn("tabular text-[2rem] font-bold tracking-[-0.02em]", f.mono && "font-mono", f.tone === "blaze" && "text-blaze", f.tone === "ochre" && "text-ochre")}>
                {f.value}
              </span>
              {f.unit && <span className="font-mono text-sm text-ink-2">{f.unit}</span>}
            </p>
            <p className="mt-1.5 truncate text-xs text-ink-2" title={f.context}>
              {f.context}
            </p>
          </>
        )}
      </CardPlate>
    )
  },
  Editor: ({ idPrefix, settings, onChange }) => (
    <div className="space-y-4">
      <div>
        <label htmlFor={`${idPrefix}-metric`} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
          Figure
        </label>
        <Select id={`${idPrefix}-metric`} value={settings.metric} onChange={(e) => onChange({ ...settings, metric: e.target.value as Metric })}>
          {METRICS.map((m) => (
            <option key={m.id} value={m.id}>
              {m.label}
            </option>
          ))}
        </Select>
      </div>
      {ZERO_IS_QUIET.includes(settings.metric) && (
        <div className="flex items-center justify-between gap-3 text-sm">
          <label htmlFor={`${idPrefix}-hide`}>
            <span className="block font-semibold">Hide zero</span>
            <span className="block text-xs text-ink-2">A 0 shows small and grey, and the line under it leaves out zero parts</span>
          </label>
          <Switch id={`${idPrefix}-hide`} checked={settings.hideZero} onCheckedChange={(hideZero) => onChange({ ...settings, hideZero })} />
        </div>
      )}
    </div>
  ),
}
