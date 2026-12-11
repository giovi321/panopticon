import { cn } from "@/lib/utils"

// LimitMeter draws where the current value sits against the limits. The marks
// use ink weight and labels, not colours: raise is a heavy ink line, clear a
// thin ink-2 line, worse a dashed line, the previous raise a thin light line.
// The value is the ochre fill. min and max come from meterRange, which keeps
// every mark inside the bar; a mark outside is clamped to the edge.
export type LimitMeterProps = {
  min: number
  max: number
  value: number | null
  raise: number
  clear?: number
  worse?: number
  // was is the raise limit before the draft's edit.
  was?: number
  unit?: string
}

const fmt = (v: number) => String(Number(v.toPrecision(6)))

export function LimitMeter({ min, max, value, raise, clear, worse, was, unit }: LimitMeterProps) {
  const span = max - min || 1
  const pos = (v: number) => Math.min(100, Math.max(0, ((v - min) / span) * 100))
  const zero = pos(0)
  const u = unit ? ` ${unit}` : ""
  const fill = value === null ? null : { left: Math.min(zero, pos(value)), width: Math.abs(pos(value) - zero) }
  const mid = (min + max) / 2
  return (
    <div className="mt-3" role="img" aria-label={meterLabel({ value, raise, clear, worse, was, unit })}>
      <div className="relative h-2 border border-rule bg-sunk">
        {fill && <div className="absolute inset-y-0 bg-ochre" style={{ left: `${fill.left}%`, width: `${fill.width}%` }} />}
        {clear !== undefined && <span className="absolute -top-1 -bottom-1 w-px bg-ink-2" style={{ left: `${pos(clear)}%` }} />}
        {worse !== undefined && <span className="absolute -top-1 -bottom-1 w-0 border-l-2 border-dashed border-ink-2" style={{ left: `${pos(worse)}%` }} />}
        {was !== undefined && <span className="absolute -top-1 -bottom-1 w-px bg-ink-3" style={{ left: `${pos(was)}%` }} />}
        <span className="absolute -top-1 -bottom-1 w-0.5 bg-ink" style={{ left: `${pos(raise)}%` }} />
      </div>
      <div className="mt-1 flex justify-between font-mono text-xs tabular text-ink-3" aria-hidden>
        <span>{fmt(min)}</span>
        <span>{fmt(mid)}</span>
        <span>
          {fmt(max)}
          {u}
        </span>
      </div>
      <p className="mt-1 flex flex-wrap gap-x-3.5 gap-y-1 text-xs text-ink-2" aria-hidden>
        {value !== null && (
          <span className="inline-flex items-center gap-1.5">
            <i className="inline-block h-2 w-2.5 bg-ochre" />
            now <span className="font-mono tabular text-ink">{fmt(value) + u}</span>
          </span>
        )}
        <span className="inline-flex items-center gap-1.5">
          <i className="inline-block h-0.5 w-2.5 bg-ink" />
          raise <span className="font-mono tabular text-ink">{fmt(raise)}</span>
          {was !== undefined && was !== raise && (
            <>
              {" "}
              (was <span className="font-mono tabular text-ink">{fmt(was)}</span>)
            </>
          )}
        </span>
        {clear !== undefined && (
          <span className="inline-flex items-center gap-1.5">
            <i className="inline-block h-2.5 w-px bg-ink-2" />
            clear <span className="font-mono tabular text-ink">{fmt(clear)}</span>
          </span>
        )}
        {worse !== undefined && (
          <span className="inline-flex items-center gap-1.5">
            <i className={cn("inline-block h-2.5 w-0 border-l-2 border-dashed border-ink-2")} />
            worse <span className="font-mono tabular text-ink">{fmt(worse)}</span>
          </span>
        )}
      </p>
    </div>
  )
}

function meterLabel(p: { value: number | null; raise: number; clear?: number; worse?: number; was?: number; unit?: string }): string {
  const u = p.unit ? ` ${p.unit}` : ""
  const parts = [p.value === null ? "no value now" : `now ${fmt(p.value)}${u}`, `raise ${fmt(p.raise)}${u}`]
  if (p.was !== undefined && p.was !== p.raise) parts[1] += ` (was ${fmt(p.was)})`
  if (p.clear !== undefined) parts.push(`clear ${fmt(p.clear)}${u}`)
  if (p.worse !== undefined) parts.push(`worse ${fmt(p.worse)}${u}`)
  return `Limits: ${parts.join(", ")}`
}
