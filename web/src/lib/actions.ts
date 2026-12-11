import type { IssueRule, Limits } from "@/lib/issues"
import { dur } from "@/lib/rules"

export type Scope = { kind: "every" } | { kind: "node" } | { kind: "item"; key: string }
export type GroupState = "editable" | "durations" | "condition" | "informational" | "deleted"

export function groupState(r: IssueRule): GroupState {
  if (r.deleted) return "deleted"
  if (r.informational) return "informational"
  if (r.type === "availability") return "durations"
  if (!r.numeric) return "condition"
  return "editable"
}

// niceFloor / niceCeil work on the steps 1, 2, 2.5 and 5 times a power of ten.
const STEPS = [1, 2, 2.5, 5]

function stepFor(span: number): number {
  const target = span / 4
  const exp = Math.floor(Math.log10(target))
  let best = 0
  for (const e of [exp - 1, exp, exp + 1]) {
    for (const m of STEPS) {
      const v = m * Math.pow(10, e)
      if (v <= target && v > best) best = v
    }
  }
  return best || Math.pow(10, exp)
}

// meterRange: 0..100 for %, else lowest..highest of the marks and 0, widened
// by 10 % of the span away from 0 and rounded outward to a nice step.
export function meterRange(unit: string | undefined, marks: number[]): { min: number; max: number } {
  if (unit === "%") return { min: 0, max: 100 }
  const vals = marks.filter((v) => Number.isFinite(v))
  vals.push(0)
  let min = Math.min(...vals)
  let max = Math.max(...vals)
  const span = max - min
  if (span <= 0) return { min: 0, max: 1 }
  if (min < 0) min -= span * 0.1
  if (max > 0) max += span * 0.1
  const step = stepFor(max - min)
  // round to avoid float dust such as 12.500000000000002
  const clean = (v: number) => Number(v.toPrecision(12))
  return { min: min < 0 ? clean(Math.floor(min / step) * step) : 0, max: max > 0 ? clean(Math.ceil(max / step) * step) : 0 }
}

const COND = /^\s*\[VALUE\]\s*(>=|<=|==|!=|>|<)\s*(\S+)\s*$/

// limitValue: "[VALUE] > 90" -> 90; "== true" -> 1; null when not a number.
export function limitValue(cond: string | undefined): number | null {
  if (!cond) return null
  const m = COND.exec(cond)
  if (!m) return null
  if (m[2] === "true") return 1
  if (m[2] === "false") return 0
  const v = Number(m[2])
  return Number.isFinite(v) ? v : null
}

export function withLimitValue(cond: string, v: number): string {
  const m = COND.exec(cond)
  if (!m) return cond
  return `[VALUE] ${m[1]} ${v}`
}

export function wasText(edited: string | undefined, original: string | undefined): string | null {
  const a = limitValue(edited)
  const b = limitValue(original)
  if (a === null || b === null || a === b) return null
  return `(was ${b})`
}

function joinWords(a: string[]): string {
  if (a.length <= 1) return a.join("")
  return `${a.slice(0, -1).join(", ")} and ${a[a.length - 1]}`
}

const KINDS: [string, string][] = [
  ["raised", "raised"],
  ["worse", "worse"],
  ["reminder", "reminders daily"],
  ["recovered", "recovered"],
]

export function routeLine(routes: Record<string, string[]>, digest?: string): string {
  const groups: { chans: string[]; words: string[] }[] = []
  for (const [kind, word] of KINDS) {
    const chans = routes[kind] ?? []
    const g = groups.find((x) => x.chans.join("\u0000") === chans.join("\u0000"))
    if (g) g.words.push(word)
    else groups.push({ chans, words: [word] })
  }
  const parts = groups.map((g) => `${joinWords(g.words)} to ${g.chans.length ? joinWords(g.chans) : "no channel"}`)
  let line = parts.join("; ")
  if (digest) {
    const m = /^daily (\d{1,2}:\d{2})$/.exec(digest)
    line += m ? `; paging channels once a day at ${m[1]}` : `; paging channels as a digest (${digest})`
  }
  return line
}

