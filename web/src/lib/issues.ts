import { useCallback, useState } from "react"
import type { TriageState } from "@/components/thinking-orb"
import type { Tower } from "@/lib/stacklight"
import { activeUntil } from "@/lib/mute"
import type { IssueGate } from "@/lib/gate"

export type IssueEvent = { at: string; who: string; text: string; kind?: string }

export type Issue = {
  id: number
  title: string
  severity: "critical" | "warning"
  root: string
  children: string[] | null
  opened: string
  snoozedUntil?: string
  state?: "open" | "snoozed" | "ignored" | "resolved"
  node?: string
  itemKey?: string
  ruleId?: string | number
  resolved?: string
  triage: TriageState
  // ref is "#256" for an issue with a vault note, else local ("L27").
  ref: string
  // local is "L<id>", the same for the life of the issue.
  local?: string
  // number is the vault note number; 0 or absent without a note.
  number?: number
  // note is the note's file name; noteLink opens it (empty without a
  // vault.note_link template).
  note?: string
  noteLink?: string
  // noteFields are read from the note: shown, never edited here.
  noteFields?: { status?: string; priority?: string; nextAction?: string }
  events: IssueEvent[]
  acknowledgedAt?: string
  // informational: the issue's rule is informational (an image update).
  // It is listed apart and not counted as open.
  informational?: boolean
  // light is the issue's stack light, computed by the server.
  light?: Tower
  // heldUntil: the issue's node is on hold until then; paging is paused.
  heldUntil?: string
  // rule and nodeFacts: only on GET /api/issues/{ref}, for the Actions section.
  // rule is {id, deleted: true} when the rule is gone.
  rule?: IssueRule
  nodeFacts?: IssueNode
  // gate is the gate's last decision on the issue, once it decided one.
  gate?: IssueGate
}

// Limits: the limits of a rule as the Actions section shows them.
export type Limits = {
  raise?: string
  raiseFor?: string
  clear?: string
  clearFor?: string
  worse?: string
  worseFor?: string
}

// Override: a node's (or one item's) own limits on a rule.
export type Override = Limits & {
  node: string
  key?: string
  setBy?: string
  setAt?: string
  source?: string
  selected?: boolean
}

export type IssueRule = {
  id: number
  name?: string
  type?: string
  deleted?: boolean
  informational?: boolean
  inForce?: Limits
  ruleLimits?: Limits
  own?: Override | null
  nodeOverride?: boolean
  numeric?: boolean
  value?: number | null
  unit?: string
  matched?: number
  itemsOnNode?: number
  routes?: Record<string, string[]>
  digest?: string
  mutedUntil?: string | null
}

// IssueNode: what a hold on the issue's node would touch (JSON key nodeFacts).
export type IssueNode = { openIssues: number; heldUntil: string | null; others: string[] }

export type CheckItem = {
  node: string
  nodeName: string
  key?: string
  value: number | null
  unit?: string
  state?: string
  issue: { ref: string; state: string } | null
  own: boolean
  verdict: string
  text: string
}

export type CheckResult = {
  items: CheckItem[]
  matched: number
  above: number
  opens: string[]
  closes: string[]
  summary: string
}

export type Delivery = {
  id: number
  eventId: number
  channel: string
  kind: string
  status: "pending" | "sent" | "failed" | "gated" | "held" | "superseded" | "capped" | "covered" | "flooded"
  attempts: { at: string; ok: boolean; error?: string }[] | null
  created: string
  nextAt?: string
  done?: string
  lastError?: string
  // Set on a gated or held row: the decision, its reason and who made it.
  gateDecisionId?: number
  gateReason?: string
  gateSource?: string
  gateUntil?: string
}

// Durations in trail-sign style: "now", "12 min", "2 h 15 min", "3 d".
export function span(secs: number) {
  if (secs < 60) return "now"
  const mins = Math.round(secs / 60)
  if (mins < 60) return `${mins} min`
  const hours = Math.floor(mins / 60)
  if (hours < 48) return mins % 60 && hours < 10 ? `${hours} h ${mins % 60} min` : `${hours} h`
  return `${Math.round(hours / 24)} d`
}

export function ago(iso?: string) {
  if (!iso) return "never"
  return span(Math.round((Date.now() - new Date(iso).getTime()) / 1000))
}

