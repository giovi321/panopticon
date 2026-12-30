// Rule model, condition parsing and selector matching for the Rules screen.
// Mirrors internal/engine (rule.go, cond.go): the server stays the judge of
// what is valid, this only reads values for the list and the preview.

export type GateMode = "ai" | "always" | "never"

export const GATE_MODES: { value: GateMode; label: string; hint: string }[] = [
  { value: "ai", label: "AI decides", hint: "The gate judges each page of this rule" },
  { value: "always", label: "Always page", hint: "Pages without asking the gate" },
  { value: "never", label: "Never page", hint: "Holds every page of this rule" },
]

export const gateModeOf = (r: Pick<Rule, "gate">): GateMode => r.gate ?? "ai"

export type RuleType = "threshold" | "availability"
export type Severity = "warning" | "critical"

// A selector takes a list of node kinds (any of them) and a list of node tags
// (all of them). Empty lists select everything. The server writes both lists;
// the single "kind" form is only for older clients.
export type RuleSelector = { node: string; key: string; kinds?: string[]; tags?: string[] }

// Node kinds offered in the selector editor before any node of that kind exists.
export const NODE_KINDS = ["host", "vm", "lxc", "container", "stack", "service", "device", "network", "site"]

// A per-node limit (C1 API): the fields it leaves out follow the rule. key
// narrows it to one item on the node. selected is false when the rule's
// selector no longer selects the node.
export type Override = {
  node: string
  key?: string
  raise?: string
  raiseFor?: string
  clear?: string
  clearFor?: string
  worse?: string
  worseFor?: string
  setBy?: string
  setAt?: string
  source?: string
  selected: boolean
}

export type Rule = {
  id: number
  name: string
  type: RuleType
  selector: RuleSelector
  raise?: string
  raiseFor: string
  clear?: string
  clearFor: string
  worse?: string
  worseFor?: string
  staleAfter?: string
  severity: Severity
  enabled: boolean
  // gate is the notification gate mode while the gate is on; missing is ai.
  gate?: GateMode
  // mutedUntil holds the rule's paging until that time (RFC 3339); null or a
  // past time means not muted. mutedBy is who set it.
  mutedUntil?: string | null
  mutedBy?: string
  overrides?: Override[]
}

// Order of attention: switched-on rules first, critical before warning, then by name.
export function compareRules(a: Rule, b: Rule): number {
  return (
    Number(b.enabled) - Number(a.enabled) ||
    Number(b.severity === "critical") - Number(a.severity === "critical") ||
    a.name.localeCompare(b.name)
  )
}

export function sortRules(rs: Rule[]): Rule[] {
  return [...rs].sort(compareRules)
}

export type RuleNode = { id: string; name: string; kind: string; tags?: string[] | null }
export type RuleItem = {
  id: string
  node: string
  key: string
  name: string
  unit?: string
  kind: "number" | "bool" | "text"
  value: string
  num?: number
}

export type Condition = { op: ">" | ">=" | "<" | "<=" | "==" | "!="; value: number; bool: boolean }

const COND = /^\[VALUE\]\s*(>=|<=|==|!=|>|<)\s*(\S+)$/

export function parseCondition(s: string | undefined): Condition | null {
  const m = COND.exec((s ?? "").trim())
  if (!m) return null
  const raw = m[2].toLowerCase()
  const bool = raw === "true" || raw === "false"
  const value = raw === "true" ? 1 : raw === "false" ? 0 : Number(raw)
  if (Number.isNaN(value)) return null
  return { op: m[1] as Condition["op"], value, bool }
}

// glob: * matches any run of characters, slashes included; ? matches one.
// An empty pattern matches everything.
const SPECIAL = new Set(".+^$(){}|[]\\".split(""))

export function glob(pattern: string, s: string): boolean {
  if (!pattern) return true
  let re = ""
  for (const c of pattern) re += c === "*" ? ".*" : c === "?" ? "." : SPECIAL.has(c) ? "\\" + c : c
  return new RegExp(`^${re}$`, "s").test(s)
}

export function matchNodes(sel: RuleSelector, nodes: RuleNode[]): RuleNode[] {
  const kinds = sel.kinds ?? []
  const tags = sel.tags ?? []
  return nodes.filter(
    (n) =>
      glob(sel.node || "*", n.id) &&
      (kinds.length === 0 || kinds.includes(n.kind)) &&
      tags.every((t) => (n.tags ?? []).includes(t)),
  )
}

// toggle adds the value to the list, or removes it when it is there.
export function toggle(list: string[], v: string): string[] {
  return list.includes(v) ? list.filter((x) => x !== v) : [...list, v]
}

