// Parsing and formatting for the setting controls.

export type DurationUnit = "s" | "m" | "h" | "d"

export const DURATION_UNITS: { unit: DurationUnit; label: string; seconds: number }[] = [
  { unit: "s", label: "seconds", seconds: 1 },
  { unit: "m", label: "minutes", seconds: 60 },
  { unit: "h", label: "hours", seconds: 3600 },
  { unit: "d", label: "days", seconds: 86400 },
]

const PART = /(\d+(?:\.\d+)?)(ms|s|m|h|d)/g

// durationSeconds is a duration text ("2h15m", "90s", "7d") in whole seconds,
// or null when it is not one this control can show (empty, sub-second, junk).
export function durationSeconds(text: string): number | null {
  const t = text.trim()
  if (t === "") return null
  if (t === "0") return 0
  let total = 0
  let used = 0
  for (const m of t.matchAll(PART)) {
    if (m[2] === "ms") return null
    total += Number(m[1]) * DURATION_UNITS.find((u) => u.unit === m[2])!.seconds
    used += m[0].length
  }
  if (used !== t.length || !Number.isInteger(total)) return null
  return total
}

// splitDuration shows a duration as a number of the largest unit that holds
// it exactly: 7200 s is 2 hours, 8100 s is 135 minutes.
export function splitDuration(seconds: number, fallback: DurationUnit = "m"): { n: number; unit: DurationUnit } {
  if (seconds === 0) return { n: 0, unit: fallback }
  for (const u of [...DURATION_UNITS].reverse()) {
    if (seconds % u.seconds === 0) return { n: seconds / u.seconds, unit: u.unit }
  }
  return { n: seconds, unit: "s" }
}

// joinDuration is the text the server takes. Go durations have no day unit,
// so days are written as hours.
export function joinDuration(n: number, unit: DurationUnit): string {
  if (unit === "d") return `${n * 24}h`
  return `${n}${unit}`
}

// unitOf is the unit a label names in brackets: "Keep notices for (days)".
export function unitOf(label: string): string | null {
  return /\(([^)]+)\)\s*$/.exec(label)?.[1] ?? null
}

// stepNumber moves a number field by delta, kept at or above min.
export function stepNumber(text: string, delta: number, min?: number, max?: number, float = false): string {
  const cur = Number(text.trim() === "" ? (min ?? 0) : text)
  if (!Number.isFinite(cur)) return text
  let next = cur + delta
  if (min !== undefined) next = Math.max(min, next)
  if (max !== undefined) next = Math.min(max, next)
  return float ? String(Math.round(next * 100) / 100) : String(Math.round(next))
}

// tokens and joinTokens move between the list text ("a, b") and its entries.
export function tokens(text: string): string[] {
  return text
    .split(",")
    .map((x) => x.trim())
    .filter(Boolean)
}

export function joinTokens(list: string[]): string {
  return list.join(", ")
}

// addTokens adds what was typed (commas split it), without duplicates.
export function addTokens(list: string[], typed: string): string[] {
  const out = [...list]
  for (const t of tokens(typed)) if (!out.includes(t)) out.push(t)
  return out
}
