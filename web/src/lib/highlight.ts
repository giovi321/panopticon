// Highlight on the Map screen: which nodes a set of conditions lights, how
// strong every node and link is drawn, and how the conditions sit in the
// hash (#/map?hl=stacks,tag:media,any). Pure functions, no DOM.
//
// A highlight never removes a node. Matches stay at full strength, the rest
// dims to a quarter; down and stale nodes never go below half, so a fault
// cannot hide behind a filter.

import type { MapData, MapLink, MapNode } from "@/lib/map"

export type PresetId = "hosts" | "vms" | "containers" | "stacks" | "issues" | "down" | "stale" | "maint" | "unbound"

export type Preset = { id: PresetId; label: string; short: string }

// Order as in the popover: kinds first, then states.
export const PRESETS: Preset[] = [
  { id: "hosts", label: "Physical hosts", short: "Hosts" },
  { id: "vms", label: "VMs", short: "VMs" },
  { id: "containers", label: "Containers", short: "Containers" },
  { id: "stacks", label: "Compose stacks", short: "Stacks" },
  { id: "issues", label: "Open issues", short: "Open issues" },
  { id: "down", label: "Down", short: "Down" },
  { id: "stale", label: "Stale", short: "Stale" },
  { id: "maint", label: "In maintenance", short: "In maintenance" },
  { id: "unbound", label: "Unbound", short: "Unbound" },
]

const PRESET_IDS = new Set<string>(PRESETS.map((p) => p.id))

export type Highlight = {
  presets: PresetId[]
  tags: string[]
  text: string
  any: boolean
  chain: boolean
}

export const EMPTY: Highlight = { presets: [], tags: [], text: "", any: false, chain: false }

// Context a preset needs beyond the node itself: the ids under an active
// maintenance window now.
export type Ctx = { maint: ReadonlySet<string> }

// active says whether the highlight has any condition. Match any or all and
// the chain switch alone light nothing.
export function active(h: Highlight): boolean {
  return h.presets.length > 0 || h.tags.length > 0 || h.text.trim() !== ""
}

// presetMatches: containers and compose stacks are node kinds container and
// stack; both may be zero until the Docker source reports them. Unbound is a
// node that nothing binds and no source reports: it can only read unknown.
export function presetMatches(p: PresetId, n: MapNode, ctx: Ctx): boolean {
  const kind: string = n.kind
  switch (p) {
    case "hosts":
      return kind === "host"
    case "vms":
      return kind === "vm"
    case "containers":
      return kind === "container"
    case "stacks":
      return kind === "stack"
    case "issues":
      return n.issues > 0
    case "down":
      return n.state === "down"
    case "stale":
      return n.state === "stale"
    case "maint":
      return ctx.maint.has(n.id)
    case "unbound":
      return n.unbound === true
  }
}

// textMatches: case-insensitive part of the id, name, kind, address or a tag.
export function textMatches(text: string, n: MapNode): boolean {
  const t = text.trim().toLowerCase()
  if (!t) return true
  return [n.id, n.name, n.kind, n.address, ...n.tags].some((s) => (s ?? "").toLowerCase().includes(t))
}

// matches lists the ids the conditions light: each preset, each tag and the
// text is one condition; match all needs every one, match any one of them.
export function matches(h: Highlight, nodes: MapNode[], ctx: Ctx): Set<string> {
  const out = new Set<string>()
  if (!active(h)) return out
  const text = h.text.trim()
  for (const n of nodes) {
    const conds: boolean[] = [
      ...h.presets.map((p) => presetMatches(p, n, ctx)),
      ...h.tags.map((t) => n.tags.includes(t)),
      ...(text ? [textMatches(text, n)] : []),
    ]
    if (h.any ? conds.some(Boolean) : conds.every(Boolean)) out.add(n.id)
  }
  return out
}

// The link types a node runs on: the ones "also light what they run on"
// follows from a match up to its root. A container is a member of its
// stack, which runs on its host. Feeds and watches carry data, not the node
// itself.
export const CHAIN_TYPES = new Set<MapLink["type"]>(["runs_on", "powered_by", "network_via", "member_of"])

// ancestors lists every node reached from the given ids along runs on,
// powered by and network via links (from the dependant to its parent), the
// ids themselves left out. Cycles end.
export function ancestors(ids: ReadonlySet<string>, links: MapLink[]): Set<string> {
  const up = new Map<string, string[]>()
  for (const l of links) {
    if (!CHAIN_TYPES.has(l.type)) continue
    const a = up.get(l.from)
    if (a) a.push(l.to)
    else up.set(l.from, [l.to])
  }
  const seen = new Set<string>()
  const stack = [...ids]
  while (stack.length) {
    const id = stack.pop()!
    for (const p of up.get(id) ?? []) {
      if (seen.has(p) || ids.has(p)) continue
      seen.add(p)
      stack.push(p)
    }
  }
  return seen
}

export const FULL = 1
export const HALF = 0.5
export const DIM = 0.25

// strength: full for a match, half for what a match runs on, a quarter for
// the rest; down and stale nodes never below half.
export function strength(n: Pick<MapNode, "id" | "state">, lit: ReadonlySet<string>, chain: ReadonlySet<string>): number {
  const base = lit.has(n.id) ? FULL : chain.has(n.id) ? HALF : DIM
  return n.state === "down" || n.state === "stale" ? Math.max(base, HALF) : base
}

export type Shading = {
  on: boolean
  lit: Set<string>
  chain: Set<string>
  node: Map<string, number>
  link: Map<number, number>
}

