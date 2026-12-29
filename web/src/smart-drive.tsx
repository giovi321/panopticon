import { createContext, useState, type ReactNode } from "react"
import { Play, ScanSearch } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Select } from "@/components/ui/input"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { ThinkingOrb, type TriageState } from "@/components/thinking-orb"
import { SignInAgain } from "@/components/sign-in-again"
import { call } from "@/lib/ai"
import { useJSON } from "@/lib/data"
import { when } from "@/lib/about"
import { cn } from "@/lib/utils"
import { useCanWrite } from "@/lib/role"
import { smartHash } from "@/lib/storage"
import type { Disk } from "@/lib/disks"
import { DiskLifecycle } from "@/disk-retire"

// SMART on a drive: the verdict chip of the Storage rows and the Disks card,
// and the panel that follows a drive across its reviews: the latest verdict,
// the drive's counters as small trend charts, the agent's reasoning, and the
// signal matrix with the last reviews side by side.

type Shown = "watch" | "replace_soon" | "replace_now"

// Healthy is not here: a healthy drive shows no chip.
const CHIP: Record<Shown, { word: string; tone: string }> = {
  watch: { word: "watch", tone: "border-rule-strong text-ink-2" },
  replace_soon: { word: "replace soon", tone: "border-ochre font-semibold text-ochre" },
  replace_now: { word: "replace now", tone: "border-blaze bg-blaze font-bold text-surface" },
}

const shown = (v: string | null | undefined): Shown | null => (v === "watch" || v === "replace_soon" || v === "replace_now" ? v : null)

// verdictText is the chip's word, empty for healthy, none or an unknown word.
export function verdictText(v: string | null | undefined): string {
  const s = shown(v)
  return s ? CHIP[s].word : ""
}

export function VerdictChip({ verdict }: { verdict?: string | null }) {
  const s = shown(verdict)
  if (!s) return null
  return <span className={cn("inline-block whitespace-nowrap rounded-sm border px-1.5 py-px text-xs leading-4", CHIP[s].tone)}>{CHIP[s].word}</span>
}

// DiskVerdict is the chip of one disk of /api/disks.
export function DiskVerdict({ d }: { d: Pick<Disk, "verdict"> }) {
  return <VerdictChip verdict={d.verdict} />
}

// The verdict of each disk by component, from /api/disks, for the Storage
// rows that carry a health score but not the verdict.
export const VerdictsContext = createContext<ReadonlyMap<string, string>>(new Map())

// ------------------------------------------------------------- the panel

export type SmartReview = {
  id: number
  testId?: number
  node: string
  component: string
  trigger: string
  state: string
  verdict?: string
  confidence?: string
  summary?: string
  reasons?: { signal?: string; evidence?: string; weight?: string }[]
  arrayRisk?: string
  actions?: string[]
  costUsd?: number
  createdAt?: string
  finishedAt?: string
}

export type SmartTest = {
  id: number
  node: string
  component: string
  type: string
  result: string
  startedAt?: string
  endedAt?: string
  detail?: string
}

export const TRIGGER_WORD: Record<string, string> = { test: "after a test", manual: "asked", score_drop: "after a score drop" }

const STATE_WORD: Record<string, string> = { pending: "waiting to run", deferred: "deferred to the next day", failed: "failed" }

// The orb of a review: the agent is at work while a review waits to run, it
// answered once a review is done, and a failed review is the no-entry disc.
// A deferred review waits for tomorrow, so the orb is idle.
export function reviewOrb(state: string | undefined): TriageState {
  if (state === "done") return "answered"
  if (state === "pending") return "thinking"
  if (state === "failed") return "failed"
  return "idle"
}

function duration(t: SmartTest): string {
  if (!t.startedAt || !t.endedAt) return ""
  const min = Math.round((Date.parse(t.endedAt) - Date.parse(t.startedAt)) / 60000)
  if (!Number.isFinite(min) || min < 0) return ""
  return min < 120 ? `${min} min` : `${Math.floor(min / 60)} h ${min % 60} min`
}

const RESULT_TONE: Record<string, string> = { failed: "font-bold text-blaze", aborted: "font-semibold text-ochre", timeout: "font-semibold text-ochre" }

function Result({ result }: { result: string }) {
  return <span className={cn(RESULT_TONE[result] ?? "text-ink-2")}>{result}</span>
}

// A signal is set in Mono when it is a SMART attribute or field name
// (Reallocated_Sector_Ct, smart_status), and in words otherwise ("Self-test",
// "Change since last review").
const isFieldName = (s: string) => /_/.test(s)

// breakable lets a long field name wrap after an underscore or a slash
// instead of in the middle of a word.
function breakable(s: string): ReactNode {
  const parts = s.split(/(?<=[_/])/)
  return parts.map((p, i) => (
    <span key={i}>
      {p}
      {i < parts.length - 1 && <wbr />}
    </span>
  ))
}

