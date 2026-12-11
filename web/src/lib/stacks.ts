// Compose stacks on the Map screen: which containers belong to which stack,
// and the view the graph draws. A folded stack is one sign holding its
// containers; an unfolded stack is a frame with its containers inside.
// member_of is drawn as containment, never as a line. Pure functions.

import { NODE_H, NODE_W, type MapData, type MapLink, type MapNode, type NodeState } from "@/lib/map"

// The size of a container sign inside a frame, and the frame's padding,
// header and gap between signs.
export const CONT_W = 184
export const CONT_H = 44
export const FRAME_PAD = 12
export const FRAME_HEAD = 34
export const FRAME_GAP = 10
const FRAME_COLS = 3

// The state a sign shows. "warning" is a container restarting or
// unhealthy, or a stack with such a member; the node state itself stays.
export type ShownState = NodeState | "warning"

export type ViewNode = {
  node: MapNode
  // shown is the state the sign shows.
  shown: ShownState
  // detail is the second line of the sign.
  detail: string
  issues: number
  w: number
  h: number
  // frame: an unfolded stack, drawn as a frame around its members.
  frame?: boolean
  // folded: a stack drawn as one sign; members are its containers.
  members?: MapNode[]
  // parent: the frame a container sits in, with its place inside.
  parent?: string
  rel?: { x: number; y: number }
}

export type View = { nodes: ViewNode[]; links: MapLink[]; hidden: Map<string, string> }

// stackOf maps each container id to the stack it is a member of: a
// member_of link from a node to a node of kind stack.
export function stackOf(data: MapData): Map<string, string> {
  const kind = new Map(data.nodes.map((n) => [n.id, n.kind as string]))
  const out = new Map<string, string>()
  for (const l of data.links) if (l.type === "member_of" && kind.get(l.to) === "stack" && !out.has(l.from)) out.set(l.from, l.to)
  return out
}

const TROUBLE = /^(restarting|unhealthy)/

// shownOf: down and stale as the node says; a container restarting or
// unhealthy reads warning; a stack that is up with a member in trouble
// reads warning.
export function shownOf(n: MapNode): ShownState {
  if (n.state !== "up") return n.state
  return TROUBLE.test(n.detail ?? "") ? "warning" : "up"
}

const SHOWN_RANK: Record<ShownState, number> = { down: 0, stale: 1, warning: 2, unknown: 3, off: 3, up: 4 }

// worst of a stack and its members, for a folded sign. Members that are
// unknown (stopped one-shot jobs, gone) do not grey out a running stack.
export function worst(stack: MapNode, members: MapNode[]): ShownState {
  let w = shownOf(stack)
  for (const m of members) {
    const s = shownOf(m)
    if (s === "unknown" || s === "off") continue
    if (SHOWN_RANK[s] < SHOWN_RANK[w]) w = s
  }
  return w
}

function plural(n: number, one: string, many: string) {
  return `${n} ${n === 1 ? one : many}`
}

// foldedDetail: "4 containers" and the trouble: "1 restarting". The stack
// glyph on the post says it is a compose stack.
export function foldedDetail(members: MapNode[]): string {
  const base = plural(members.length, "container", "containers")
  const count = (re: RegExp) => members.filter((m) => re.test(m.detail ?? "")).length
  const down = members.filter((m) => m.state === "down").length
  const parts = [base]
  if (down) parts.push(`${down} down`)
  const r = count(/^restarting/)
  if (r) parts.push(`${r} restarting`)
  const u = count(/^unhealthy/)
  if (u) parts.push(`${u} unhealthy`)
  return parts.join(", ")
}

export function frameSize(members: number): { w: number; h: number } {
  const cols = Math.max(1, Math.min(FRAME_COLS, members))
  const rows = Math.max(1, Math.ceil(members / cols))
  return {
    w: FRAME_PAD * 2 + cols * CONT_W + (cols - 1) * FRAME_GAP,
    h: FRAME_HEAD + rows * CONT_H + (rows - 1) * FRAME_GAP + FRAME_PAD,
  }
}

function byAttention(a: MapNode, b: MapNode) {
  const r = SHOWN_RANK[shownOf(a)] - SHOWN_RANK[shownOf(b)]
  return r !== 0 ? r : a.name.localeCompare(b.name)
}

