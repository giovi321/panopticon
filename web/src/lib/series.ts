// History series for the dashboard: the answer of GET /api/history/series,
// the fetch that keeps it fresh without asking on every change event, and
// the scale and path arithmetic the sparkline, gauge and chart share.
import { useEffect, useRef, useState } from "react"

export type SeriesPoint = { t: string; v: number | null; min?: number; max?: number }

export type Series = {
  item: string
  node: string
  key: string
  name?: string
  unit?: string
  source: string
  ref?: string
  note?: string
  points: SeriesPoint[]
}

export type SeriesAnswer = {
  from: string
  to: string
  stepSeconds: number
  requested: string
  order: string[]
  labels?: Record<string, string>
  series: Series[]
  notes: string[]
}

export type RangeId = "1h" | "6h" | "24h" | "7d"
export const RANGES: { id: RangeId; label: string; words: string; ms: number }[] = [
  { id: "1h", label: "1 h", words: "last hour", ms: 3600e3 },
  { id: "6h", label: "6 h", words: "last 6 h", ms: 6 * 3600e3 },
  { id: "24h", label: "24 h", words: "last 24 h", ms: 24 * 3600e3 },
  { id: "7d", label: "7 d", words: "last 7 d", ms: 7 * 24 * 3600e3 },
]
export const rangeOf = (id: string) => RANGES.find((r) => r.id === id) ?? RANGES[2]

// A source choice is "auto" or a source name: an integration instance id or "own".
export type SourceChoice = string

// readSource keeps a stored choice that looks like a source name, else "auto".
export function readSource(v: unknown): SourceChoice {
  return typeof v === "string" && /^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$/.test(v) ? v : "auto"
}

// seriesURL builds the request; nodes and keys are crossed by the server.
export function seriesURL(q: { nodes: string[]; keys: string[]; range: string; points: number; source?: string }): string {
  const p = new URLSearchParams()
  for (const n of q.nodes) p.append("node", n)
  for (const k of q.keys) p.append("key", k)
  p.set("range", q.range)
  p.set("points", String(q.points))
  if (q.source && q.source !== "auto") p.set("source", q.source)
  return `/api/history/series?${p.toString()}`
}

// refreshEvery is how long a series stays current: a point is a bucket of
// the range, so refetching more often than once a bucket shows nothing new.
export function refreshEvery(range: string): number {
  return Math.max(15e3, Math.min(5 * 60e3, rangeOf(range).ms / 240))
}

// slowDelay says how long a page tick at now waits before it refetches,
// when the last refetch was at last: 0 once minMs has passed, otherwise the
// rest of minMs. Ticks that come while one waits fold into it.
export function slowDelay(now: number, last: number, minMs: number): number {
  return Math.max(0, minMs - (now - last))
}

// useSlowTick follows the page's tick, but at most once per minMs, so a busy
// event stream does not refetch history every second.
export function useSlowTick(tick: number, minMs: number): number {
  const [slow, setSlow] = useState(0)
  const last = useRef(Number.NEGATIVE_INFINITY)
  useEffect(() => {
    const fire = () => {
      last.current = Date.now()
      setSlow((s) => s + 1)
    }
    const wait = slowDelay(Date.now(), last.current, minMs)
    if (wait === 0) {
      fire()
      return
    }
    const t = window.setTimeout(fire, wait)
    return () => window.clearTimeout(t)
  }, [tick, minMs])
  return slow
}

// SeriesState is a series request in flight or answered. off is true when
// the server has no history source (503).
export type SeriesState = { data: SeriesAnswer | null; error: string | null; off: boolean; signedOut: boolean }

