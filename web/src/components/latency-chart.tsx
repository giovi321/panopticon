import { timeText, uptimeText, type Bucket } from "@/lib/checks"
import { fmt, tickLabel, timeTicks, yScale } from "@/lib/series"
import { cn } from "@/lib/utils"

// The plot is stretched to the panel's width, so the axis texts are HTML.
const W = 600
const H = 140

type Point = { x: number; min: number; avg: number; max: number }

// LatencyChart draws the response time of each bucket: a band from the fastest
// to the slowest result and a line at the average. A bucket without results
// breaks both.
export function LatencyChart({ buckets, from, to }: { buckets: Bucket[]; from: string; to: string }) {
  if (buckets.length === 0) return null
  const fromMs = Date.parse(from)
  const span = Math.max(1, Date.parse(to) - fromMs)
  const slot = W / buckets.length
  const runs: Point[][] = []
  let run: Point[] | null = null
  for (const b of buckets) {
    if (b.minMs === null || b.avgMs === null || b.maxMs === null) {
      run = null
      continue
    }
    if (!run) runs.push((run = []))
    run.push({ x: ((Date.parse(b.at) - fromMs) / span) * W + slot / 2, min: b.minMs, avg: b.avgMs, max: b.maxMs })
  }
  if (runs.length === 0) return <p className="text-[0.8125rem] text-ink-3">No response times in this range</p>

  const scale = yScale([0, ...runs.flat().map((p) => p.max)], "ms")
  const y = (v: number) => H - ((v - scale.lo) / (scale.hi - scale.lo)) * H
  const at = (x: number, v: number) => `${x.toFixed(1)} ${y(v).toFixed(1)}`
  // A run of one bucket is as wide as its slice, or it would not show.
  const wide = runs.map((r) => (r.length > 1 ? r : [{ ...r[0], x: r[0].x - slot / 2 }, { ...r[0], x: r[0].x + slot / 2 }]))
  const band = wide.map((r) => `M${[...r.map((p) => at(p.x, p.max)), ...[...r].reverse().map((p) => at(p.x, p.min))].join("L")}Z`).join("")
  const avg = wide.map((r) => `M${r.map((p) => at(p.x, p.avg)).join("L")}`).join("")
  const ticks = timeTicks(fromMs, fromMs + span, 4)

  return (
    <div className="time-chart">
      <p className="tabular font-mono text-[0.6875rem] text-ink-3">{fmt(scale.hi)} ms</p>
      <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" role="img" aria-label="Response time, fastest to slowest with the average" className="block h-36 w-full">
        {scale.ticks.map((v) => (
          <line key={v} x1={0} x2={W} y1={y(v)} y2={y(v)} className="chart-grid" vectorEffect="non-scaling-stroke" />
        ))}
        <path d={band} data-part="band" className="fill-ink/15" />
        <path d={avg} data-part="avg" className="chart-line line-ink" strokeWidth={1.5} vectorEffect="non-scaling-stroke" />
      </svg>
      <div aria-hidden className="relative h-4 font-mono text-[0.6875rem] text-ink-3">
        {ticks.map((t) => {
          const left = ((t - fromMs) / span) * 100
          // A tick at an edge would be cut off.
          return left < 5 || left > 95 ? null : (
            <span key={t} className="absolute -translate-x-1/2 whitespace-nowrap" style={{ left: `${left}%` }}>
              {tickLabel(t, span)}
            </span>
          )
        })}
      </div>
    </div>
  )
}

// UptimeBars draws one bar per bucket: up when every counted result was good,
// down when one failed, a stub without results.
export function UptimeBars({ buckets }: { buckets: Bucket[] }) {
  if (buckets.length === 0) return null
  const stateOf = (b: Bucket) => (b.uptime.ratio === null ? "none" : b.uptime.ratio >= 1 ? "up" : "down")
  const down = buckets.filter((b) => stateOf(b) === "down").length
  return (
    <div role="img" aria-label={`Uptime of ${buckets.length} periods: ${down} with failures`} className="flex h-6 items-end gap-px">
      {buckets.map((b) => {
        const s = stateOf(b)
        return (
          <span
            key={b.at}
            data-state={s}
            title={`${timeText(b.at)}, ${uptimeText(b.uptime)}`}
            className={cn("block min-w-0 flex-1", s === "up" ? "h-6 bg-up" : s === "down" ? "h-6 bg-blaze" : "h-1.5 bg-ink-3")}
          />
        )
      })}
    </div>
  )
}
