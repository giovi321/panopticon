// Maintenance windows for the Maintenance screen. Mirrors internal/maint:
// the server stays the judge of what is valid; this classifies windows,
// builds the end-time presets and reads scope selectors. Every function that
// depends on the time takes now, so tests pass a fixed clock.

import { glob } from "@/lib/rules"
import { span } from "@/lib/issues"

export type WindowState = "scheduled" | "active" | "ended"
export type WindowSource = "api" | "switch" | "agent"

export type MaintWindow = {
  id: number
  scope: string
  from: string
  until: string
  endedAt?: string
  reason: string
  createdBy: string
  source: WindowSource | string
  created: string
  state?: WindowState
}

// end is when the window stops: until, or earlier when it was ended early.
export function end(w: Pick<MaintWindow, "until" | "endedAt">): Date {
  const until = new Date(w.until)
  if (w.endedAt) {
    const e = new Date(w.endedAt)
    if (e.getTime() < until.getTime()) return e
  }
  return until
}

// classify is the window's state at now, as internal/maint stateAt: a
// window dropped before it started is ended, not scheduled.
export function classify(w: Pick<MaintWindow, "from" | "until" | "endedAt">, now: Date): WindowState {
  const from = new Date(w.from).getTime()
  const stop = end(w).getTime()
  const t = now.getTime()
  if (t < from && from < stop) return "scheduled"
  if (t >= from && t < stop) return "active"
  return "ended"
}

export type Grouped = { active: MaintWindow[]; scheduled: MaintWindow[]; ended: MaintWindow[] }

// RECENT is how far back the ended list reaches, and ENDED_MAX how many it shows.
export const RECENT_MS = 7 * 24 * 3600 * 1000
export const ENDED_MAX = 10

// group sorts windows for the screen: active ones ending soonest first,
// scheduled ones starting soonest first, ended ones latest end first and
// only those that ended within RECENT_MS, at most ENDED_MAX.
export function group(ws: MaintWindow[], now: Date): Grouped {
  const out: Grouped = { active: [], scheduled: [], ended: [] }
  for (const w of ws) out[classify(w, now)].push(w)
  out.active.sort((a, b) => end(a).getTime() - end(b).getTime() || a.id - b.id)
  out.scheduled.sort((a, b) => new Date(a.from).getTime() - new Date(b.from).getTime() || a.id - b.id)
  out.ended = out.ended
    .filter((w) => now.getTime() - end(w).getTime() <= RECENT_MS)
    .sort((a, b) => end(b).getTime() - end(a).getTime() || b.id - a.id)
    .slice(0, ENDED_MAX)
  return out
}

// endedEarly reports whether someone ended the window before its until.
export function endedEarly(w: Pick<MaintWindow, "until" | "endedAt">): boolean {
  return Boolean(w.endedAt) && new Date(w.endedAt!).getTime() < new Date(w.until).getTime()
}

// between is a trail-sign duration from a to b, never negative.
export function between(a: Date, b: Date): string {
  return span(Math.max(0, Math.round((b.getTime() - a.getTime()) / 1000)))
}

// Preset end times. Relative ones send a duration, so the server counts it
// from the window's from; tomorrow 08:00 sends an until.
export type Preset = { id: string; label: string; duration?: string; untilAt?: (now: Date) => Date }

export const PRESETS: Preset[] = [
  { id: "30m", label: "30 min", duration: "30m" },
  { id: "2h", label: "2 h", duration: "2h" },
  { id: "4h", label: "4 h", duration: "4h" },
  { id: "tomorrow", label: "Until tomorrow 08:00", untilAt: (now) => tomorrowAt(now, 8) },
]

// tomorrowAt is hour:00 local time on the day after now.
export function tomorrowAt(now: Date, hour: number): Date {
  const d = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1, hour, 0, 0, 0)
  return d
}

// presetEnd is when a preset ends for a window starting at from.
export function presetEnd(p: Preset, from: Date, now: Date): Date {
  if (p.untilAt) return p.untilAt(now)
  return new Date(from.getTime() + durationMs(p.duration ?? "0s"))
}

// durationMs reads a Go duration such as 90m, 2h or 1h30m; NaN when it does not parse.
export function durationMs(s: string): number {
  const re = /(\d+(?:\.\d+)?)(h|m|s)/g
  let total = 0
  let used = 0
  let m: RegExpExecArray | null
  while ((m = re.exec(s))) {
    total += Number(m[1]) * (m[2] === "h" ? 3600e3 : m[2] === "m" ? 60e3 : 1e3)
    used += m[0].length
  }
  return used > 0 && used === s.length ? total : NaN
}

// Values for <input type="datetime-local">: local time, minutes precision.
export function toLocalInput(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`
}

// fromLocalInput reads a datetime-local value as local time; null when empty or invalid.
export function fromLocalInput(s: string): Date | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})$/.exec(s.trim())
  if (!m) return null
  const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]), Number(m[4]), Number(m[5]), 0, 0)
  return Number.isNaN(d.getTime()) ? null : d
}

// rfc3339 is the UTC form the API takes, without milliseconds.
export function rfc3339(d: Date): string {
  return d.toISOString().replace(/\.\d{3}Z$/, "Z")
}

export type ScopeType = "all" | "node" | "kind" | "tag"
export type Scope = { type: ScopeType; value: string }

// parseScope reads "all", "node:<glob>", "kind:<kind>" or "tag:<tag>".
// Anything else comes back as all with the raw text, which the server would refuse.
export function parseScope(s: string): Scope {
  const t = s.trim()
  if (!t || t === "all") return { type: "all", value: "" }
  const i = t.indexOf(":")
  const typ = i > 0 ? t.slice(0, i) : ""
  if (typ === "node" || typ === "kind" || typ === "tag") return { type: typ, value: t.slice(i + 1) }
  return { type: "all", value: t }
}

export function scopeString(sc: Scope): string {
  return sc.type === "all" ? "all" : `${sc.type}:${sc.value.trim()}`
}

export type ScopeNode = { id: string; name?: string; kind?: string; tags?: string[] | null }

// scopeNodes lists the known nodes a scope covers now, as internal/maint
// Scope.Matches. A tag or a kind can match nodes added later too.
export function scopeNodes(sc: Scope, nodes: ScopeNode[]): ScopeNode[] {
  switch (sc.type) {
    case "all":
      return nodes
    case "node":
      return sc.value ? nodes.filter((n) => glob(sc.value, n.id)) : []
    case "kind":
      return nodes.filter((n) => n.kind === sc.value)
    case "tag":
      return nodes.filter((n) => (n.tags ?? []).includes(sc.value))
  }
}

// Field names the server puts first in a 400 message, and the form field
// each belongs to. duration is the end-time field on the form.
const FIELDS: [string, string][] = [
  ["scope", "scope"],
  ["from", "from"],
  ["until", "until"],
  ["duration", "until"],
  ["reason", "reason"],
  ["a window lasts", "until"],
  ["send until or duration", "until"],
]

// fieldOfError names the form field a server message is about, or "" when
// it is about the window as a whole (conflicts, body errors).
export function fieldOfError(msg: string): string {
  const head = msg.trimStart()
  for (const [prefix, field] of FIELDS) {
    if (head.startsWith(prefix) && /^[\s:"]|^$/.test(head.slice(prefix.length))) return field
  }
  return ""
}
