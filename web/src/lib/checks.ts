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
  expectFailure?: boolean // healthy only while the target does not answer
  // until is "" for a pause that lasts until the check is resumed.
  paused?: { until: string; note: string; setBy: string }
  since?: string // when the check entered its state; missing when the server does not know
  last?: Beat
  beats: Beat[] // oldest first
  uptime: Record<"24h" | "30d" | "1y", Uptime>
  rule: "none" | "availability" | "item"
  ruleName?: string
}
export type Range = "24h" | "7d" | "30d" | "1y"
export const RANGES: Range[] = ["24h", "7d", "30d", "1y"]
// Bucket is one slice of a range; the times are null without results.
export type Bucket = { at: string; minMs: number | null; avgMs: number | null; maxMs: number | null; uptime: Uptime }
export type CheckChange = { t: string; state: "unknown" | "up" | "down" | "paused" | "resumed"; err?: string }
export type CheckDetail = CheckRow & { range: Range; buckets: Bucket[]; changes: CheckChange[] }
export type CheckFilter = "all" | "down" | "up" | "paused" | "explicit" | "map"

const ORDER: Record<CheckRow["state"], number> = { down: 0, unknown: 1, up: 2, paused: 3 }

export function compareChecks(a: CheckRow, b: CheckRow): number {
  return ORDER[a.state] - ORDER[b.state] || a.node.localeCompare(b.node) || a.id.localeCompare(b.id)
}

export function sortChecks(rows: CheckRow[]): CheckRow[] {
  return [...rows].sort(compareChecks)
}

// node, when set, keeps the checks of exactly that node id.
export function filterChecks(rows: CheckRow[], f: CheckFilter, q: string, node?: string | null): CheckRow[] {
  const needle = q.trim().toLowerCase()
  return rows.filter((r) => {
    if (node && r.node !== node) return false
    if (f === "explicit" && r.origin !== "config") return false
    if (f === "map" && r.origin !== "map") return false
    if ((f === "down" || f === "up" || f === "paused") && r.state !== f) return false
    return needle === "" || [r.node, r.nodeName, r.id, r.target].some((v) => v.toLowerCase().includes(needle))
  })
}

// uptimeText cuts to two decimals and never rounds up, so one failed result
// cannot read as 100%. The small addend undoes the float error of ratio * 1e4.
export function uptimeText(u: Uptime | undefined): string {
  return u === undefined || u.ratio === null ? "no data" : `${Math.floor(u.ratio * 10000 + 1e-6) / 100}%`
}

// A detail hash can carry the list's filter query, which is not part of the ref.
export function checkRefFromHash(hash: string): string | null {
  const m = /^#\/checks\/([^/?]+)\/([^/?]+)(?:\?.*)?$/.exec(hash)
  if (!m) return null
  try {
    return `${decodeURIComponent(m[1])}/${decodeURIComponent(m[2])}`
  } catch {
    return null
  }
}

export function checkHref(r: Pick<CheckRow, "node" | "id">, query = ""): string {
  return `#/checks/${encodeURIComponent(r.node)}/${encodeURIComponent(r.id)}${query && `?${query}`}`
}

const DAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"]
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]

// dayText is "Thu 24 Dec" in the reader's time zone.
export function dayText(t: string): string {
  const d = new Date(t)
  return Number.isNaN(d.getTime()) ? t : `${DAYS[d.getDay()]} ${d.getDate()} ${MONTHS[d.getMonth()]}`
}

// timeText is "Thu 24 Dec 10:02" in the reader's time zone.
export function timeText(t: string): string {
  const d = new Date(t)
  if (Number.isNaN(d.getTime())) return t
  return `${dayText(t)} ${[d.getHours(), d.getMinutes()].map((n) => String(n).padStart(2, "0")).join(":")}`
}

// beatTitle is the hover text of one bar: "Thu 24 Dec 10:02, down, 5001 ms, timeout".
export function beatTitle(b: Beat): string {
  const parts = [timeText(b.t), b.s === "maint" ? "maintenance" : b.s]
  if (b.latencyMs !== undefined) parts.push(`${Math.round(b.latencyMs)} ms`)
  if (b.err) parts.push(b.err)
  return parts.join(", ")
}

// request throws SignedOut on 401 and the server's message on any other error.
async function request(f: typeof fetch, url: string, method = "GET", body?: unknown): Promise<Response> {
  const headers: Record<string, string> = { Accept: "application/json" }
  if (body !== undefined) headers["Content-Type"] = "application/json"
  const r = await f(url, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) })
  if (r.status === 401) throw new SignedOut()
  if (!r.ok) {
    const b = (await r.json().catch(() => null)) as { error?: unknown } | null
    throw new Error(typeof b?.error === "string" && b.error !== "" ? b.error : `${url} answered ${r.status}`)
  }
  return r
}

// checkPath is the API path of the check "node/id".
function checkPath(ref: string): string {
  const cut = ref.lastIndexOf("/")
  return `/api/checks/${encodeURIComponent(ref.slice(0, cut))}/${encodeURIComponent(ref.slice(cut + 1))}`
}

export async function fetchChecks(f: typeof fetch, node?: string): Promise<CheckRow[]> {
  const r = await request(f, node ? `/api/checks?node=${encodeURIComponent(node)}` : "/api/checks")
  return (await r.json()) as CheckRow[]
}

export async function fetchCheck(f: typeof fetch, ref: string, range: Range): Promise<CheckDetail> {
  const r = await request(f, `${checkPath(ref)}?range=${range}`)
  return (await r.json()) as CheckDetail
}

// fetchChanges reads the page of state changes before the time before.
export async function fetchChanges(f: typeof fetch, ref: string, before: string): Promise<CheckChange[]> {
  const r = await request(f, `${checkPath(ref)}/changes?before=${encodeURIComponent(before)}`)
  return (await r.json()) as CheckChange[]
}

export type TestOutcome = {
  ok: boolean
  err?: string
  latencyMs: number
  certDays?: number
  detail?: { status?: number; body?: string; subject?: string; issuer?: string; notAfter?: string; answers?: string[]; jsonValue?: string }
  // raw is the run itself, only for a check with expect_failure; ok and err
  // are then the verdict.
  raw?: { ok: boolean; err?: string; class: "no_answer" | "answered" | "cannot_tell" }
}

// testCheck runs a draft, a probes.checks row, once. A check that ran and
// failed is an outcome with ok false; a test that did not run throws.
export async function testCheck(f: typeof fetch, draft: Record<string, unknown>): Promise<TestOutcome> {
  const r = await request(f, "/api/checks/test", "POST", draft)
  return (await r.json()) as TestOutcome
}

// until is an RFC 3339 time, or "" for until resumed.
export async function pauseCheck(f: typeof fetch, ref: string, pause: { until: string; note: string }): Promise<void> {
  await request(f, `${checkPath(ref)}/pause`, "POST", pause)
}

export async function resumeCheck(f: typeof fetch, ref: string): Promise<void> {
  await request(f, `${checkPath(ref)}/pause`, "DELETE")
}