// useSeries fetches a series request, refreshed with the page at most once
// per refreshEvery(range). An empty url (nothing chosen yet) fetches nothing.
export function useSeries(url: string, range: string, tick: number): SeriesState {
  const slow = useSlowTick(tick, refreshEvery(range))
  const [st, setSt] = useState<SeriesState>({ data: null, error: null, off: false, signedOut: false })
  useEffect(() => {
    if (!url) return
    let live = true
    fetch(url, { headers: { Accept: "application/json" } })
      .then(async (r) => {
        if (!live) return
        if (r.status === 401) return setSt((s) => ({ ...s, signedOut: true }))
        if (r.ok) return setSt({ data: (await r.json()) as SeriesAnswer, error: null, off: false, signedOut: false })
        let msg = `the history answered ${r.status}`
        try {
          const b = (await r.json()) as { error?: string }
          if (b.error) msg = b.error.split(/\n/).pop() ?? msg
        } catch {
          // keep the status line
        }
        if (live) setSt((s) => ({ data: r.status === 503 ? null : s.data, error: msg, off: r.status === 503, signedOut: false }))
      })
      .catch((e: Error) => live && setSt((s) => (s.data ? s : { ...s, error: e.message })))
    return () => {
      live = false
    }
  }, [url, slow])
  return url ? st : { data: null, error: null, off: false, signedOut: false }
}

// lastValue is the newest point with a value.
export function lastValue(s: Series | undefined): number | null {
  if (!s) return null
  for (let i = s.points.length - 1; i >= 0; i--) if (s.points[i].v !== null) return s.points[i].v
  return null
}

export type Stats = { last: number | null; min: number | null; max: number | null; mean: number | null }

// stats summarises a series for the table view and the summary line.
export function stats(s: Series): Stats {
  let min: number | null = null
  let max: number | null = null
  let sum = 0
  let n = 0
  for (const p of s.points) {
    if (p.v === null) continue
    const lo = p.min ?? p.v
    const hi = p.max ?? p.v
    min = min === null ? lo : Math.min(min, lo)
    max = max === null ? hi : Math.max(max, hi)
    sum += p.v
    n++
  }
  return { last: lastValue(s), min, max, mean: n ? sum / n : null }
}

// niceCeil rounds up to 1, 2, 2.5 or 5 times a power of ten.
export function niceCeil(v: number): number {
  if (v <= 0) return 1
  const p = 10 ** Math.floor(Math.log10(v))
  for (const m of [1, 2, 2.5, 5, 10]) if (m * p >= v - 1e-9) return m * p
  return 10 * p
}

// niceStep rounds a raw tick spacing to 1, 2, 2.5 or 5 times a power of ten,
// up, but down by at most a tenth.
function niceStep(raw: number): number {
  if (!(raw > 0)) return 1
  const p = 10 ** Math.floor(Math.log10(raw))
  for (const m of [1, 2, 2.5, 5, 10]) if (m * p >= raw * 0.9 - 1e-9) return m * p
  return 10 * p
}

const clean = (v: number) => Math.round(v * 1e9) / 1e9 + 0

export type YAxis = { lo: number; hi: number; ticks: number[] }

// FixedRange is the card's own minimum and maximum; null leaves a bound to
// the data.
export type FixedRange = { min: number | null; max: number | null }