export function scopeChoices(
  r: IssueRule,
  nodeName: string,
  itemName: string,
  itemKey: string = itemName,
): { scope: Scope; label: string; hint: string }[] {
  const base = limitValue(r.ruleLimits?.raise)
  const kept = base === null ? (r.ruleLimits?.raise ?? "") : `${base}${r.unit ?? ""}`
  const keyed = !!r.own?.key
  const out: { scope: Scope; label: string; hint: string }[] = [
    { scope: { kind: "every" }, label: "Every node", hint: `The rule matches all ${r.matched ?? 0} nodes.` },
    {
      scope: { kind: "node" },
      label: `Only ${nodeName}`,
      hint: keyed
        ? `${itemName} keeps its own limit; sets ${nodeName}'s limit for its other items.`
        : r.own
          ? `Changes ${nodeName}'s own limit.`
          : `Keeps ${kept} everywhere else. Adds a per-node limit to the rule.`,
    },
  ]
  if (keyed || (r.itemsOnNode ?? 0) > 1) {
    out.push({
      scope: { kind: "item", key: itemKey },
      label: `Only ${itemName} on ${nodeName}`,
      hint: keyed ? `Changes ${itemName}'s own limit on ${nodeName}.` : `Other items on ${nodeName} keep the node's limit.`,
    })
  }
  return out
}

export type SaveStep = { method: "PATCH" | "PUT" | "DELETE"; url: string; body?: unknown }

const FIELDS = ["raise", "raiseFor", "clear", "clearFor", "worse", "worseFor"] as const

function diff(draft: Limits, base: Limits): Limits {
  const out: Limits = {}
  for (const f of FIELDS) {
    const d = draft[f] ?? ""
    if (d !== (base[f] ?? "")) out[f] = d
  }
  return out
}

const empty = (o: object) => Object.keys(o).length === 0

// Base: what a save needs beyond the draft. ruleLimits are the rule's own
// limits; own is the override in force for this issue (rule.own), null when
// the rule's limits apply. An override replaces the stored one whole, and a
// keyed override merges over the rule, not over the node-wide one.
export type SaveBase = { ruleLimits: Limits; own: { key?: string } | null }

const overrideUrl = (ruleId: number, node: string, key?: string) =>
  `/api/rules/${ruleId}/overrides/${encodeURIComponent(node)}${key ? `?key=${encodeURIComponent(key)}` : ""}`

// needsOwnDialog: saving "Every node" while this issue has its own limit in
// force asks whether to remove it too.
export function needsOwnDialog(rule: IssueRule, scope: Scope): boolean {
  return scope.kind === "every" && rule.own != null
}

type Plan =
  | { kind: "none" }
  | { kind: "patch"; fields: Limits; remove: { key?: string } | null }
  | { kind: "remove"; key?: string }
  | { kind: "put"; key?: string; fields: Limits }

function plan(scope: Scope, draft: Limits, original: Limits, alsoRemoveOwn: boolean, base: SaveBase): Plan {
  const changed = diff(draft, original)
  if (scope.kind === "every") {
    const remove = alsoRemoveOwn && base.own ? { key: base.own.key || undefined } : null
    if (empty(changed) && !remove) return { kind: "none" }
    return { kind: "patch", fields: changed, remove }
  }
  if (empty(changed)) return { kind: "none" }
  const key = scope.kind === "item" ? scope.key : undefined
  const vsRule = diff(draft, base.ruleLimits)
  if (scope.kind === "node" && base.own && !base.own.key && empty(vsRule)) return { kind: "remove" }
  return { kind: "put", key, fields: { ...vsRule, ...changed } }
}

// saveSteps: the requests a save sends. original is what the draft started
// from (the limits in force).
export function saveSteps(
  ruleId: number,
  node: string,
  scope: Scope,
  draft: Limits,
  original: Limits,
  alsoRemoveOwn: boolean,
  base: SaveBase,
): SaveStep[] {
  const p = plan(scope, draft, original, alsoRemoveOwn, base)
  switch (p.kind) {
    case "none":
      return []
    case "patch": {
      // The removal goes first: the rule edit is checked against the limits
      // that remain, and an own limit about to be removed must not block it.
      const steps: SaveStep[] = []
      if (p.remove) steps.push({ method: "DELETE", url: overrideUrl(ruleId, node, p.remove.key) })
      if (!empty(p.fields)) steps.push({ method: "PATCH", url: `/api/rules/${ruleId}`, body: p.fields })
      return steps
    }
    case "remove":
      return [{ method: "DELETE", url: overrideUrl(ruleId, node) }]
    case "put":
      return [{ method: "PUT", url: overrideUrl(ruleId, node), body: p.key ? { key: p.key, ...p.fields } : p.fields }]
  }
}

