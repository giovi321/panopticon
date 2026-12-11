// Node holds: pause paging for one map node until a time. The API takes RFC 3339.
import { call, type MapNode, type Result } from "@/lib/map"
import type { MuteWords } from "@/components/mute-until"
import { activeUntil, type Quick } from "@/lib/mute"
import { isoTime, stateOf, type Delivery, type Issue } from "@/lib/issues"

export type Hold = { node: string; until: string; note: string; setBy: string; setAt: string; source: "web" | "mcp" | "triage" }

// Calendar days in local time, so the wall clock holds across a clock change.
const days = (n: number) => (now: Date) => new Date(now.getFullYear(), now.getMonth(), now.getDate() + n, now.getHours(), now.getMinutes(), 0, 0)

export const HOLD_QUICK: Quick[] = [
  { id: "1d", label: "1 day", until: days(1) },
  { id: "3d", label: "3 days", until: days(3) },
  { id: "1w", label: "1 week", until: days(7) },
]

export const HOLD_WORDS: MuteWords = { button: "Hold this node until...", heading: "Hold this node until...", active: "Held until", end: "End hold", submit: "Hold" }

const HM = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" })
const WEEKDAY = new Intl.DateTimeFormat(undefined, { weekday: "short" })
const DM = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short" })

// trailUntil: "until 14:30" the same day, "until Fri" within the next 6 days, "until 12 Dec" later.
export function trailUntil(d: Date, now: Date): string {
  if (d.toDateString() === now.toDateString()) return `until ${HM.format(d)}`
  const startOfDay = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime()
  const diff = Math.round((startOfDay(d) - startOfDay(now)) / 86400e3)
  return diff >= 1 && diff <= 6 ? `until ${WEEKDAY.format(d)}` : `until ${DM.format(d)}`
}

// pausedUntil: the later of an active hold and, when the node has open issues, an active snooze.
export function pausedUntil(n: MapNode, now: Date): Date | null {
  const held = activeUntil(n.heldUntil, now)
  const snoozed = n.issues > 0 ? activeUntil(n.snoozedUntil, now) : null
  if (held && snoozed) return held.getTime() >= snoozed.getTime() ? held : snoozed
  return held ?? snoozed
}

// latestPerChannel: the newest delivery of each channel, newest first.
export function latestPerChannel(ds: Delivery[]): Delivery[] {
  const t = (d: Delivery) => isoTime(d.created)?.getTime() ?? 0
  const best = new Map<string, Delivery>()
  for (const d of ds) {
    const cur = best.get(d.channel)
    if (!cur || t(d) > t(cur)) best.set(d.channel, d)
  }
  return [...best.values()].sort((a, b) => t(b) - t(a))
}

// nodeIssues: the open and snoozed issues of one node. Open critical, open warning, snoozed; newest opened first.
export function nodeIssues(all: Issue[], nodeId: string): Issue[] {
  const rank = (p: Issue) => (stateOf(p) === "snoozed" ? 2 : p.severity === "critical" ? 0 : 1)
  const opened = (p: Issue) => isoTime(p.opened)?.getTime() ?? 0
  return all
    .filter((p) => p.node === nodeId && (stateOf(p) === "open" || stateOf(p) === "snoozed"))
    .sort((a, b) => rank(a) - rank(b) || opened(b) - opened(a))
}

export function setHold(node: string, until: Date, note: string): Promise<Result> {
  return call("PUT", `/api/holds/${encodeURIComponent(node)}`, { until: until.toISOString(), note })
}

export function endHold(node: string): Promise<Result> {
  return call("DELETE", `/api/holds/${encodeURIComponent(node)}`)
}