const day = (iso?: string) => {
  if (!iso) return ""
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? "" : new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short" }).format(d)
}

// age is how long ago a time was, in trail-sign units: "12 min", "5 h", "6 d".
export function age(iso: string | undefined, now = Date.now()): string {
  const t = iso ? Date.parse(iso) : NaN
  if (!Number.isFinite(t)) return ""
  const min = Math.max(0, Math.round((now - t) / 60000))
  if (min < 1) return ""
  if (min < 60) return `${min} min`
  if (min < 48 * 60) return `${Math.round(min / 60)} h`
  return `${Math.round(min / 1440)} d`
}

export function SmartTestLine({ t }: { t: SmartTest }) {
  return (
    <p className="flex flex-wrap items-baseline gap-x-2.5 text-[0.8125rem]">
      <span className="font-semibold">{t.type} test</span>
      <Result result={t.result} />
      <span className="tabular font-mono text-xs text-ink-2">{[when(t.endedAt ?? t.startedAt, false), duration(t)].filter(Boolean).join(", ")}</span>
    </p>
  )
}

function Verdict({ review: r }: { review: SmartReview }) {
  if (r.state !== "done") return <span className={cn(r.state === "failed" ? "font-semibold text-ochre" : "text-ink-2")}>{STATE_WORD[r.state] ?? r.state}</span>
  if (verdictText(r.verdict)) return <VerdictChip verdict={r.verdict} />
  return <span className="text-ink-2">{r.verdict === "healthy" ? "healthy" : "no verdict"}</span>
}

const verdictWord = (r: SmartReview) => (r.state !== "done" ? (STATE_WORD[r.state] ?? r.state) : verdictText(r.verdict) || (r.verdict === "healthy" ? "healthy" : "no verdict"))

// ------------------------------------------------------- signal matrix