// checkBody: the draft as /check and /test take it; describes what saveSteps sends.
export function checkBody(
  scope: Scope,
  node: string,
  draft: Limits,
  original: Limits,
  issueRef: string,
  base: SaveBase,
  alsoRemoveOwn = false,
): Record<string, unknown> {
  const p = plan(scope, draft, original, alsoRemoveOwn, base)
  const ref = (key?: string) => (key ? { node, key } : { node })
  switch (p.kind) {
    case "none":
      return scope.kind === "every" ? { rule: {}, issue: issueRef } : { issue: issueRef }
    case "patch": {
      const out: Record<string, unknown> = {}
      if (!empty(p.fields) || !p.remove) out.rule = p.fields
      if (p.remove) out.removeOverrides = [ref(p.remove.key)]
      return { ...out, issue: issueRef }
    }
    case "remove":
      return { removeOverrides: [ref()], issue: issueRef }
    case "put":
      return { override: { ...ref(p.key), ...p.fields }, issue: issueRef }
  }
}

// draftKey: a string that changes with any edit, to tell a shown check is stale.
export function draftKey(scope: Scope, draft: Limits): string {
  return JSON.stringify([scope.kind, scope.kind === "item" ? scope.key : "", ...FIELDS.map((f) => draft[f] ?? "")])
}

// parseDur reads what the owner typed ("10m", "10 minutes", "1h 30m") as the
// duration text the API takes; null when it is not one. Long unit words are
// tried before short ones so "minutes" never leaves a stray "s".
export function parseDur(text: string): string | null {
  const t = text
    .trim()
    .toLowerCase()
    .replace(/\s+/g, "")
    .replace(/milliseconds?/g, "ms")
    .replace(/minutes?|mins?/g, "m")
    .replace(/hours?|hrs?/g, "h")
    .replace(/seconds?|secs?/g, "s")
  return /^(\d+(\.\d+)?(ms|h|m|s))+$/.test(t) ? t : null
}

const OP_RE = /^\s*\[VALUE\]\s*(>=|<=|==|!=|>|<)/

// opOf: the comparison operator of a limit condition, "" when there is none.
export function opOf(cond: string | undefined): string {
  return OP_RE.exec(cond ?? "")?.[1] ?? ""
}

// limitText: "[VALUE] > 90" as "> 90 %"; other conditions as written.
export function limitText(cond: string | undefined, unit?: string): string {
  if (!cond) return "none"
  const v = limitValue(cond)
  const op = opOf(cond)
  if (v === null || !op) return cond.replace(/^\s*\[VALUE\]\s*/, "")
  return `${op} ${v}${unit ? ` ${unit}` : ""}`
}

const FIELD_WORDS: Record<(typeof FIELDS)[number], string> = {
  raise: "raise",
  raiseFor: "raise for",
  clear: "clear",
  clearFor: "clear for",
  worse: "worse",
  worseFor: "worse for",
}

// savedText: what a save did, for the line shown after it. A rule edit is
// described by the fields it changed. keeps is the label of an own limit that
// stays in force; it is named only for "Every node", where the rule edit
// leaves it alone.
export function savedText(steps: SaveStep[], draft: Limits, original: Limits, unit: string, scope: Scope, keeps: string | null): string {
  const parts: string[] = []
  for (const st of steps) {
    if (st.method === "DELETE") parts.push("own limit removed")
    else if (st.method === "PATCH") {
      const ch = diff(draft, original)
      const what = FIELDS.filter((f) => f in ch).map((f) => {
        const v = ch[f]
        const text = f.endsWith("For") ? (v ? dur(v) : "none") : limitText(v || undefined, unit)
        return `${FIELD_WORDS[f]} ${text}`
      })
      parts.push(what.length ? `rule ${what.join(", ")}` : "rule")
    } else parts.push(scope.kind === "item" ? "item limit" : "node limit")
  }
  if (keeps && scope.kind === "every") parts.push(`${keeps} keeps its own limit`)
  return `Saved: ${parts.join("; ")}`
}
