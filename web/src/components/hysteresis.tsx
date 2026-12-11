import { parseCondition, type Condition, type RuleItem, type Severity } from "@/lib/rules"

// Hysteresis preview: the raise and clear levels as horizontal lines on a
// vertical scale, the band between them hatched and labelled, and the current
// value of every matched item as a tick. When the levels cannot be drawn, one
// sentence says why.

const W = 360
const H = 236
const X0 = 46 // plot left
const X1 = 248 // plot right
const TOP = 14
const BOT = 218
const TICK_X = 196 // value ticks sit in a column of their own
const LBL_X = 262 // level labels sit in a column right of the plot

function holds(c: Condition, v: number): boolean {
  switch (c.op) {
    case ">": return v > c.value
    case ">=": return v >= c.value
    case "<": return v < c.value
    case "<=": return v <= c.value
    case "==": return v === c.value
    default: return v !== c.value
  }
}

// nice rounds a span's end points to 1, 2 or 5 times a power of ten.
function niceBounds(lo: number, hi: number): [number, number] {
  const span = hi - lo || 1
  const raw = span / 4
  const mag = Math.pow(10, Math.floor(Math.log10(raw)))
  const step = [1, 2, 5, 10].map((m) => m * mag).find((s) => s >= raw) ?? 10 * mag
  return [Math.floor(lo / step) * step, Math.ceil(hi / step) * step]
}

const num = (n: number) => String(Math.round(n * 100) / 100)