// shortValue is the reading of a signal as it fits in a matrix cell: the
// evidence up to its first comma, semicolon or bracket ("0", "46 C",
// "passed: true"), without a trailing "now". Longer than 18 characters, it is
// cut at the last word that fits, with an ellipsis; the full text is the
// cell's tooltip.
export function shortValue(evidence: string | undefined): string {
  const s = (evidence ?? "")
    .split(/[,;(]/)[0]
    .trim()
    .replace(/\s+now$/i, "")
  if (!s) return ""
  if (s.length <= 18) return s
  const cut = s.slice(0, 18).replace(/\s+\S*$/, "")
  return `${cut || s.slice(0, 17)}…`
}

export type MatrixRow = {
  signal: string
  major: boolean
  // One cell per column: null for a column whose review failed before it
  // read any signal, "" when the review did not mention the signal.
  cells: (string | null)[]
  evidence: (string | undefined)[]
  changed: boolean[]
}

export type Matrix = { cols: SmartReview[]; rows: MatrixRow[] }

// buildMatrix lays the last reviews of a drive side by side, oldest left: a
// row per signal, in the newest finished review's order (the signals that
// decide the verdict first), then the signals only older reviews named. A
// cell is changed when it differs from the last reading before it.
export function buildMatrix(reviews: SmartReview[], max: number): Matrix {
  const cols = reviews
    .filter((r) => r.state === "done" || r.state === "failed")
    .slice(0, max)
    .reverse()
  const key = (s: string) => s.trim().toLowerCase()
  const order: { k: string; signal: string; major: boolean }[] = []
  const seen = new Map<string, number>()
  const add = (signal: string | undefined, major: boolean) => {
    if (!signal || !signal.trim()) return
    const k = key(signal)
    const at = seen.get(k)
    if (at !== undefined) {
      if (major) order[at].major = true
      return
    }
    seen.set(k, order.length)
    order.push({ k, signal: signal.trim(), major })
  }
  const newest = [...cols].reverse().find((r) => r.state === "done")
  const reasonsOf = (r: SmartReview) => (Array.isArray(r.reasons) ? r.reasons : [])
  if (newest) {
    const rs = reasonsOf(newest)
    rs.filter((x) => x.weight === "major").forEach((x) => add(x.signal, true))
    rs.filter((x) => x.weight !== "major").forEach((x) => add(x.signal, false))
  }
  for (const c of [...cols].reverse()) for (const x of reasonsOf(c)) add(x.signal, false)
  const ordered = [...order.filter((o) => o.major), ...order.filter((o) => !o.major)]
  const rows = ordered.map<MatrixRow>((o) => {
    const evidence = cols.map((c) => reasonsOf(c).find((x) => x.signal && key(x.signal) === o.k)?.evidence)
    const cells = cols.map((c, j) => (c.state === "done" ? (evidence[j] !== undefined ? shortValue(evidence[j]) || "noted" : "") : null))
    let last = ""
    const changed = cells.map((v) => {
      if (!v) return false
      const moved = last !== "" && v !== last
      last = v
      return moved
    })
    return { signal: o.signal, major: o.major, cells, evidence, changed }
  })
  // Within each group the signals that moved in the newest review come first,
  // so the reason a verdict changed is the first row read.
  const ni = cols.length - 1 - [...cols].reverse().findIndex((c) => c.state === "done")
  const moved = (r: MatrixRow) => (ni < cols.length && r.changed[ni] ? 0 : 1)
  const sortedRows = [...rows.filter((r) => r.major).sort((x, y) => moved(x) - moved(y)), ...rows.filter((r) => !r.major).sort((x, y) => moved(x) - moved(y))]
  return { cols, rows: sortedRows }
}

// The lozenge of a changed cell: the trail marker, in ink, beside the value.
function Moved() {
  return (
    <>
      <span aria-hidden className="mr-1.5 inline-block size-[7px] rotate-45 bg-ink align-[1px]" />
      <span className="sr-only">changed: </span>
    </>
  )
}

// wasBefore says what a changed signal read before, for the stacked matrix
// on narrow widths where the review columns do not fit: "was timeout on 21 Dec".
function wasBefore(r: MatrixRow, at: number, cols: SmartReview[]): string {
  for (let j = at - 1; j >= 0; j--) {
    const v = r.cells[j]
    if (v) return `was ${v} on ${day(cols[j].finishedAt ?? cols[j].createdAt)}`
  }
  return ""
}

function SignalMatrix({ matrix: m }: { matrix: Matrix }) {
  const last = m.cols.length - 1
  const newest = [...m.cols].reverse().find((c) => c.state === "done")
  const ni = newest ? m.cols.indexOf(newest) : -1
  const grouped = m.rows.some((r) => r.major) && m.rows.some((r) => !r.major)
  const anyChange = m.rows.some((r) => r.changed.some(Boolean))
  const many = m.cols.length > 1
  const head = (label: string) => (
    <TableRow className="block border-b-0 hover:bg-transparent @2xl:table-row">
      <TableHead colSpan={m.cols.length + 2} scope="colgroup" className="block h-auto pt-3 pb-1 @2xl:table-cell">
        {label}
      </TableHead>
    </TableRow>
  )
  const body = (rows: MatrixRow[]) =>
    rows.map((r) => (
      <TableRow key={r.signal} className="block py-1.5 hover:bg-transparent @2xl:table-row @2xl:py-0">
        <TableCell className={cn("block py-0 align-top text-[0.8125rem] @2xl:table-cell @2xl:w-[22%] @2xl:py-1.5", isFieldName(r.signal) ? "font-mono font-medium" : "font-semibold")}>
          {r.changed[ni] && <span className="@2xl:hidden"><Moved /></span>}
          {breakable(r.signal)}
        </TableCell>
        {many &&
          m.cols.map((c, j) => (
            <TableCell key={c.id} title={r.evidence[j]} className={cn("hidden text-center align-top text-[0.8125rem] whitespace-nowrap @2xl:table-cell @2xl:py-1.5", j === ni ? "bg-alpine-wash" : "", r.changed[j] ? "font-semibold text-ink" : "text-ink-3", r.cells[j] && /^[\d.]/.test(r.cells[j]!) && "tabular font-mono")}>
              {r.changed[j] && <Moved />}
              {r.cells[j] === null ? "–" : r.cells[j] || <span title="Not in this review">–</span>}
            </TableCell>
          ))}
        <TableCell className="block py-0.5 align-top text-[0.8125rem] text-ink-2 @2xl:table-cell @2xl:py-1.5">
          {ni >= 0 ? (r.evidence[ni] ?? <span className="text-ink-3">not in the latest review</span>) : null}
          {r.changed[ni] && wasBefore(r, ni, m.cols) && <span className="mt-0.5 block text-xs font-semibold text-ink @2xl:hidden">{wasBefore(r, ni, m.cols)}</span>}
        </TableCell>
      </TableRow>
    ))
  return (
    <div className="@container">
      <div className="border border-rule-strong bg-surface">
        <Table>
          <caption className="sr-only">Signals the reviews weighed, by review</caption>
          <TableHeader className="hidden @2xl:table-header-group">
            <TableRow className="border-b border-rule-strong hover:bg-transparent">
              <TableHead scope="col" className="align-bottom">
                Signal
              </TableHead>
              {many &&
                m.cols.map((c, j) => (
                  <TableHead key={c.id} scope="col" className={cn("w-24 py-1.5 text-center align-bottom", j === ni && "bg-alpine-wash")}>
                    <span className="flex flex-col items-center gap-0.5">
                      <ThinkingOrb state={reviewOrb(c.state)} size={14} />
                      <span className="tabular font-mono font-medium">{day(c.finishedAt ?? c.createdAt)}</span>
                      <span className={cn("font-semibold", j === ni ? "text-ink" : c.state === "failed" ? "text-ochre" : "text-ink-2")}>{verdictWord(c)}</span>
                    </span>
                  </TableHead>
                ))}
              <TableHead scope="col" className="align-bottom">
                {many ? `Reading on ${day(newest?.finishedAt ?? newest?.createdAt)}` : "Reading"}
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {grouped && head("Decides the verdict")}
            {body(grouped ? m.rows.filter((r) => r.major) : m.rows)}
            {grouped && head("Other readings")}
            {grouped && body(m.rows.filter((r) => !r.major))}
          </TableBody>
        </Table>
      </div>
      {many && (anyChange || m.cols.some((c) => c.state === "failed")) && (
        <p className="mt-1.5 text-xs text-ink-2">
          {anyChange && (
            <>
              <Moved /> changed since the reading before.{" "}
            </>
          )}
          {m.cols.some((c, j) => c.state === "failed" && j !== last) && "A failed review read no signal."}
        </p>
      )}
    </div>
  )
}

// ------------------------------------------------------- trend charts

type SeriesAnswer = { from: string; to: string; series: { key: string; unit?: string; points: { t: string; v: number | null }[] }[] }

// The counters the charts follow, each with the level a reader should notice:
// temperature at or over 55 C, a health score at or under 80, any pending or
// reallocated sector.
type Trend = { key: string; label: string; unit: string; limit: number; low?: boolean; limitWord: string }
const TRENDS: Trend[] = [
  { key: "disk_temperature", label: "Temperature", unit: " C", limit: 55, limitWord: "limit 55 C" },
  { key: "disk_health", label: "Health score", unit: "", limit: 80, low: true, limitWord: "limit 80" },
  { key: "disk_pending_sectors", label: "Pending sectors", unit: "", limit: 1, limitWord: "any is a warning" },
  { key: "disk_reallocated_sectors", label: "Reallocated sectors", unit: "", limit: 1, limitWord: "any is a warning" },
]

export const atLimit = (t: Pick<Trend, "limit" | "low">, v: number) => (t.low ? v <= t.limit : v >= t.limit)

type Mark = { t: number; kind: "review" | "test" | "failed" }

const round = (v: number) => Math.round(v * 10) / 10

// A small trend chart: one counter over 30 days on a scale at least 12 units
// tall, so a quiet drive reads as a quiet line. The newest value leads in
// Mono, ochre and bold at or past its limit, where the dashed ochre limit line
// and 4px ochre squares on the points past it appear too. Reviews (alpine) and
// tests (ink 3, blaze when failed) are ticks in a band under the plot, over a
// time axis with the first and last day.
function TrendChart({ trend, unit, points, from, to, marks }: { trend: Trend; unit: string; points: { t: number; v: number | null }[]; from: number; to: number; marks: Mark[] }) {
  const W = 240
  const H = 40
  const known = points.filter((p): p is { t: number; v: number } => p.v !== null)
  const now = known.length ? known[known.length - 1].v : null
  const lo0 = known.length ? Math.min(...known.map((p) => p.v)) : 0
  const hi0 = known.length ? Math.max(...known.map((p) => p.v)) : 0
  const mid = (lo0 + hi0) / 2
  const lo = hi0 - lo0 < 12 ? Math.max(0, mid - 6) : lo0
  const hi = Math.max(hi0, lo + 12)
  const xp = (t: number) => ((t - from) / Math.max(1, to - from)) * 100
  const yp = (v: number) => (1 - (v - lo) / (hi - lo)) * 100
  let d = ""
  let pen = false
  // A flat run is one segment: the points inside it are skipped, so the
  // line does not pile up antialiased joins into a two-tone stroke.
  for (let i = 0; i < points.length; i++) {
    const p = points[i]
    if (p.v === null) {
      pen = false
      continue
    }
    const prev = points[i - 1]
    const next = points[i + 1]
    if (pen && prev && next && prev.v === p.v && next.v === p.v) continue
    d += `${pen ? "L" : "M"}${((xp(p.t) / 100) * W).toFixed(1)},${(2 + (yp(p.v) / 100) * (H - 4)).toFixed(1)}`
    pen = true
  }
  const flat = known.length > 1 && hi0 === lo0
  const over = now !== null && atLimit(trend, now)
  const hot = known.filter((p) => atLimit(trend, p.v))
  const showLimit = hot.length > 0 && trend.limit >= lo && trend.limit <= hi
  return (
    <figure className="@container min-w-0 border border-rule-strong bg-surface px-2.5 pt-1.5 pb-1">
      <figcaption className="flex items-baseline justify-between gap-2 text-xs text-ink-2">
        <span>{trend.label}</span>
        <span className={cn("tabular font-mono text-[0.9375rem] font-bold", over ? "text-ochre" : "text-ink")}>{now === null ? "–" : `${round(now)}${unit}`}</span>
      </figcaption>
      <div className="relative mt-0.5 h-10">
        <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" className="absolute inset-0 block size-full" aria-hidden>
          {showLimit && <line x1={0} x2={W} y1={2 + (yp(trend.limit) / 100) * (H - 4)} y2={2 + (yp(trend.limit) / 100) * (H - 4)} stroke="currentColor" strokeDasharray="4 3" vectorEffect="non-scaling-stroke" className="text-ochre" />}
          <path d={d} fill="none" stroke="currentColor" strokeWidth={1.5} vectorEffect="non-scaling-stroke" shapeRendering={flat ? "crispEdges" : undefined} className={over ? "text-ochre" : "text-ink"} />
        </svg>
        {hot.map((p) => (
          <span key={p.t} aria-hidden className="absolute size-1 -translate-1/2 bg-ochre" style={{ left: `clamp(2px, ${xp(p.t)}%, calc(100% - 2px))`, top: `calc(2px + ${yp(p.v)}% * (36 / 40))` }} />
        ))}
      </div>
      <div aria-hidden className="relative mt-1 h-1.5 border-t border-rule">
        {marks.map((m, i) => (
          <span key={i} className={cn("absolute top-0 h-1.5 w-px", m.kind === "review" ? "bg-alpine" : m.kind === "failed" ? "bg-blaze" : "bg-ink-3")} style={{ left: `${xp(m.t)}%` }} />
        ))}
      </div>
      <p className="mt-0.5 flex flex-wrap justify-between gap-x-2 font-mono text-[0.625rem] text-ink-3">
        <span className="tabular whitespace-nowrap">{day(new Date(from).toISOString())}</span>
        <span className={cn("order-last basis-full text-center @3xs:order-none @3xs:basis-auto", showLimit && "text-ochre")}>{known.length < 2 ? "not enough history" : flat ? `flat at ${round(lo0)}${unit}` : showLimit ? trend.limitWord : `${round(lo0)} to ${round(hi0)}${unit}`}</span>
        <span className="tabular whitespace-nowrap">{day(new Date(to).toISOString())}</span>
      </p>
    </figure>
  )
}

function Trends({ node, component, tick, reviews, tests }: { node: string; component: string; tick: number; reviews: SmartReview[]; tests: SmartTest[] }) {
  const p = new URLSearchParams({ node, range: "30d", points: "60" })
  for (const t of TRENDS) p.append("key", `${component}/${t.key}`)
  const res = useJSON<SeriesAnswer>(`/api/history/series?${p.toString()}`, tick)
  if (res.signedOut) return null
  if (res.error) return <p className="text-[0.8125rem] text-ink-2">The trend charts could not be loaded: {res.error}. They retry with the next refresh.</p>
  if (!res.data) return <span aria-hidden className="skeleton block h-24!" />
  const from = Date.parse(res.data.from)
  const to = Date.parse(res.data.to)
  const inRange = (t: number) => t >= from && t <= to
  const marks: Mark[] = [
    ...reviews.filter((r) => r.state === "done" || r.state === "failed").map((r) => ({ t: Date.parse(r.finishedAt ?? r.createdAt ?? ""), kind: "review" as const })),
    ...tests.map((t) => ({ t: Date.parse(t.endedAt ?? t.startedAt ?? ""), kind: t.result === "failed" ? ("failed" as const) : ("test" as const) })),
  ].filter((m) => Number.isFinite(m.t) && inRange(m.t))
  const charts = TRENDS.map((t) => ({ t, s: (res.data!.series ?? []).find((s) => s.key === `${component}/${t.key}`) })).filter((c) => c.s && c.s.points.length > 0)
  if (charts.length === 0) return <p className="text-[0.8125rem] text-ink-2">No history is stored for this drive's counters yet, so there is no trend to draw</p>
  return (
    <section aria-label="Readings, last 30 days">
      <p className="mb-1 flex flex-wrap items-center gap-x-3 text-xs font-semibold text-ink-2">
        Readings, last 30 days
        <span className="flex items-center gap-1 font-normal">
          <span aria-hidden className="inline-block h-2 w-px bg-alpine" /> review
        </span>
        <span className="flex items-center gap-1 font-normal">
          <span aria-hidden className="inline-block h-2 w-px bg-ink-3" /> test
        </span>
        <span className="flex items-center gap-1 font-normal">
          <span aria-hidden className="inline-block h-2 w-px bg-blaze" /> failed test
        </span>
      </p>
      <div className="grid grid-cols-2 gap-2 @3xl:grid-cols-4">
        {charts.map(({ t, s }) => (
          <TrendChart key={t.key} trend={t} unit={s!.unit ? ` ${s!.unit}` : t.unit} points={s!.points.map((q) => ({ t: Date.parse(q.t), v: q.v }))} from={from} to={to} marks={marks} />
        ))}
      </div>
    </section>
  )
}

// ------------------------------------------------------- review header

function ReviewHead({ review: r, previous, action }: { review: SmartReview; previous?: SmartReview; action?: ReactNode }) {
  const at = when(r.finishedAt ?? r.createdAt, false)
  const was = previous && previous.state === "done" && verdictWord(previous) !== verdictWord(r) ? previous : undefined
  return (
    <div className="flex flex-wrap items-start gap-x-3 gap-y-2">
      <ThinkingOrb state={reviewOrb(r.state)} size={20} className="mt-0.5" />
      <div className="min-w-[14rem] flex-1 space-y-0.5">
        <p className="flex flex-wrap items-baseline gap-x-2.5 gap-y-1">
          <span className="text-[0.9375rem] font-bold">Agent review</span>
          <Verdict review={r} />
          {was && (
            <span className="text-[0.8125rem] text-ink-2">
              was {verdictWord(was)} on <span className="tabular font-mono">{day(was.finishedAt ?? was.createdAt)}</span>
            </span>
          )}
        </p>
        <p className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5 text-xs text-ink-2">
          {r.confidence && <span>{r.confidence} confidence</span>}
          {r.arrayRisk && r.arrayRisk !== "none" && <span className="font-semibold text-ochre">array risk {r.arrayRisk}</span>}
          {TRIGGER_WORD[r.trigger] && <span>{TRIGGER_WORD[r.trigger]}</span>}
          {at && (
            <span className="tabular font-mono">
              {at}
              {age(r.finishedAt ?? r.createdAt) && <span className="text-ink-3">, {age(r.finishedAt ?? r.createdAt)} ago</span>}
            </span>
          )}
          {r.costUsd ? <span className="tabular font-mono">USD {r.costUsd.toFixed(2)}</span> : null}
        </p>
      </div>
      {action && <div className="ml-auto shrink-0">{action}</div>}
    </div>
  )
}

function AgentPanel({ review: r }: { review: SmartReview }) {
  const actions = Array.isArray(r.actions) ? r.actions : []
  if (!r.summary && actions.length === 0) return null
  return (
    <div className="@container space-y-2 bg-alpine-wash px-3 py-2.5">
      <p className="text-xs font-bold text-alpine">Agent</p>
      {r.summary && <p className="max-w-[80ch] text-sm leading-relaxed">{r.summary}</p>}
      {actions.length > 0 && (
        <div>
          <p className="text-xs font-semibold text-ink-2">Next steps</p>
          <ol className="mt-1 list-decimal gap-x-8 space-y-0.5 pl-5 text-[0.8125rem] marker:font-mono marker:text-ink-3 @3xl:columns-2">
            {actions.map((a, i) => (
              <li key={i} className="break-inside-avoid">
                {a}
              </li>
            ))}
          </ol>
        </div>
      )}
    </div>
  )
}

// SmartReviewBlock is one review on its own: its orb and verdict, the
// agent's reasoning and the signals it weighed, with the reviews before it
// as matrix columns when they are given.
export function SmartReviewBlock({ review, before = [], columns = 4 }: { review: SmartReview; before?: SmartReview[]; columns?: number }) {
  const m = buildMatrix([review, ...before], columns)
  const previous = before.find((r) => r.state === "done")
  return (
    <div className="space-y-3">
      <ReviewHead review={review} previous={previous} />
      <AgentPanel review={review} />
      {m.rows.length > 0 && <SignalMatrix matrix={m} />}
    </div>
  )
}

const DISK_ITEM = /^(disk-[^/]+)\/(smart_verdict|disk_health_score)$/

// diskOfItem is the disk component of an issue's item, for the two items the
// panel covers; empty for any other.
export function diskOfItem(itemKey: string): string {
  return DISK_ITEM.exec(itemKey)?.[1] ?? ""
}

// useCanTest says whether the agent of the host can run a self-test, read
// once from the host's disk rows (smartTests) when the block opens. It does
// not follow the tick: the answer changes only with an agent update.
function useCanTest(node: string, component: string): boolean {
  const rows = useJSON<Pick<Disk, "id" | "smartTests">[]>(`/api/disks?host=${encodeURIComponent(node)}`, 0)
  return rows.data?.find((d) => d.id === component)?.smartTests === true
}

// splitReviews keeps the last review with a verdict as the latest, and a newer
// one that is waiting, deferred or failed apart, so a review in flight does
// not hide the verdict the drive has.
export function splitReviews(list: SmartReview[]): { latest?: SmartReview; newer?: SmartReview } {
  const latest = list.find((r) => r.state === "done")
  const newer = list.find((r) => r.state !== "done" && (!latest || r.id > latest.id))
  return { latest, newer }
}

// ReviewNow asks the agent for a new review: the agent's button beside an
// orb that turns to thinking the moment it is pressed and stays so while the
// review waits to run. It sits in the review's header, next to what it replaces.
function ReviewNow({ component, reviewing, onDone }: { component: string; reviewing: boolean; onDone: () => void }) {
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState("")
  const canWrite = useCanWrite()
  // The writes are for administrators; a viewer reads the verdict and the tests.
  if (!canWrite) return null
  const go = async () => {
    setBusy(true)
    setNote("")
    const r = await call(fetch, "POST", "/api/smart/reviews", { component })
    setBusy(false)
    if (r.ok) {
      setNote("Queued. The answer becomes the newest column.")
      onDone()
    } else setNote(r.message)
  }
  return (
    <div className="flex flex-col items-end gap-1">
      <span className="flex items-center gap-2">
        <ThinkingOrb state={busy || reviewing ? "thinking" : "idle"} size={18} />
        <Button type="button" size="sm" variant="agent" disabled={busy || reviewing} onClick={go}>
          <ScanSearch aria-hidden /> Review now
        </Button>
      </span>
      {note && (
        <p role="status" className="max-w-[24ch] text-right text-xs text-ink-2">
          {note}
        </p>
      )}
    </div>
  )
}

// TestControls start a self-test: the test type and an outline button, in the
// Tests section the result will land in.
function TestControls({ node, component }: { node: string; component: string }) {
  const [busy, setBusy] = useState(false)
  const [type, setType] = useState("short")
  const [note, setNote] = useState("")
  const canWrite = useCanWrite()
  if (!canWrite) return null
  const go = async () => {
    setBusy(true)
    setNote("")
    const r = await call(fetch, "POST", `/api/smart/hosts/${encodeURIComponent(node)}/run`, { disks: [component], type })
    setBusy(false)
    setNote(r.ok ? "Test requested. It shows in this table when the drive finishes it." : r.message)
  }
  return (
    <div className="mt-2 flex flex-wrap items-center gap-2">
      <label htmlFor={`smart-type-${component}`} className="sr-only">
        Test type
      </label>
      <Select id={`smart-type-${component}`} value={type} onChange={(e) => setType(e.target.value)} className="h-8 w-auto text-[0.8125rem]">
        <option value="short">Short test</option>
        <option value="long">Long test</option>
      </Select>
      <Button type="button" size="sm" variant="outline" disabled={busy} onClick={go}>
        <Play aria-hidden /> Test now
      </Button>
      {busy && <ThinkingOrb state="thinking" size={16} />}
      {note && (
        <span role="status" className="text-[0.8125rem] text-ink-2">
          {note}
        </span>
      )}
    </div>
  )
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section aria-label={title} className="min-w-0">
      <h4 className="mb-1 text-xs font-semibold text-ink-2">{title}</h4>
      {children}
    </section>
  )
}