// isoTime parses an RFC3339 string; anything else (older demo data sends
// "21:04") is shown as it is.
export function isoTime(s?: string): Date | null {
  if (!s || !s.includes("T")) return null
  const d = new Date(s)
  return Number.isNaN(d.getTime()) ? null : d
}

const HM = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" })
const DHM = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })

// clock shows local time: "21:04" today, "6 Dec, 21:04" on other days.
export function clock(s?: string) {
  const d = isoTime(s)
  if (!d) return s ?? ""
  return d.toDateString() === new Date().toDateString() ? HM.format(d) : DHM.format(d)
}

export const isInformational = (p: Issue) => p.informational === true

// splitInformational separates the issues that count (regular) from the
// informational ones (updates), keeping the order.
export function splitInformational(list: Issue[]): { regular: Issue[]; updates: Issue[] } {
  const regular: Issue[] = []
  const updates: Issue[] = []
  for (const p of list) (isInformational(p) ? updates : regular).push(p)
  return { regular, updates }
}

// The Issues screen keeps its filter in the hash: "#/issues?show=updates".
export type IssuesFilter = { updates: boolean }

export function filterFromHash(hash: string): IssuesFilter {
  const q = hash.split("?")[1] ?? ""
  return { updates: new URLSearchParams(q).get("show") === "updates" }
}

export function hashForFilter(f: IssuesFilter): string {
  return f.updates ? "#/issues?show=updates" : "#/issues"
}

export function isSnoozed(p: Issue) {
  return p.state === "snoozed" || (!p.state && Boolean(p.snoozedUntil))
}

// stateOf is the issue's state; demo data leaves it out.
export function stateOf(p: Issue): NonNullable<Issue["state"]> {
  return p.state ?? (p.snoozedUntil ? "snoozed" : "open")
}

// isHeld: an open issue whose node hold has not ended.
export function isHeld(p: Issue): boolean {
  return stateOf(p) === "open" && activeUntil(p.heldUntil, new Date()) !== null
}

// stampText is the words on the stamp of a snoozed, ignored or resolved issue.
export function stampText(p: Issue) {
  switch (stateOf(p)) {
    case "ignored":
      return "ignored"
    case "resolved":
      return "resolved"
    case "snoozed":
      return p.snoozedUntil ? `snoozed until ${clock(p.snoozedUntil)}` : "snoozed"
    default:
      return isHeld(p) ? `held until ${clock(p.heldUntil)}` : ""
  }
}

// Order of attention: open critical, open warning, then held and snoozed
// (critical first), then the rest (ignored, resolved) by recency.
export function rank(p: Issue) {
  const s = stateOf(p)
  if (s === "open") return isHeld(p) ? 2 : p.severity === "critical" ? 0 : 1
  return s === "snoozed" ? 2 : 3
}

export function recency(p: Issue) {
  return (isoTime(p.resolved) ?? isoTime(p.opened))?.getTime() ?? 0
}

export function sortIssues(list: Issue[]) {
  const sev = (p: Issue) => (p.severity === "critical" ? 0 : 1)
  return [...list].sort(
    (a, b) =>
      rank(a) - rank(b) ||
      (rank(a) === 3 ? recency(b) - recency(a) : (rank(a) === 2 ? sev(a) - sev(b) : 0) || (isoTime(b.opened)?.getTime() ?? 0) - (isoTime(a.opened)?.getTime() ?? 0)),
  )
}

// How long an issue was or is open: opened to resolved, or to now.
export function openFor(p: Issue) {
  const from = isoTime(p.opened)
  if (!from) return ""
  const to = isoTime(p.resolved) ?? new Date()
  const secs = Math.round((to.getTime() - from.getTime()) / 1000)
  return secs < 60 && p.resolved ? "under 1 min" : span(secs)
}

export type Decision = { kind: "snooze"; until: string } | { kind: "unsnooze" } | { kind: "ignore" }

