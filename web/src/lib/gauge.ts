// Gauge levels and scale: which rule levels apply to one item, where a value
// stands against them, and the arc a gauge draws. The levels come from the
// enabled threshold rules that select the item, so a gauge marks the same
// values the rules would page for.
import { glob, parseCondition, type Rule, type RuleNode } from "@/lib/rules"

export type Levels = {
  // warn and crit are the raise levels of the warning and critical rules;
  // below is true when the rules raise on low values (a battery, free space).
  warn: number | null
  crit: number | null
  below: boolean
  // from names the rule the first level came from, for the editor.
  from: string | null
}

export const NO_LEVELS: Levels = { warn: null, crit: null, below: false, from: null }

type RuleLike = Pick<Rule, "name" | "type" | "selector" | "raise" | "severity" | "enabled">

// selects reports whether a rule watches node/key. Kinds and tags are only
// checked when the node is known.
export function selects(r: RuleLike, node: string, key: string, info?: RuleNode): boolean {
  if (!glob(r.selector.node, node) || !glob(r.selector.key, key)) return false
  if (!info) return true
  const kinds = r.selector.kinds ?? []
  if (kinds.length && !kinds.includes(info.kind)) return false
  const tags = r.selector.tags ?? []
  return tags.every((t) => info.tags?.includes(t))
}

// levelsFor reads the levels of the enabled threshold rules that select the
// item. Several rules of one severity give the level reached first: the
// lowest for rules on high values, the highest for rules on low values.
// Rules on high values win over rules on low ones.
export function levelsFor(rules: RuleLike[] | null | undefined, node: string, key: string, info?: RuleNode): Levels {
  if (!Array.isArray(rules)) return NO_LEVELS
  const found: { sev: Rule["severity"]; v: number; below: boolean; name: string }[] = []
  for (const r of rules) {
    if (!r.enabled || r.type !== "threshold" || !selects(r, node, key, info)) continue
    const c = parseCondition(r.raise)
    if (!c || c.bool || c.op === "==" || c.op === "!=") continue
    found.push({ sev: r.severity, v: c.value, below: c.op === "<" || c.op === "<=", name: r.name })
  }
  if (found.length === 0) return NO_LEVELS
  const below = found.every((f) => f.below)
  const use = found.filter((f) => f.below === below)
  const pick = (sev: Rule["severity"]) => {
    const vs = use.filter((f) => f.sev === sev).map((f) => f.v)
    if (!vs.length) return null
    return below ? Math.max(...vs) : Math.min(...vs)
  }
  const warn = pick("warning")
  const crit = pick("critical")
  const first = use.find((f) => f.v === (warn ?? crit))
  return { warn, crit, below, from: first?.name ?? null }
}

// fallbackLevels is the host table's mark for a percentage when no rule
// watches the item: 90 %.
export function withFallback(l: Levels, unit?: string): Levels {
  if (l.warn !== null || l.crit !== null || unit !== "%") return l
  return { warn: 90, crit: null, below: false, from: null }
}

export type Tone = "blaze" | "ochre" | undefined

// toneOf says what a value asks for: blaze past the critical level, ochre
// past the warning level, nothing otherwise. A level counts as reached at
// the level itself, as the host table marks 90 at 90.
export function toneOf(v: number | null, l: Levels): Tone {
  if (v === null) return undefined
  const past = (lvl: number | null) => lvl !== null && (l.below ? v <= lvl : v >= lvl)
  if (past(l.crit)) return "blaze"
  if (past(l.warn)) return "ochre"
  return undefined
}

// gaugeScale is the span of the dial: the owner's min and max when set,
// otherwise 0 to 100 for a percentage and 0 to a nice ceiling above the
// value and the levels for anything else.
export function gaugeScale(v: number | null, l: Levels, unit?: string, min?: number | null, max?: number | null): [number, number] {
  const lo = min ?? 0
  if (max !== null && max !== undefined && max > lo) return [lo, max]
  if (unit === "%") return [lo, Math.max(lo + 1, 100)]
  const top = Math.max(v ?? 0, l.warn ?? 0, l.crit ?? 0, lo + 1)
  const span = top - lo
  const p = 10 ** Math.floor(Math.log10(span * 1.2))
  const nice = [1, 2, 2.5, 5, 10].map((m) => m * p).find((x) => x >= span * 1.2) ?? 10 * p
  return [lo, lo + nice]
}

// fraction places a value on the dial, clamped to the ends.
export function fraction(v: number, lo: number, hi: number): number {
  if (hi <= lo) return 0
  return Math.max(0, Math.min(1, (v - lo) / (hi - lo)))
}

// The dial is a 240 degree arc opening at the bottom, as on the mockup.
export const DIAL = { r: 42, cx: 50, cy: 52, start: 210, sweep: 240 }

export function dialPoint(f: number, radius = DIAL.r): [number, number] {
  const t = ((DIAL.start - f * DIAL.sweep) * Math.PI) / 180
  return [DIAL.cx + radius * Math.cos(t), DIAL.cy - radius * Math.sin(t)]
}

export function dialArc(from: number, to: number): string {
  if (to <= from) return ""
  const [x1, y1] = dialPoint(from)
  const [x2, y2] = dialPoint(to)
  const large = (to - from) * DIAL.sweep > 180 ? 1 : 0
  return `M${x1.toFixed(2)} ${y1.toFixed(2)} A${DIAL.r} ${DIAL.r} 0 ${large} 1 ${x2.toFixed(2)} ${y2.toFixed(2)}`
}
