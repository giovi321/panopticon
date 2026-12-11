import { useEffect, useId, useRef, useState, type KeyboardEvent, type PointerEvent } from "react"
import { cn } from "@/lib/utils"
import { fmt, linePath, tickLabel, timeTicks, yScale, type FixedRange, type Series } from "@/lib/series"

// Line styles in the order of the card's node list, after the line drawn
// in ink. The estate's colours carry states, so lines are told apart by
// weight, grey step and dash, and each is named at its end.
export const LINE_STYLES: { cls: string; w: number; dash?: string }[] = [
  { cls: "line-ink", w: 2.25 },
  { cls: "line-2", w: 1.5 },
  { cls: "line-3", w: 1.25, dash: "4 3" },
  { cls: "line-3", w: 1.25 },
  { cls: "line-3", w: 1.25, dash: "1 3" },
  { cls: "line-2", w: 1.25, dash: "6 2 1 2" },
]

export type ChartLine = { series: Series; name: string; style: number }

function useSize<T extends HTMLElement>() {
  const ref = useRef<T>(null)
  const [size, setSize] = useState({ w: 0, h: 0 })
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const ro = new ResizeObserver(([e]) => setSize({ w: Math.round(e.contentRect.width), h: Math.round(e.contentRect.height) }))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  return { ref, ...size }
}