// useDecide posts a decision and tells the screen to refetch. A 400 shows the
// server's own message, which names what is wrong.
export function useDecide(ref: string, onDone: () => void) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  ref = refPath(ref)
  const decide = useCallback(
    async (d: Decision): Promise<boolean> => {
      setBusy(true)
      setError(null)
      let ok = false
      try {
        const r = await fetch(`/api/issues/${ref}/decisions`, {
          method: "POST",
          headers: { "Content-Type": "application/json", Accept: "application/json" },
          body: JSON.stringify(d),
        })
        ok = r.ok
        if (r.status === 401) setError("Your session has ended. Sign in again, then repeat the decision.")
        else if (r.status === 409) setError("This issue is already resolved, so it takes no more decisions.")
        else if (r.status === 404) setError("This issue no longer exists.")
        else if (!r.ok) {
          const msg = await r
            .json()
            .then((b: { error?: string }) => b.error)
            .catch(() => undefined)
          setError(msg ? `The decision was not saved: ${msg}.` : `The decision was not saved: the server answered ${r.status}. Try again.`)
        }
      } catch {
        setError("The decision was not saved: Panopticon did not answer. Check the connection and try again.")
      } finally {
        setBusy(false)
        onDone()
      }
      return ok
    },
    [ref, onDone],
  )
  return { decide, busy, error }
}

// useAskAgent posts "Ask the agent" with an optional question. It resolves
// true when the request was accepted; the issue's triage state then moves
// to thinking over the event stream.
export function useAskAgent(ref: string, onDone: () => void) {
  const [busy, setBusy] = useState(false)
  const [sent, setSent] = useState(false)
  const [error, setError] = useState<string | null>(null)
  ref = refPath(ref)
  const ask = useCallback(
    async (question: string) => {
      setBusy(true)
      setError(null)
      setSent(false)
      let ok = false
      try {
        const r = await fetch(`/api/issues/${ref}/triage`, {
          method: "POST",
          headers: { "Content-Type": "application/json", Accept: "application/json" },
          body: JSON.stringify(question.trim() ? { question: question.trim() } : {}),
        })
        const msg = r.ok
          ? undefined
          : await r
              .json()
              .then((b: { error?: string }) => b.error)
              .catch(() => undefined)
        if (r.ok) ok = true
        else if (r.status === 401) setError("Your session has ended. Sign in again, then ask again.")
        else if (r.status === 404) setError("This issue no longer exists.")
        else if (r.status === 429) setError(msg ? `Not sent: ${msg}.` : "Not sent: the agent was asked about this issue a moment ago.")
        else if (r.status === 503) setError("Not sent: no triage target is set up in Panopticon's config.")
        else setError(msg ? `Not sent: ${msg}.` : `Not sent: the server answered ${r.status}. Try again.`)
      } catch {
        setError("Not sent: Panopticon did not answer. Check the connection and try again.")
      } finally {
        setBusy(false)
        setSent(ok)
        onDone()
      }
      return ok
    },
    [ref, onDone],
  )
  return { ask, busy, error, sent }
}

// issueRefFromHash is the ref in "#/issues/L27", or null for the list and
// for any other address.
export function issueRefFromHash(hash: string): string | null {
  const m = /^#\/issues\/(L?\d+)\/?$/i.exec(hash)
  return m ? m[1] : null
}

// issueHref is the address of an issue page: "L27" gives "#/issues/L27" and
// "#256" gives "#/issues/256".
export function issueHref(ref: string): string {
  return `#/issues/${ref.replace(/^#/, "")}`
}

// refPath is a reference as the API takes it in a path: "#256" gives "256"
// ("#" would start the URL fragment), "L27" stays.
export function refPath(ref: string): string {
  return ref.replace(/^#/, "")
}

// canonicalHash is the address an issue page should move to: the number's
// address "#/issues/256" when the page was opened by the local reference
// ("L27") and the issue has a number, else null.
export function canonicalHash(requested: string, issue: Pick<Issue, "ref" | "local">): string | null {
  if (!issue.ref.startsWith("#")) return null
  const want = issueHref(issue.ref)
  return want === `#/issues/${requested.replace(/^#/, "")}` ? null : want
}

// localRef is the reference of exactly this row: its local id, which API calls
// and links use so that an earlier row of a number is not mistaken for the newest.
export function localRef(p: Pick<Issue, "id" | "local">): string {
  return p.local ?? `L${p.id}`
}

// earlier lists the other rows of the issue's number, newest first.
export function earlier(rows: Issue[], current: Issue): Issue[] {
  return rows.filter((r) => r.id !== current.id).sort((a, b) => b.id - a.id)
}