// kindChoices: the kinds to offer, the known ones first in their fixed
// order, then any other kind a node or the draft already has.
export function kindChoices(nodes: RuleNode[], chosen: string[]): string[] {
  const extra = [...new Set([...nodes.map((n) => n.kind).filter(Boolean), ...chosen])].filter((k) => !NODE_KINDS.includes(k)).sort()
  return [...NODE_KINDS, ...extra]
}

// tagChoices: every tag a node carries, plus those already chosen.
export function tagChoices(nodes: RuleNode[], chosen: string[]): string[] {
  return [...new Set([...nodes.flatMap((n) => n.tags ?? []), ...chosen])].sort()
}

// matchItems: items a threshold rule would look at now.
export function matchItems(sel: RuleSelector, nodes: RuleNode[], items: RuleItem[]): RuleItem[] {
  const ids = new Set(matchNodes(sel, nodes).map((n) => n.id))
  return items.filter((it) => ids.has(it.node) && glob(sel.key, it.key))
}

const OP_WORD: Record<Condition["op"], string> = {
  ">": ">",
  ">=": "≥",
  "<": "<",
  "<=": "≤",
  "==": "=",
  "!=": "≠",
}

// level: "> 90" for "[VALUE] > 90"; the raw text when it does not parse.
export function level(cond: string | undefined): string {
  const c = parseCondition(cond)
  if (!c) return cond?.trim() || "–"
  if (c.bool) return `${c.op === "!=" ? "not " : ""}${c.value ? "true" : "false"}`
  return `${OP_WORD[c.op]} ${c.value}`
}

// Go duration "5m", "1h30m", "90s" in trail-sign units: "5 min", "1 h 30 min".
export function dur(s: string | undefined): string {
  if (!s) return "–"
  const re = /(\d+(?:\.\d+)?)(ms|h|m|s)/g
  const parts: string[] = []
  let m: RegExpExecArray | null
  while ((m = re.exec(s))) {
    parts.push(`${m[1]} ${m[2] === "m" ? "min" : m[2]}`)
  }
  return parts.length ? parts.join(" ") : s
}

const OVERRIDE_FIELDS = [
  ["raise", "raise", true],
  ["raiseFor", "raise for", false],
  ["clear", "clear", true],
  ["clearFor", "clear for", false],
  ["worse", "worse", true],
  ["worseFor", "worse for", false],
] as const

// overrideWords: the fields of an override that differ from the rule, as
// "raise > 95 (rule > 90), clear for 15m (rule 10m)".
export function overrideWords(o: Override, r: Rule): string {
  const parts: string[] = []
  for (const [f, label, cond] of OVERRIDE_FIELDS) {
    const v = o[f]
    if (!v || v === r[f]) continue
    const show = (x: string | undefined) => (!x ? "none" : cond ? level(x) : x)
    parts.push(`${label} ${show(v)} (rule ${show(r[f])})`)
  }
  return parts.length ? parts.join(", ") : "as the rule"
}

// overrideCount: how many distinct nodes have their own limits, or null.
export function overrideCount(r: Pick<Rule, "overrides">): string | null {
  const n = new Set((r.overrides ?? []).map((o) => o.node)).size
  if (n === 0) return null
  return n === 1 ? "1 node with its own limits" : `${n} nodes with their own limits`
}

// selectorWords: what a rule watches, in pieces so the screen can set the
// globs (things you copy) in Mono and the words in the text face.
export function selectorWords(r: Pick<Rule, "type" | "selector">): { what: string; node: string | null; kinds: string[]; tags: string[] } {
  const node = r.selector.node && r.selector.node !== "*" ? r.selector.node : null
  const what = r.type === "availability" ? "" : r.selector.key || "any item"
  return { what, node, kinds: r.selector.kinds ?? [], tags: r.selector.tags ?? [] }
}

// Field names the server puts first in a 400 message.
const FIELDS = [
  "selector.node",
  "selector.key",
  "selector.kinds",
  "selector.tags",
  "name",
  "type",
  "severity",
  "raiseFor",
  "clearFor",
  "worseFor",
  "staleAfter",
  "raise",
  "clear",
  "worse",
]

// fieldOfError names the form field a server message is about, or "" when it
// is about the rule as a whole ("body: ...", conflicts).
export function fieldOfError(msg: string): string {
  const head = msg.trimStart()
  for (const f of FIELDS) {
    if (head.startsWith(f) && /^[\s:"]|^$/.test(head.slice(f.length))) return f
  }
  return ""
}

// newRuleKeyFromHash is the item key of "#/rules?new=1&key=<key>", the address
// that opens the editor of a new rule; "" without a key, null for any other
// address.
export function newRuleKeyFromHash(hash: string): string | null {
  const [path, query] = hash.split("?")
  if (path !== "#/rules") return null
  const q = new URLSearchParams(query ?? "")
  return q.get("new") === "1" ? (q.get("key") ?? "") : null
}