// shade works out the strength of every node and link. With no condition
// every strength is full. A link is as strong as its weaker end.
export function shade(h: Highlight, data: MapData, ctx: Ctx): Shading {
  const lit = matches(h, data.nodes, ctx)
  const on = active(h)
  const chain = on && h.chain ? ancestors(lit, data.links) : new Set<string>()
  const node = new Map<string, number>()
  for (const n of data.nodes) node.set(n.id, on ? strength(n, lit, chain) : FULL)
  const link = new Map<number, number>()
  for (const l of data.links) link.set(l.id, Math.min(node.get(l.from) ?? DIM, node.get(l.to) ?? DIM))
  return { on, lit, chain, node, link }
}

// presetCounts: how many nodes each preset alone would light.
export function presetCounts(nodes: MapNode[], ctx: Ctx): Record<PresetId, number> {
  const out = {} as Record<PresetId, number>
  for (const p of PRESETS) out[p.id] = nodes.filter((n) => presetMatches(p.id, n, ctx)).length
  return out
}

// tagsOnMap: every tag on the map, once, sorted.
export function tagsOnMap(nodes: MapNode[]): string[] {
  return [...new Set(nodes.flatMap((n) => n.tags))].sort((a, b) => a.localeCompare(b))
}

// tagLabel: a plain tag reads "tag:media"; a tag that has its own prefix
// ("probe:none", "path:lan") reads as itself.
export function tagLabel(t: string): string {
  return t.includes(":") ? t : `tag:${t}`
}

// ---------------------------------------------------------------- hash

// The hl parameter is a comma separated list of tokens:
//   hosts, vms, containers, stacks, issues, down, stale, maint,
//   unbound     presets
//   tag:<tag>   a tag            q:<text>   the free text
//   any         match any (all when left out)
//   chain       also light what they run on
// Each token is percent-encoded, so a comma or an ampersand inside a tag or
// the text survives. Unknown or broken tokens are dropped, never thrown.

const MAX_TOKENS = 64
const MAX_LEN = 200

function enc(s: string): string {
  return encodeURIComponent(s).replace(/%3A/gi, ":").replace(/%2F/gi, "/")
}

function dec(s: string): string | null {
  try {
    return decodeURIComponent(s)
  } catch {
    return null
  }
}

// encodeHl writes the hl value; "" when the highlight has no condition and
// no option set.
export function encodeHl(h: Highlight): string {
  const t: string[] = []
  for (const p of PRESETS) if (h.presets.includes(p.id)) t.push(p.id)
  for (const tag of h.tags) t.push(`tag:${enc(tag)}`)
  if (h.text.trim()) t.push(`q:${enc(h.text)}`)
  if (h.any) t.push("any")
  if (h.chain) t.push("chain")
  return t.join(",")
}

// decodeHl reads an hl value back. Anything it does not understand is left
// out.
export function decodeHl(v: string | null | undefined): Highlight {
  if (!v || typeof v !== "string") return { ...EMPTY, presets: [], tags: [] }
  if (v.length > 4096) v = v.slice(0, 4096)
  const h: Highlight = { presets: [], tags: [], text: "", any: false, chain: false }
  for (const raw of v.split(",").slice(0, MAX_TOKENS)) {
    const tok = raw.trim()
    if (!tok) continue
    if (PRESET_IDS.has(tok)) {
      if (!h.presets.includes(tok as PresetId)) h.presets.push(tok as PresetId)
    } else if (tok === "any") h.any = true
    else if (tok === "chain") h.chain = true
    else if (tok.startsWith("tag:")) {
      const tag = dec(tok.slice(4))
      if (tag && tag.length <= 64 && !h.tags.includes(tag)) h.tags.push(tag)
    } else if (tok.startsWith("q:")) {
      const q = dec(tok.slice(2))
      if (q !== null) h.text = q.slice(0, MAX_LEN)
    }
  }
  return h
}

// A map hash is a path (#/map, #/map/node/<id>, #/map/link/<id>) and an
// optional query after "?", kept as raw "key=value" parts: the hl value is
// decoded token by token, so it must not be decoded as a whole first.
export function splitHash(hash: string): { path: string; parts: string[] } {
  const h = hash.startsWith("#") ? hash : `#${hash}`
  const i = h.indexOf("?")
  if (i < 0) return { path: h, parts: [] }
  return { path: h.slice(0, i), parts: h.slice(i + 1).split("&").filter(Boolean) }
}

// highlightFromHash reads the highlight of a map hash.
export function highlightFromHash(hash: string): Highlight {
  const part = splitHash(hash).parts.find((p) => p.startsWith("hl="))
  return decodeHl(part ? part.slice(3) : null)
}

// withHighlight puts the highlight into a hash, keeping its path and any
// other parameter.
export function withHighlight(hash: string, h: Highlight): string {
  const { path, parts } = splitHash(hash)
  const rest = parts.filter((p) => !p.startsWith("hl="))
  const v = encodeHl(h)
  if (v) rest.unshift(`hl=${v}`)
  return rest.length ? `${path}?${rest.join("&")}` : path
}

// withPath swaps the path of a hash and keeps its query.
export function withPath(hash: string, path: string): string {
  const i = hash.indexOf("?")
  return i < 0 ? path : path + hash.slice(i)
}

// sameHighlight compares two highlights as the hash would store them.
export function sameHighlight(a: Highlight, b: Highlight): boolean {
  return encodeHl(a) === encodeHl(b)
}
