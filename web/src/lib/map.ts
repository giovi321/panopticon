// Types and helpers for the Map screen, after docs/API.md "Map API".

// off: a guest switched off on purpose (stopped, not started on boot); it is
// not a fault and has no stack light lamp.
export type NodeState = "up" | "down" | "stale" | "unknown" | "off"
export type Kind = "site" | "host" | "vm" | "lxc" | "container" | "stack" | "service" | "device" | "network"
export type LinkType = "runs_on" | "powered_by" | "network_via" | "feeds" | "watches" | "member_of"

export const KINDS: Kind[] = ["site", "host", "vm", "lxc", "container", "stack", "service", "device", "network"]
export const LINK_TYPES: LinkType[] = ["runs_on", "powered_by", "network_via", "feeds", "watches", "member_of"]

export type MapNode = {
  id: string
  name: string
  kind: Kind | ""
  origin: "reported" | "manual"
  source: string
  doc: string
  tags: string[]
  address: string
  x: number | null
  y: number | null
  state: NodeState
  lastSeen?: string
  issues: number
  // heldUntil: paging for the node is on hold until then. snoozedUntil: the
  // latest end of the node's snoozed issues. Both are left out when not set.
  heldUntil?: string
  snoozedUntil?: string
  foldedInto: number | null
  // Map node bindings: how many source entities the node is bound to, how
  // many of those no longer exist, and whether it has no binding and no
  // source of its own (it can only read unknown).
  bindings?: number
  bindingsMissing?: number
  unbound?: boolean
  // detail: the short state phrase of a container or stack ("restarting",
  // "exited (137)", "3 of 4 running").
  detail?: string
  goneSince?: string
}

export type MapLink = {
  id: number
  from: string
  to: string
  type: LinkType
  failurePasses: boolean
  note: string
  origin: "manual" | "import" | "agent" | "docker"
}

export type MapData = { nodes: MapNode[]; links: MapLink[] }

// Whether a failure of the parent folds the dependant's issues, when the
// link does not say otherwise (the API applies the same defaults).
export function defaultPasses(t: LinkType): boolean {
  return t === "runs_on" || t === "powered_by" || t === "network_via" || t === "member_of"
}

// The words a link type reads as, from the dependant's side ("A runs on B").
export const LINK_VERB: Record<LinkType, string> = {
  runs_on: "runs on",
  powered_by: "is powered by",
  network_via: "reaches the network via",
  feeds: "is fed by",
  watches: "is watched by",
  member_of: "is a member of",
}

export const LINK_LABEL: Record<LinkType, string> = {
  runs_on: "Runs on",
  powered_by: "Powered by",
  network_via: "Network via",
  feeds: "Fed by",
  watches: "Watched by",
  member_of: "Member of",
}

// Line pattern per link type; the weight says whether failure passes.
export const LINK_DASH: Record<LinkType, string | undefined> = {
  runs_on: undefined,
  powered_by: "10 3 2 3",
  network_via: "2 3",
  feeds: "7 4",
  watches: "1 6",
  member_of: "3 3",
}

export const STATE_WORD: Record<NodeState, string> = { up: "up", down: "down", stale: "stale", unknown: "unknown", off: "off" }

// Order of attention, as on the Status screen.
export const RANK: Record<NodeState, number> = { down: 0, stale: 1, unknown: 2, off: 3, up: 4 }

export const NODE_W = 200
export const NODE_H = 56

type Pos = { x: number; y: number }

// layout places every node with elkjs (layered, top to bottom). A link from A
// to B means A depends on B, so the layout is fed B -> A: parents end up above
// their dependants. Nodes with a stored position keep it.
export type LayoutInput = { nodes: { id: string; w: number; h: number }[]; links: { id: string; from: string; to: string }[] }

// Each node comes with its size: a sign, or the frame of an unfolded stack.
export async function layout(input: LayoutInput): Promise<Record<string, Pos>> {
  const { default: ELK } = await import("elkjs/lib/elk.bundled.js")
  const elk = new ELK()
  const ids = new Set(input.nodes.map((n) => n.id))
  const graph = {
    id: "root",
    layoutOptions: {
      "elk.algorithm": "layered",
      "elk.direction": "DOWN",
      "elk.layered.spacing.nodeNodeBetweenLayers": "72",
      "elk.spacing.nodeNode": "28",
      "elk.spacing.componentComponent": "48",
      "elk.layered.nodePlacement.strategy": "NETWORK_SIMPLEX",
      "elk.layered.considerModelOrder.strategy": "NODES_AND_EDGES",
      "elk.separateConnectedComponents": "true",
    },
    children: input.nodes.map((n) => ({ id: n.id, width: n.w, height: n.h })),
    edges: input.links
      .filter((l) => ids.has(l.from) && ids.has(l.to))
      .map((l) => ({ id: l.id, sources: [l.to], targets: [l.from] })),
  }
  const out = await elk.layout(graph)
  const pos: Record<string, Pos> = {}
  for (const c of out.children ?? []) pos[c.id] = { x: c.x ?? 0, y: c.y ?? 0 }
  return pos
}

// topology is the part of the map that decides the automatic layout.
export function topology(input: LayoutInput): string {
  return (
    input.nodes.map((n) => `${n.id}:${n.w}x${n.h}`).join(",") +
    "|" +
    input.links.map((l) => `${l.from}>${l.to}`).join(",")
  )
}

const NODE_FIELDS = ["id", "name", "kind", "doc", "tags", "address", "x", "y"]
const LINK_FIELDS = ["from", "to", "type", "failurePasses", "note"]

// fieldOfMapError names the form field a server message is about: "kind
// \"router\": ...", "tags[2]: ...", "to: no node ...". "" when it is about the
// request as a whole.
export function fieldOfMapError(msg: string, link: boolean): string {
  const m = /^([a-zA-Z]+)/.exec(msg.trimStart())
  if (!m) return ""
  const f = m[1]
  if (f === "x" || f === "y") return "position"
  return (link ? LINK_FIELDS : NODE_FIELDS).includes(f) ? f : ""
}

// tagsOf reads the tags field: comma separated, blanks dropped.
export function tagsOf(s: string): string[] {
  return s
    .split(",")
    .map((t) => t.trim())
    .filter(Boolean)
}

export type Result = { ok: boolean; status: number; body: unknown }

export async function call(method: string, url: string, body?: unknown): Promise<Result> {
  try {
    const r = await fetch(url, {
      method,
      headers:
        body === undefined ? { Accept: "application/json" } : { Accept: "application/json", "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    const text = await r.text()
    let parsed: unknown = text
    try {
      parsed = text ? JSON.parse(text) : null
    } catch {
      /* plain text body */
    }
    return { ok: r.ok, status: r.status, body: parsed }
  } catch {
    return { ok: false, status: 0, body: "Panopticon did not answer. Check the connection and try again" }
  }
}

export function errorText(res: Result): string {
  const b = res.body
  if (b && typeof b === "object" && "error" in b && typeof (b as { error: unknown }).error === "string")
    return (b as { error: string }).error.replace(/^invalid[:\n]\s*/, "")
  if (res.status === 401) return "Your session has ended. Sign in again"
  return typeof b === "string" && b ? b.trim() : `The server answered ${res.status}`
}
