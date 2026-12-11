// Rule test ("test against last 7 days"): the answer of
// POST /api/rules/{id}/test and the pure logic the Rules screen draws it with.

import { span } from "@/lib/issues"

export type SourceName = "home_assistant" | "openobserve" | "own" | "none"

export type TestBucket = { t: string; min: number; max: number }

export type TestItem = {
  item: string
  node: string
  key: string
  name: string
  unit?: string
  source: SourceName
  ref?: string
  note?: string
  from?: string
  to?: string
  samples: number
  buckets: TestBucket[]
}

export type TestIssue = {
  item: string
  node: string
  key: string
  title: string
  severity: "warning" | "critical"
  opened: string
  openedValue: number | null
  worse?: string
  worseValue?: number
  closed?: string
  closedValue?: number
}

export type TestResult = {
  from: string
  to: string
  tick: string
  requested: string
  order: string[]
  matched: number
  sources: Partial<Record<SourceName, number>>
  items: TestItem[]
  issues: TestIssue[]
  notes: string[]
}

export type HistorySources = { enabled: boolean; order: string[] }

const LABEL: Record<string, string> = {
  home_assistant: "Home Assistant",
  openobserve: "OpenObserve",
  own: "own history",
  none: "no history",
}

export function sourceLabel(name: string): string {
  return LABEL[name] ?? name
}

// sourceOption is the picker's text for a source; "auto" names the order.
export function sourceOption(name: string, order: string[]): string {
  if (name === "auto") return order.length ? `Automatic: ${order.map(sourceLabel).join(", then ")}` : "Automatic"
  const l = sourceLabel(name)
  return l.charAt(0).toUpperCase() + l.slice(1)
}

// testURL: a saved rule is tested by id (with the edited draft in the body),
// a new one through /api/rules/test.
export function testURL(id: number | null): string {
  return id === null ? "/api/rules/test" : `/api/rules/${id}/test`
}

const plural = (n: number, one: string, many = one + "s") => `${n} ${n === 1 ? one : many}`

// sourceSentence says where the values came from, in the configured order.
export function sourceSentence(r: TestResult): string {
  const order: SourceName[] = ["home_assistant", "openobserve", "own", "none"]
  const parts = order
    .filter((s) => (r.sources[s] ?? 0) > 0)
    .map((s) => (s === "none" ? `no history for ${plural(r.sources[s] ?? 0, "item")}` : `${sourceLabel(s)} for ${plural(r.sources[s] ?? 0, "item")}`))
  if (parts.length === 0) return "No item had history to replay."
  const list = parts.length === 1 ? parts[0] : `${parts.slice(0, -1).join(", ")} and ${parts[parts.length - 1]}`
  return `Values from ${list}.`
}

// outcome is the one-line answer: how many issues would have opened.
export function outcome(r: TestResult): string {
  const n = r.issues.length
  const open = r.issues.filter((p) => !p.closed).length
  const days = Math.round((Date.parse(r.to) - Date.parse(r.from)) / 86400000)
  const when = `in the last ${plural(days, "day")}`
  if (r.items.length === 0) return "Nothing to replay: the rule matches no items now."
  if (n === 0) return `Would have opened no issue ${when}.`
  return `Would have opened ${plural(n, "issue")} ${when}${open ? `, ${open} still open at the end` : ""}.`
}

// lasted is how long an issue stayed open, trail style; open ones run to
// the end of the span.
export function lasted(p: TestIssue, to: string): string {
  const end = Date.parse(p.closed ?? to)
  return span(Math.max(0, Math.round((end - Date.parse(p.opened)) / 1000)))
}

export type Bar = { item: string; x0: number; x1: number; severity: "warning" | "critical"; open: boolean; worseX: number | null }

// bars maps issues to horizontal spans between x0 and x1 over the span.
export function bars(r: TestResult, x0: number, x1: number): Bar[] {
  const from = Date.parse(r.from)
  const to = Date.parse(r.to)
  const w = to - from || 1
  const x = (iso: string) => x0 + ((Math.min(Math.max(Date.parse(iso), from), to) - from) / w) * (x1 - x0)
  return r.issues.map((p) => ({
    item: p.item,
    x0: x(p.opened),
    x1: Math.max(x(p.closed ?? r.to), x(p.opened) + 2),
    severity: p.severity,
    open: !p.closed,
    worseX: p.worse ? x(p.worse) : null,
  }))
}

// drawnItems picks the items whose lines fit the chart: items with issues
// first, then by id, at most max.
export function drawnItems(r: TestResult, max = 6): TestItem[] {
  const hit = new Set(r.issues.map((p) => p.item))
  return r.items
    .filter((i) => i.buckets.length > 0)
    .sort((a, b) => Number(hit.has(b.item)) - Number(hit.has(a.item)) || a.item.localeCompare(b.item))
    .slice(0, max)
}

// valueRange is the lowest and highest bucket value of the items, with the
// levels, padded a little, for the chart's scale. The scale zooms to the
// values so levels a few points apart stay apart; values between 0 and 100
// keep the scale inside 0 to 100.
export function valueRange(items: TestItem[], levels: number[]): [number, number] {
  const all = [...levels]
  for (const i of items) for (const b of i.buckets) all.push(b.min, b.max)
  if (all.length === 0) return [0, 100]
  const lo = Math.min(...all)
  const hi = Math.max(...all)
  const pad = (hi - lo || 1) * 0.08
  if (lo >= 0 && hi <= 100) return [Math.max(0, lo - pad), Math.min(100, hi + pad)]
  return [lo - pad, hi + pad]
}

// tickText writes the replay step, a Go duration such as "15s" or "1m30s",
// in trail units: "15 s", "1 min 30 s".
export function tickText(d: string): string {
  const m = /^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+(?:\.\d+)?)s)?$/.exec(d)
  if (!d || !m) return d
  const parts = [m[1] && m[1] !== "0" ? `${m[1]} h` : "", m[2] && m[2] !== "0" ? `${m[2]} min` : "", m[3] && Number(m[3]) !== 0 ? `${Number(m[3])} s` : ""]
  return parts.filter(Boolean).join(" ") || d
}

// dayTicks are midnights (local time) inside the span, for the time axis.
export function dayTicks(from: string, to: string): Date[] {
  const a = new Date(from)
  const b = Date.parse(to)
  const d = new Date(a.getFullYear(), a.getMonth(), a.getDate() + 1)
  const out: Date[] = []
  while (d.getTime() < b) {
    out.push(new Date(d))
    d.setDate(d.getDate() + 1)
  }
  return out
}

// fmtValue writes a value with the item's unit, "–" when unknown.
export function fmtValue(v: number | null | undefined, unit?: string): string {
  if (v === null || v === undefined) return "–"
  const n = String(Math.round(v * 10) / 10)
  return unit ? `${n}${unit === "%" ? " %" : ` ${unit}`}` : n
}