// yScale is the value axis of a chart, scaled to the data: a nice step
// (1, 2, 2.5 or 5 times a power of ten) gives about four intervals, the top
// leaves about 5 % of headroom, and the limit lines play no part, so a
// warning level of 90 does not stretch an axis whose data sits at 20.
//
// Zero stays the baseline when the data is not negative and either does not
// vary or reaches down to half of its highest value or lower; otherwise the
// axis starts at a nice value below the lowest, so a line at 40 to 45 is
// not squeezed against the top of a 0 to 50 axis. A percentage never
// extends past 0 to 100. A fixed min or max from the card replaces the
// matching bound as it is.
export function yScale(values: number[], unit?: string, fixed?: FixedRange): YAxis {
  const all = values.filter((v) => Number.isFinite(v))
  const dmin = all.length ? Math.min(...all) : 0
  const dmax = all.length ? Math.max(...all) : 0
  const pct = unit === "%"
  let lo: number
  let hi: number
  if (all.length === 0) {
    lo = 0
    hi = 1
  } else {
    const span = dmax - dmin
    const zero = dmin >= 0 && (span === 0 || dmin <= dmax / 2)
    const pad = span === 0 ? Math.max(Math.abs(dmax) * 0.1, 1) : span * 0.05
    lo = zero ? 0 : dmin - (span === 0 ? pad : span * 0.05)
    hi = dmax + pad
    if (hi - lo <= 0) hi = lo + 1
    if (pct) {
      if (dmin >= 0) lo = Math.max(0, lo)
      if (dmax <= 100) hi = Math.min(100, hi)
    }
  }
  const fixedMin = fixed?.min ?? null
  const fixedMax = fixed?.max ?? null
  const bothFixed = fixedMin !== null && fixedMax !== null
  if (bothFixed && fixedMin >= fixedMax) return yScale(values, unit)
  const step = niceStep((fixedMax ?? hi) - (fixedMin ?? lo) > 0 ? ((fixedMax ?? hi) - (fixedMin ?? lo)) / 4 : 1)
  // Round the open bounds out to the step; keep a percentage inside 0 to 100.
  lo = fixedMin ?? clean(Math.floor(lo / step + 1e-9) * step)
  hi = fixedMax ?? clean(Math.ceil(hi / step - 1e-9) * step)
  if (pct && fixedMin === null && dmin >= 0) lo = Math.max(0, lo)
  if (pct && fixedMax === null && dmax <= 100) hi = Math.min(100, hi)
  if (hi <= lo) hi = lo + step
  const ticks: number[] = []
  for (let v = Math.ceil(lo / step - 1e-9) * step; v <= hi + 1e-9; v += step) ticks.push(clean(v))
  return { lo, hi, ticks }
}

// sparkRange is the scale of a sparkline: around the data and at least 12
// units tall, so a quiet host reads as a quiet line rather than as noise.
export function sparkRange(values: number[]): [number, number] {
  if (values.length === 0) return [0, 1]
  let lo = Math.min(...values)
  let hi = Math.max(...values)
  if (hi - lo < 12) {
    const m = (hi + lo) / 2
    lo = m - 6
    hi = m + 6
  }
  return [lo, hi]
}

// linePath draws the points as an SVG path; a point without a value breaks
// the line, so a silent item shows as a gap and never as a slope.
export function linePath(points: (number | null)[], x: (i: number) => number, y: (v: number) => number): string {
  let d = ""
  let pen = false
  points.forEach((v, i) => {
    if (v === null) {
      pen = false
      return
    }
    d += `${pen ? "L" : "M"}${x(i).toFixed(1)} ${y(v).toFixed(1)}`
    pen = true
  })
  return d
}

// timeTicks are round clock times inside the span for the time axis: every
// 10 min to 1 d depending on the span, at most about six.
export function timeTicks(fromMs: number, toMs: number, max = 6): number[] {
  const steps = [10, 15, 30, 60, 120, 180, 240, 360, 720, 1440].map((m) => m * 60e3)
  const span = toMs - fromMs
  const step = steps.find((s) => span / s <= max) ?? steps[steps.length - 1]
  const off = new Date(fromMs).getTimezoneOffset() * 60e3
  const out: number[] = []
  for (let t = Math.ceil((fromMs - off) / step) * step + off; t <= toMs; t += step) out.push(t)
  return out
}

// tickLabel writes a tick as a local clock time, or as "8 Dec" at midnight
// on spans over a day.
export function tickLabel(ms: number, spanMs: number): string {
  const d = new Date(ms)
  if (spanMs > 36 * 3600e3 && d.getHours() === 0 && d.getMinutes() === 0)
    return d.toLocaleDateString("en-GB", { day: "numeric", month: "short" })
  return d.toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit" })
}

// fmt writes a value the way the tables do: whole numbers from 10, one
// decimal below.
export function fmt(v: number | null | undefined): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return "–"
  return Math.abs(v) >= 10 ? String(Math.round(v)) : String(Math.round(v * 10) / 10)
}