function TestsTable({ tests, judged }: { tests: SmartTest[]; judged?: number }) {
  return (
    <div className="border border-rule-strong bg-surface">
      <Table>
        <caption className="sr-only">Self-tests of this drive</caption>
        <TableHeader>
          <TableRow className="hover:bg-transparent">
            <TableHead scope="col">Finished</TableHead>
            <TableHead scope="col">Test</TableHead>
            <TableHead scope="col" className="text-right">
              Took
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {tests.map((t) => (
            <TableRow key={t.id}>
              <TableCell className="tabular whitespace-nowrap font-mono text-xs text-ink-2">{when(t.endedAt ?? t.startedAt, false)}</TableCell>
              <TableCell className="text-[0.8125rem]">
                {t.type} <Result result={t.result} />
                {t.id === judged && <span className="block text-xs text-ink-2">judged by the latest review</span>}
              </TableCell>
              <TableCell className="tabular whitespace-nowrap text-right font-mono text-xs text-ink-2">{duration(t) || "–"}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  )
}

function ReviewList({ reviews }: { reviews: SmartReview[] }) {
  return (
    <ul className="divide-y divide-rule border border-rule-strong bg-surface">
      {reviews.map((r) => (
        <li key={r.id} className="flex gap-2.5 px-3 py-2">
          <ThinkingOrb state={reviewOrb(r.state)} size={14} className="mt-0.5" />
          <div className="min-w-0 flex-1">
            <p className="flex flex-wrap items-baseline gap-x-2.5 text-[0.8125rem]">
              <span className="tabular font-mono text-xs text-ink-2">{when(r.finishedAt ?? r.createdAt, false)}</span>
              <Verdict review={r} />
              <span className="text-xs text-ink-2">{TRIGGER_WORD[r.trigger] ?? r.trigger}</span>
            </p>
            {r.summary && <p className="mt-0.5 max-w-[80ch] text-[0.8125rem] text-ink-2">{r.summary}</p>}
          </div>
        </li>
      ))}
    </ul>
  )
}

// What the agent knows of one drive. With full (the drive's block in
// Storage): the trend charts, the latest review with up to four reviews in
// the matrix, and the tests and earlier reviews below. Without (the issue
// page): the latest review against the one before, and the test it judged.
function SmartDetail({ node, component, tick, full }: { node: string; component: string; tick: number; full: boolean }) {
  const [version, setVersion] = useState(0)
  const n = tick + version * 1000003
  const q = `component=${encodeURIComponent(component)}`
  const reviews = useJSON<SmartReview[]>(`/api/smart/reviews?${q}&limit=6`, n)
  const tests = useJSON<SmartTest[]>(`/api/smart/tests?node=${encodeURIComponent(node)}&${q}&limit=50`, n)
  const canTest = useCanTest(node, component)
  if (reviews.signedOut || tests.signedOut) return <SignInAgain />
  if (reviews.error || tests.error) return <p className="px-4 py-3 text-[0.8125rem] text-ink-2">SMART data could not be loaded. The panel retries with the next refresh.</p>
  if (!reviews.data || !tests.data) return <span aria-hidden className="skeleton m-4 h-16!" />
  const { latest, newer } = splitReviews(reviews.data)
  const before = latest ? reviews.data.filter((r) => r.id < latest.id) : []
  const judged = latest?.testId !== undefined ? tests.data.find((t) => t.id === latest.testId) : undefined
  const last = judged ?? tests.data[0]
  const reviewNow = <ReviewNow component={component} reviewing={newer?.state === "pending"} onDone={() => setVersion((v) => v + 1)} />
  const tested = canTest ? <TestControls node={node} component={component} /> : null
  const earlier = full ? reviews.data.filter((r) => r.id !== latest?.id && r.id !== newer?.id && (r.summary || r.state === "failed")) : []
  return (
    <div className="@container space-y-4 px-4 py-3">
      {newer && (
        <p role="status" className="flex items-center gap-2 text-[0.8125rem] text-ink-2">
          <ThinkingOrb state={reviewOrb(newer.state)} size={14} />A newer review is {STATE_WORD[newer.state] ?? newer.state}
        </p>
      )}
      {latest ? (
        <div className="space-y-3">
          <ReviewHead review={latest} previous={before.find((r) => r.state === "done")} action={reviewNow} />
          {full && <Trends node={node} component={component} tick={tick} reviews={reviews.data} tests={tests.data} />}
          <AgentPanel review={latest} />
          {(() => {
            const m = buildMatrix([latest, ...before], full ? 4 : 2)
            return m.rows.length > 0 ? <SignalMatrix matrix={m} /> : null
          })()}
        </div>
      ) : (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="flex items-center gap-2 text-[0.8125rem] text-ink-2">
              <ThinkingOrb state="idle" size={14} />
              No review yet
            </p>
            {reviewNow}
          </div>
          {full && <Trends node={node} component={component} tick={tick} reviews={reviews.data} tests={tests.data} />}
        </>
      )}
      {full ? (
        <div className="grid gap-x-8 gap-y-4 @4xl:grid-cols-[1fr_1.45fr]">
          <Section title="Tests">
            {tests.data.length > 0 ? <TestsTable tests={tests.data.slice(0, 12)} judged={judged?.id} /> : <p className="text-[0.8125rem] text-ink-2">No SMART test is stored for this drive</p>}
            {tested}
          </Section>
          {earlier.length > 0 && (
            <Section title="Earlier reviews">
              <ReviewList reviews={earlier} />
            </Section>
          )}
        </div>
      ) : (
        <Section title={judged ? "Test the review judged" : "Last test"}>
          {last ? <SmartTestLine t={last} /> : <p className="text-[0.8125rem] text-ink-2">No SMART test is stored for this drive</p>}
          {tested}
        </Section>
      )}
    </div>
  )
}

// The drive's block on the Storage screen, opened from its row. It loads only
// while it is on screen.
export function SmartDriveBlock({ node, component, tick }: { node: string; component: string; tick: number }) {
  return (
    <section aria-label="SMART tests" className="border-t border-rule bg-sunk/40">
      <h3 className="px-4 pt-3 text-[0.9375rem] font-bold">SMART tests</h3>
      <SmartDetail node={node} component={component} tick={tick} full />
      <div className="px-4 pb-3">
        <DiskLifecycle node={node} component={component} tick={tick} />
      </div>
    </section>
  )
}

// The issue page's SMART panel: the latest review of the disk an issue is on
// against the one before, and the test it judged, with the way to the drive on
// the Storage screen. Nothing for any other item.
export function SmartIssuePanel({ node, itemKey, tick }: { node: string; itemKey: string; tick: number }) {
  const component = diskOfItem(itemKey)
  if (!component || !node) return null
  return (
    <section aria-labelledby="smart-h" className="border border-rule-strong bg-surface">
      <h2 id="smart-h" className="border-b border-rule px-4 py-2.5 text-[0.9375rem] font-bold">
        SMART
      </h2>
      <SmartDetail node={node} component={component} tick={tick} full={false} />
      <p className="px-4 pb-3 text-[0.8125rem]">
        <a href={smartHash(node, component)} className="underline underline-offset-2">
          Open the drive in Storage
        </a>
      </p>
    </section>
  )
}
