import { call } from "@/lib/ai"

// The notification gate in the browser: the types of the /api/gate routes, the
// words the screens use for them, and the order of the decisions list.

export type GateVerdict = "missed" | "ok_hold" | "noise" | "useful"

export type GateFeedback = {
  id: number
  decisionId: number
  verdict: GateVerdict
  origin: string
  actor?: string
  via?: string
  note?: string
  created: string
}

export type GateDecision = {
  id: number
  eventId: number
  issueId: number
  ruleId?: number
  channels?: string[]
  decision: "notify" | "hold" | "attach"
  reason: string
  confidence?: string
  source: string
  applied: boolean
  created: string
  // The issue's own fields are missing once the issue is gone.
  issueRef?: string
  title?: string
  node?: string
  feedback: GateFeedback[]
}

// IssueGate is the "gate" object of GET /api/issues/{ref}.
export type IssueGate = {
  decisionId: number
  decision: GateDecision["decision"]
  reason: string
  source: string
  confidence?: string
  at: string
  // applied is missing from the API today, which only sends applied decisions.
  applied?: boolean
  feedback?: string[]
}

export const DECISION_WORD: Record<GateDecision["decision"], string> = { notify: "paged", hold: "held", attach: "attached" }

// SOURCE_WORD says who decided: the AI, a rule's gate mode, or a backstop.
export const SOURCE_WORD: Record<string, string> = {
  ai: "AI",
  rule: "rule",
  "fail-open": "gate failed, sent anyway",
  cap: "daily limit reached, sent anyway",
  paused: "gate paused",
  follow: "follows the page of the issue",
  late_review: "late review",
  max_hold: "held too long",
  released: "released by you",
}

export const sourceWord = (s: string) => SOURCE_WORD[s] ?? s

export const VERDICT_WORD: Record<GateVerdict, string> = {
  missed: "Should have paged me",
  ok_hold: "Fine to hold",
  noise: "Did not need this page",
  useful: "Useful",
}

// verdictsFor are the two buttons a decision offers: a hold is judged by
// whether it should have paged, a page by whether it was needed.
export function verdictsFor(decision: GateDecision["decision"]): GateVerdict[] {
  return decision === "notify" ? ["noise", "useful"] : ["missed", "ok_hold"]
}

// orderDecisions puts the still-open holds first, each group newest first.
export function orderDecisions(list: GateDecision[], openIds: ReadonlySet<number>): GateDecision[] {
  const newest = (a: GateDecision, b: GateDecision) => b.id - a.id
  const open = list.filter((d) => openIds.has(d.id)).sort(newest)
  const rest = list.filter((d) => !openIds.has(d.id)).sort(newest)
  return [...open, ...rest]
}

// The newest owner verdict on a decision, if any.
export function ownerVerdict(d: Pick<GateDecision, "feedback">): GateVerdict | null {
  const mine = (d.feedback ?? []).filter((f) => f.origin === "owner")
  return mine.length ? mine[mine.length - 1].verdict : null
}

// canJudge says whether the decision takes a verdict: the API refuses one on a
// decision that moved no delivery, and the release of a page is the owner's own.
export function canJudge(d: { applied?: boolean; source: string }): boolean {
  return d.applied !== false && d.source !== "released"
}

// sendVerdict posts the owner's verdict on a decision.
export function sendVerdict(f: typeof fetch, id: number, verdict: GateVerdict) {
  return call<{ released?: number }>(f, "POST", `/api/gate/decisions/${id}/feedback`, { verdict })
}

// mergeOpen adds the open holds that the newest page of decisions does not hold.
export function mergeOpen(page: GateDecision[], open: GateDecision[]): GateDecision[] {
  const seen = new Set(page.map((d) => d.id))
  return [...page, ...open.filter((d) => !seen.has(d.id))]
}