// buildView folds every stack not in open into one sign and draws every
// stack in open as a frame with its containers inside. Links of a folded
// container are moved to its stack (one per pair and type); member_of links
// are left out. hidden maps each folded container to its stack.
export function buildView(data: MapData, open: ReadonlySet<string>): View {
  const of = stackOf(data)
  const byId = new Map(data.nodes.map((n) => [n.id, n]))
  const members = new Map<string, MapNode[]>()
  for (const [c, s] of of) {
    const n = byId.get(c)
    if (!n) continue
    const list = members.get(s)
    if (list) list.push(n)
    else members.set(s, [n])
  }
  const hidden = new Map<string, string>()
  const nodes: ViewNode[] = []
  const placedIn = new Map<string, ViewNode>()
  for (const n of data.nodes) {
    if (of.has(n.id)) continue // drawn with its stack
    const ms = (members.get(n.id) ?? []).slice().sort(byAttention)
    if (n.kind === "stack" && ms.length > 0 && open.has(n.id)) {
      const { w, h } = frameSize(ms.length)
      nodes.push({ node: n, shown: worst(n, ms), detail: foldedDetail(ms), issues: n.issues, w, h, frame: true })
      ms.forEach((m, i) => {
        const col = i % FRAME_COLS
        const row = Math.floor(i / FRAME_COLS)
        const vn: ViewNode = {
          node: m,
          shown: shownOf(m),
          detail: m.detail ?? "",
          issues: m.issues,
          w: CONT_W,
          h: CONT_H,
          parent: n.id,
          rel: { x: FRAME_PAD + col * (CONT_W + FRAME_GAP), y: FRAME_HEAD + row * (CONT_H + FRAME_GAP) },
        }
        placedIn.set(m.id, vn)
        nodes.push(vn)
      })
      continue
    }
    if (n.kind === "stack" && ms.length > 0) {
      for (const m of ms) hidden.set(m.id, n.id)
      nodes.push({
        node: n,
        shown: worst(n, ms),
        detail: foldedDetail(ms),
        issues: n.issues + ms.reduce((s, m) => s + m.issues, 0),
        w: NODE_W,
        h: NODE_H,
        members: ms,
      })
      continue
    }
    nodes.push({ node: n, shown: shownOf(n), detail: n.detail ?? "", issues: n.issues, w: NODE_W, h: NODE_H })
  }
  // Containers whose stack node is missing are drawn on their own.
  for (const [c, s] of of) {
    if (byId.has(s) || hidden.has(c) || placedIn.has(c)) continue
    const n = byId.get(c)
    if (n) nodes.push({ node: n, shown: shownOf(n), detail: n.detail ?? "", issues: n.issues, w: NODE_W, h: NODE_H })
  }

  const seen = new Set<string>()
  const links: MapLink[] = []
  for (const l of data.links) {
    if (l.type === "member_of" && of.get(l.from) === l.to) continue
    const from = hidden.get(l.from) ?? l.from
    const to = hidden.get(l.to) ?? l.to
    if (from === to) continue
    const key = `${from}>${to}>${l.type}`
    if (seen.has(key)) continue
    seen.add(key)
    links.push(from === l.from && to === l.to ? l : { ...l, from, to })
  }
  return { nodes, links, hidden }
}

// layoutGraph is what the automatic layout sees: the top-level signs and
// frames with their sizes, and the links between them (a link to a
// container in a frame counts as a link to the frame).
export function layoutGraph(view: View): { nodes: { id: string; w: number; h: number }[]; links: { id: string; from: string; to: string }[] } {
  const top = view.nodes.filter((v) => !v.parent)
  const parentOf = new Map(view.nodes.filter((v) => v.parent).map((v) => [v.node.id, v.parent!]))
  const ids = new Set(top.map((v) => v.node.id))
  const seen = new Set<string>()
  const links: { id: string; from: string; to: string }[] = []
  for (const l of view.links) {
    const from = parentOf.get(l.from) ?? l.from
    const to = parentOf.get(l.to) ?? l.to
    if (from === to || !ids.has(from) || !ids.has(to)) continue
    const k = `${from}>${to}`
    if (seen.has(k)) continue
    seen.add(k)
    links.push({ id: `e${l.id}`, from, to })
  }
  return { nodes: top.map((v) => ({ id: v.node.id, w: v.w, h: v.h })), links }
}

// viewStrength: a folded stack is as strong as the strongest of itself and
// its containers, and lit when one of them is.
export function viewStrength(v: ViewNode, strength: ReadonlyMap<string, number>, lit: ReadonlySet<string>): { strength: number; lit: boolean } {
  let s = strength.get(v.node.id) ?? 1
  let on = lit.has(v.node.id)
  for (const m of v.members ?? []) {
    s = Math.max(s, strength.get(m.id) ?? 1)
    on = on || lit.has(m.id)
  }
  return { strength: s, lit: on }
}

// Unfolded stacks are kept per browser, so a reload keeps the frames open.
const STORE_KEY = "panopticon.map.unfolded"

export function loadOpen(): Set<string> {
  try {
    const v = JSON.parse(localStorage.getItem(STORE_KEY) ?? "[]")
    return new Set(Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [])
  } catch {
    return new Set()
  }
}

export function saveOpen(open: ReadonlySet<string>) {
  try {
    localStorage.setItem(STORE_KEY, JSON.stringify([...open]))
  } catch {
    /* storage off: the frames fold again on reload */
  }
}