// TimeChart draws one or more series of the same item on one time axis and
// one value axis, with an optional limit line. Hover, touch or the arrow
// keys move a crosshair that lists every line's value at that time.
export function TimeChart({
  lines,
  from,
  to,
  unit,
  limit,
  label,
  fixed,
}: {
  lines: ChartLine[]
  from: string
  to: string
  unit?: string
  limit: number | null
  label: string
  // fixed is the card's own minimum and maximum of the value axis.
  fixed?: FixedRange
}) {
  const { ref, w, h } = useSize<HTMLDivElement>()
  const [at, setAt] = useState<number | null>(null)
  const titleId = useId()
  const n = Math.max(0, ...lines.map((l) => l.series.points.length))
  const fromMs = Date.parse(from)
  const toMs = Date.parse(to)
  const values = lines.flatMap((l) => l.series.points.flatMap((p) => (p.v === null ? [] : [p.v])))
  const scale = yScale(values, unit, fixed)
  const narrow = w < 380
  const L = 34
  // The label column fits the longest "name value" end label (10 px Mono
  // is about 6.1 px a character), up to 40 % of the width.
  const longest = Math.max(0, ...lines.map((l) => Math.min(17, l.name.length) + 1 + fmt(l.series.points.at(-1)?.v ?? null).length + 2))
  const R = narrow ? 8 : Math.min(w * 0.4, Math.max(64, longest * 6.1 + 12))
  const T = 10
  const B = 22
  const plotW = Math.max(10, w - L - R)
  const plotH = Math.max(10, h - T - B)
  const X = (i: number) => L + (n <= 1 ? 0 : (i / (n - 1)) * plotW)
  const Y = (v: number) => T + (1 - (v - scale.lo) / (scale.hi - scale.lo)) * plotH
  const Xt = (ms: number) => L + ((ms - fromMs) / (toMs - fromMs)) * plotW
  const ticks = timeTicks(fromMs, toMs, Math.max(2, Math.floor(plotW / 70)))
  const showLimit = limit !== null && limit >= scale.lo && limit <= scale.hi
  // A limit outside the axis does not stretch it: a small marker says so.
  const limitSide = limit === null || showLimit ? null : limit > scale.hi ? "above" : "below"

  // End labels: each line named at its last value, pushed apart to 12 px.
  const ends = lines
    .map((l) => {
      let i = l.series.points.length - 1
      while (i >= 0 && l.series.points[i].v === null) i--
      return i < 0 ? null : { l, v: l.series.points[i].v as number, y: Y(l.series.points[i].v as number) }
    })
    .filter((e): e is { l: ChartLine; v: number; y: number } => e !== null)
    .sort((a, b) => a.y - b.y)
  for (let i = 1; i < ends.length; i++) if (ends[i].y - ends[i - 1].y < 12) ends[i].y = ends[i - 1].y + 12

  const pick = (e: PointerEvent<SVGSVGElement>) => {
    const r = e.currentTarget.getBoundingClientRect()
    const x = e.clientX - r.left
    if (x < L - 4 || x > L + plotW + 4 || n < 2) return setAt(null)
    setAt(Math.max(0, Math.min(n - 1, Math.round(((x - L) / plotW) * (n - 1)))))
  }
  const onKey = (e: KeyboardEvent<SVGSVGElement>) => {
    if (n < 2) return
    const step = e.shiftKey ? Math.max(1, Math.round(n / 12)) : 1
    if (e.key === "ArrowLeft") setAt((a) => Math.max(0, (a ?? n - 1) - step))
    else if (e.key === "ArrowRight") setAt((a) => Math.min(n - 1, (a ?? n - 1) + step))
    else if (e.key === "Home") setAt(0)
    else if (e.key === "End") setAt(n - 1)
    else if (e.key === "Escape") setAt(null)
    else return
    e.preventDefault()
  }

  const anyPoint = lines.find((l) => l.series.points.length)?.series.points ?? []
  const atT = at !== null ? anyPoint[at]?.t : undefined
  const rows =
    at === null
      ? []
      : lines
          .map((l) => ({ l, v: l.series.points[at]?.v ?? null }))
          .sort((a, b) => (b.v ?? -Infinity) - (a.v ?? -Infinity))
  const tipLeft = at === null ? 0 : X(at) + 10 + 168 > w ? X(at) - 10 - 168 : X(at) + 10

  return (
    <div className="flex h-full min-h-0 w-full flex-col">
      {narrow && lines.length > 1 && <Legend lines={lines} />}
    <div ref={ref} className="relative min-h-0 w-full flex-1">
      {w > 0 && h > 0 && (
        <svg
          width={w}
          height={h}
          viewBox={`0 0 ${w} ${h}`}
          role="img"
          aria-labelledby={titleId}
          tabIndex={0}
          onPointerMove={pick}
          onPointerDown={pick}
          onPointerLeave={() => setAt(null)}
          onKeyDown={onKey}
          onBlur={() => setAt(null)}
          className="time-chart block touch-pan-y outline-none focus-visible:outline-2 focus-visible:outline-offset-2"
        >
          <title id={titleId}>{label}. Arrow keys move along the time axis.</title>
          {scale.ticks.map((v) => (
            <g key={v}>
              <line x1={L} x2={L + plotW} y1={Y(v)} y2={Y(v)} className="chart-grid" />
              <text x={L - 6} y={Y(v) + 3.5} textAnchor="end" className="chart-axis">
                {fmt(v)}
              </text>
            </g>
          ))}
          {ticks.map((t) => (
            <text key={t} x={Xt(t)} y={h - 6} textAnchor="middle" className="chart-axis">
              {tickLabel(t, toMs - fromMs)}
            </text>
          ))}
          {showLimit && (
            <g>
              <line x1={L} x2={L + plotW} y1={Y(limit)} y2={Y(limit)} className="chart-limit" />
              <text x={L + 4} y={Y(limit) - 4} className="chart-limit-text">
                limit {fmt(limit)}
              </text>
            </g>
          )}
          {limit !== null && limitSide && (
            <text x={L + plotW - 2} y={limitSide === "above" ? T + 9 : T + plotH - 4} textAnchor="end" className="chart-limit-text">
              {limitSide === "above" ? `limit ${fmt(limit)} above` : `limit ${fmt(limit)} below`}
            </text>
          )}
          <clipPath id={`${titleId}-clip`}>
            <rect x={L} y={T - 2} width={plotW + 2} height={plotH + 4} />
          </clipPath>
          <g clipPath={`url(#${titleId}-clip)`}>
          {[...lines].reverse().map((l) => {
            const s = LINE_STYLES[l.style % LINE_STYLES.length]
            return (
              <path
                key={l.series.item}
                d={linePath(
                  l.series.points.map((p) => p.v),
                  X,
                  Y,
                )}
                className={cn("chart-line", s.cls)}
                strokeWidth={s.w}
                strokeDasharray={s.dash}
              />
            )
          })}
          </g>
          {showLimit &&
            lines.flatMap((l) =>
              l.series.points.map((p, i) =>
                p.v !== null && p.v >= limit ? <rect key={`${l.series.item}-${i}`} x={X(i) - 2} y={Y(p.v) - 2} width={4} height={4} className="chart-over" /> : null,
              ),
            )}
          {!narrow &&
            ends.map((e) => (
              <text key={e.l.series.item} x={L + plotW + 8} y={e.y + 3.5} className={cn("chart-end", e.l.style === 0 && "chart-end-ink")}>
                {e.l.name.length > 16 ? `${e.l.name.slice(0, 15)}…` : e.l.name} {fmt(e.v)}
              </text>
            ))}
          {at !== null && <line x1={X(at)} x2={X(at)} y1={T} y2={T + plotH} className="chart-cross" />}
        </svg>
      )}
      {at !== null && atT && (
        <div aria-live="polite" className="chart-tip pointer-events-none absolute top-3 w-[168px] border border-rule-strong bg-surface px-2 py-1.5" style={{ left: tipLeft }}>
          <p className="font-mono text-[0.6875rem] text-ink-2">{tickLabel(Date.parse(atT), 0)}</p>
          {rows.map(({ l, v }) => {
            const over = limit !== null && v !== null && v >= limit
            return (
              <p key={l.series.item} className={cn("flex justify-between gap-2 font-mono text-[0.6875rem]", over ? "font-bold text-ochre" : "text-ink")}>
                <span className="truncate">{l.name}</span>
                <span className="tabular">{fmt(v)}</span>
              </p>
            )
          })}
        </div>
      )}
    </div>
    </div>
  )
}

// Legend names each line with a sample of its stroke; shown when the chart
// is too narrow to name lines at their ends.
export function Legend({ lines }: { lines: ChartLine[] }) {
  return (
    <ul className="mb-1 flex flex-wrap gap-x-3 gap-y-0.5" aria-hidden>
      {lines.map((l) => {
        const s = LINE_STYLES[l.style % LINE_STYLES.length]
        return (
          <li key={l.series.item} className="flex items-center gap-1 font-mono text-[0.6875rem] text-ink-2">
            <svg width="18" height="6" className="time-chart">
              <line x1="0" x2="18" y1="3" y2="3" className={cn("chart-line", s.cls)} strokeWidth={s.w} strokeDasharray={s.dash} />
            </svg>
            {l.name}
          </li>
        )
      })}
    </ul>
  )
}
