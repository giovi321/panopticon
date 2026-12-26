import { SignedOut } from "@/lib/data"

export type BeatState = "up" | "down" | "unknown" | "paused" | "maint"
export type Beat = { t: string; s: BeatState; latencyMs?: number; err?: string }
export type Uptime = { ratio: number | null; counted: number }
export type CheckRow = {
  ref: string // node/id
  node: string
  nodeName: string
  id: string
  type: string
  target: string
  origin: "config" | "map"
  state: "up" | "down" | "unknown" | "paused"
  affectsNode: boolean
  // until is "" for a pause that lasts until the check is resumed.
  paused?: { until: string; note: string; setBy: string }
  last?: Beat
  beats: Beat[] // oldest first
  uptime: Record<"24h" | "30d" | "1y", Uptime>
  rule: "none" | "availability" | "item"
  ruleName?: string
}
export type CheckFilter = "all" | "down" | "up" | "paused" | "explicit" | "map"

const ORDER: Record<CheckRow["state"], number> = { down: 0, unknown: 1, up: 2, paused: 3 }

export function sortChecks(rows: CheckRow[]): CheckRow[] {
  return [...rows].sort((a, b) => ORDER[a.state] - ORDER[b.state] || a.node.localeCompare(b.node) || a.id.localeCompare(b.id))
}

export function filterChecks(rows: CheckRow[], f: CheckFilter, q: string): CheckRow[] {
  const needle = q.trim().toLowerCase()
  return rows.filter((r) => {
    if (f === "explicit" && r.origin !== "config") return false
    if (f === "map" && r.origin !== "map") return false
    if ((f === "down" || f === "up" || f === "paused") && r.state !== f) return false
    return needle === "" || [r.node, r.nodeName, r.id, r.target].some((v) => v.toLowerCase().includes(needle))
  })
}

// uptimeText cuts to two decimals and never rounds up, so one failed result
// cannot read as 100%. The small addend undoes the float error of ratio * 1e4.
export function uptimeText(u: Uptime): string {
  return u.ratio === null ? "no data" : `${Math.floor(u.ratio * 10000 + 1e-6) / 100}%`
}

export function checkRefFromHash(hash: string): string | null {
  const m = /^#\/checks\/([^/?]+)\/([^/?]+)$/.exec(hash)
  if (!m) return null
  try {
    return `${decodeURIComponent(m[1])}/${decodeURIComponent(m[2])}`
  } catch {
    return null
  }
}

export function checkHref(r: Pick<CheckRow, "node" | "id">): string {
  return `#/checks/${encodeURIComponent(r.node)}/${encodeURIComponent(r.id)}`
}

const DAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"]
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]

// dayText is "Thu 24 Dec" in the reader's time zone.
export function dayText(t: string): string {
  const d = new Date(t)
  return Number.isNaN(d.getTime()) ? t : `${DAYS[d.getDay()]} ${d.getDate()} ${MONTHS[d.getMonth()]}`
}

// beatTitle is the hover text of one bar: "Thu 24 Dec 10:02, down, 5001 ms, timeout".
export function beatTitle(b: Beat): string {
  const d = new Date(b.t)
  const hm = [d.getHours(), d.getMinutes()].map((n) => String(n).padStart(2, "0")).join(":")
  const parts = [`${dayText(b.t)} ${hm}`, b.s === "maint" ? "maintenance" : b.s]
  if (b.latencyMs !== undefined) parts.push(`${Math.round(b.latencyMs)} ms`)
  if (b.err) parts.push(b.err)
  return parts.join(", ")
}

export async function fetchChecks(f: typeof fetch, node?: string): Promise<CheckRow[]> {
  const url = node ? `/api/checks?node=${encodeURIComponent(node)}` : "/api/checks"
  const r = await f(url, { headers: { Accept: "application/json" } })
  if (r.status === 401) throw new SignedOut()
  if (!r.ok) {
    const b = (await r.json().catch(() => null)) as { error?: unknown } | null
    throw new Error(typeof b?.error === "string" && b.error !== "" ? b.error : `${url} answered ${r.status}`)
  }
  return (await r.json()) as CheckRow[]
}
