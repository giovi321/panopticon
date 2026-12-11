import { DIAL, dialArc, dialPoint, fraction, toneOf, type Levels } from "@/lib/gauge"
import { fmt } from "@/lib/series"

// Gauge: one value against its levels on a 240 degree dial, as on the
// mockup. The track is the meter track; the filled arc is ink 3 below the
// warning level, ochre at or past it and blaze at or past the critical one,
// and the figure takes the same colour. Each level is a short tick across
// the rim (ink for warning, blaze for critical). The figure and unit sit in
// the middle in Mono; the caption is drawn by the card.
export function Gauge({
  value,
  levels,
  lo,
  hi,
  unit,
  label,
  size = 104,
  fluid,
}: {
  value: number | null
  levels: Levels
  lo: number
  hi: number
  unit?: string
  label: string
  size?: number
  // fluid fills the width of its box, up to 11 rem, instead of size px.
  fluid?: boolean
}) {
  const tone = toneOf(value, levels)
  const f = value === null ? 0 : fraction(value, lo, hi)
  const tick = (lvl: number | null, crit: boolean) => {
    if (lvl === null || lvl < lo || lvl > hi) return null
    const at = fraction(lvl, lo, hi)
    const [x0, y0] = dialPoint(at, DIAL.r - 4.5)
    const [x1, y1] = dialPoint(at, DIAL.r + 6)
    return <line x1={x0} y1={y0} x2={x1} y2={y1} className={crit ? "gauge-tick-crit" : "gauge-tick"} />
  }
  const words =
    value === null
      ? `${label}: no value`
      : `${label}: ${fmt(value)}${unit ? ` ${unit}` : ""}` +
        (tone === "blaze" ? `, at or past the critical level ${fmt(levels.crit)}` : tone === "ochre" ? `, at or past the warning level ${fmt(levels.warn)}` : "")
  return (
    <svg
      viewBox="0 0 100 86"
      {...(fluid ? { style: { width: "100%", maxWidth: "11rem", height: "auto" } } : { width: size, height: size * 0.86 })}
      role="img"
      aria-label={words}
      className="gauge"
      data-tone={tone}
    >
      <title>{words}</title>
      <path d={dialArc(0, 1)} className="gauge-track" />
      {value !== null && f > 0 && <path d={dialArc(0, Math.max(f, 0.004))} className="gauge-fill" />}
      {tick(levels.warn, false)}
      {tick(levels.crit, true)}
      <text x="50" y="56" textAnchor="middle" className="gauge-figure">
        {value === null ? "–" : fmt(value)}
      </text>
      {unit && (
        <text x="50" y="70" textAnchor="middle" className="gauge-unit">
          {unit}
        </text>
      )}
    </svg>
  )
}