export function Hysteresis({
  type,
  raise,
  clear,
  worse,
  severity,
  items,
  raiseFor,
  clearFor,
}: {
  type: "threshold" | "availability"
  raise: string
  clear: string
  worse: string
  severity: Severity
  items: RuleItem[]
  raiseFor: string
  clearFor: string
}) {
  const box = "border border-rule-strong bg-surface"
  if (type === "availability") {
    return (
      <div className={`${box} p-3 text-sm text-ink-2`}>
        An availability rule has no levels. It raises when a matched host stays down for{" "}
        <span className="font-mono text-ink">{raiseFor || "2m"}</span> and clears after it has been up for{" "}
        <span className="font-mono text-ink">{clearFor || "1m"}</span>.
      </div>
    )
  }
  const r = parseCondition(raise)
  const c = parseCondition(clear)
  const w = parseCondition(worse)
  const sentence = (t: string) => (
    <div className={`${box} p-3 text-sm text-ink-2`}>
      <span className="font-semibold text-ink">Levels not drawn.</span> {t}
    </div>
  )
  if (!raise.trim() && !clear.trim()) return sentence("Write a raise and a clear condition, such as [VALUE] > 90 and [VALUE] < 85, to see them against the current values.")
  if (!r) return sentence("The raise condition is not readable yet. Write it as [VALUE] > 90.")
  if (!c) return sentence("The clear condition is not readable yet. Write it as [VALUE] < 85.")
  if (r.bool || c.bool) return sentence("A true/false condition has two states and no band between them.")
  if (r.op === "==" || r.op === "!=" || c.op === "==" || c.op === "!=")
    return sentence(`A condition with ${r.op === "==" || r.op === "!=" ? r.op : c.op} compares one exact value, so there is no level to draw. Use > or < to get a band.`)

  const above = r.op === ">" || r.op === ">="
  const clearAbove = c.op === ">" || c.op === ">="
  if (above === clearAbove) return sentence("The clear condition points the same way as the raise condition, so the issue could never clear. Raise on > and clear on <, or the reverse.")
  if (above ? c.value > r.value : c.value < r.value)
    return sentence(`The clear level ${num(c.value)} lies on the wrong side of the raise level ${num(r.value)}: the issue would clear before it raised.`)

  const vals = items.filter((i) => i.kind === "number" && i.num !== undefined)
  const units = [...new Set(vals.map((i) => i.unit ?? ""))]
  const unit = units.length === 1 ? units[0] : ""
  const levels = [r.value, c.value, ...(w && !w.bool ? [w.value] : [])]
  const all = [...levels, ...vals.map((i) => i.num as number)]
  let lo: number, hi: number
  if (Math.min(...all) >= 0 && Math.max(...all) <= 100) [lo, hi] = [0, 100]
  else {
    const pad = (Math.max(...all) - Math.min(...all) || 1) * 0.12
    ;[lo, hi] = niceBounds(Math.min(...all) - pad, Math.max(...all) + pad)
  }
  const y = (v: number) => TOP + ((hi - v) / (hi - lo)) * (BOT - TOP)
  const yr = y(r.value)
  const yc = y(c.value)
  const bandTop = Math.min(yr, yc)
  const bandH = Math.abs(yr - yc)
  const col = severity === "critical" ? "var(--blaze)" : "var(--ochre)"
  const u = unit === "%" ? " %" : unit ? ` ${unit}` : ""

  // value ticks, with labels pushed apart so they do not overprint
  const ticks = [...vals]
    .map((i) => ({ i, y: y(i.num as number) }))
    .sort((a, b) => a.y - b.y)
  const showLabels = ticks.length <= 8
  let prev = -Infinity
  const placed = ticks.map((t) => {
    const ly = Math.max(t.y, prev + 12)
    prev = ly
    return { ...t, ly }
  })

  const over = vals.filter((i) => holds(r, i.num as number))
  const top = [...vals].sort((a, b) => (above ? (b.num as number) - (a.num as number) : (a.num as number) - (b.num as number)))[0]
  const summary = [
    `Raise ${above ? "above" : "below"} ${num(r.value)}${u}, clear ${clearAbove ? "above" : "below"} ${num(c.value)}${u}.`,
    r.value === c.value ? "No hysteresis band." : `Hysteresis band from ${num(Math.min(r.value, c.value))} to ${num(Math.max(r.value, c.value))}${u}.`,
    vals.length ? `${vals.length} matched ${vals.length === 1 ? "item" : "items"}, ${over.length} past the raise level.` : "No matched items have a value yet.",
  ].join(" ")

  // Level labels live in the right-hand column, pushed apart so none overprint.
  const wv = w && !w.bool ? w : null
  const raw = [
    { key: "raise", y: yr, word: "raise", cond: r, color: col },
    { key: "clear", y: yc, word: "clear", cond: c, color: "var(--ink)" },
    ...(wv ? [{ key: "worse", y: y(wv.value), word: "worse", cond: wv, color: "var(--ink-2)" }] : []),
    ...(bandH > 0 ? [{ key: "band", y: bandTop + bandH / 2, word: "hysteresis", cond: null, color: "var(--ink)" }] : []),
  ].sort((a, b) => a.y - b.y)
  let last = -Infinity
  const labels = raw.map((l) => {
    const ly = Math.max(l.y, last + 15)
    last = ly
    return { ...l, ly }
  })
  return (
    <figure className={`${box} p-3`}>
      <svg viewBox={`0 0 ${W} ${H}`} role="img" aria-label={summary} className="block h-auto w-full max-w-md" fontSize="12" fontFamily="var(--font-sans)">
        <defs>
          <pattern id="hys-hatch" width="5" height="5" patternUnits="userSpaceOnUse" patternTransform="rotate(135)">
            <line x1="0" y1="0" x2="0" y2="5" stroke="var(--rule-strong)" strokeWidth="1" />
          </pattern>
        </defs>
        {/* scale */}
        <line x1={X0} x2={X1} y1={y(hi)} y2={y(hi)} stroke="var(--rule)" />
        <line x1={X0} x2={X1} y1={y(lo)} y2={y(lo)} stroke="var(--rule-strong)" />
        <text x={X0 - 6} y={y(hi) + 4} textAnchor="end" fill="var(--ink-3)" fontFamily="var(--font-mono)">{num(hi)}</text>
        <text x={X0 - 6} y={y(lo) + 4} textAnchor="end" fill="var(--ink-3)" fontFamily="var(--font-mono)">{num(lo)}</text>
        {unit && <text x={X0 - 6} y={y(lo) + 17} textAnchor="end" fill="var(--ink-3)" fontFamily="var(--font-mono)">{unit}</text>}

        {/* band between the two levels, bracketed in the label column */}
        {bandH > 0 && (
          <>
            <rect x={X0} y={bandTop} width={X1 - X0} height={bandH} fill="url(#hys-hatch)" />
            <path d={`M${X1 + 4} ${bandTop} h3 v${bandH} h-3`} fill="none" stroke="var(--ink)" strokeWidth="1" />
          </>
        )}
        {wv && <line x1={X0} x2={X1} y1={y(wv.value)} y2={y(wv.value)} stroke="var(--ink-2)" strokeWidth="1" strokeDasharray="4 3" />}
        <line x1={X0} x2={X1} y1={yc} y2={yc} stroke="var(--ink)" strokeWidth="1.5" />
        <line x1={X0} x2={X1} y1={yr} y2={yr} stroke={col} strokeWidth="2.5" />
        {labels.map((l) => (
          <text key={l.key} x={LBL_X} y={l.ly + 4} fill={l.color} fontWeight={l.key === "raise" ? 600 : 400}>
            {l.word}
            {l.cond && (
              <tspan fontFamily="var(--font-mono)" fontWeight={600}>
                {" "}
                {l.cond.op} {num(l.cond.value)}
              </tspan>
            )}
          </text>
        ))}

        {/* current values */}
        {placed.map((t) => {
          const isOver = holds(r, t.i.num as number)
          return (
            <g key={t.i.id}>
              <title>{`${t.i.node} ${t.i.key}: ${t.i.value}${t.i.unit ?? ""}`}</title>
              <line x1={TICK_X} x2={TICK_X + 28} y1={t.y} y2={t.y} stroke={isOver ? col : "var(--ink-3)"} strokeWidth="3" />
              {showLabels && (
                <text x={TICK_X - 5} y={t.ly + 4} textAnchor="end" fontFamily="var(--font-mono)" fill={isOver ? col : "var(--ink-2)"} fontWeight={isOver ? 700 : 500} stroke="var(--surface)" strokeWidth="3" paintOrder="stroke">
                  {num(t.i.num as number)}
                </text>
              )}
            </g>
          )
        })}
      </svg>
      <figcaption className="mt-2 text-[0.8125rem] text-ink-2">
        {vals.length === 0 ? (
          "No matched item has a value yet, so there are no ticks."
        ) : (
          <>
            <span className="tabular font-semibold text-ink">{vals.length}</span> matched {vals.length === 1 ? "item" : "items"} now;{" "}
            <span className={over.length ? "tabular font-bold " + (severity === "critical" ? "text-blaze" : "text-ochre") : "tabular font-semibold text-ink"}>{over.length}</span> past the raise level.
            {top && (
              <>
                {" "}
                {above ? "Highest" : "Lowest"} is <span className="font-mono text-ink">{num(top.num as number)}{u}</span> on <span className="font-mono text-ink">{top.node}</span> <span className="font-mono text-ink">{top.key}</span>.
              </>
            )}
          </>
        )}
        {r.value !== c.value && (
          <>
            {" "}
            Raises after <span className="font-mono text-ink">{raiseFor || "0s"}</span> past the raise level; clears after <span className="font-mono text-ink">{clearFor || "0s"}</span> past the clear level.
          </>
        )}
      </figcaption>
    </figure>
  )
}

