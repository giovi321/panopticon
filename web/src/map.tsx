import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import {
  BaseEdge,
  ConnectionMode,
  Controls,
  Handle,
  Position,
  ReactFlow,
  ReactFlowProvider,
  getBezierPath,
  useNodesState,
  useReactFlow,
  type Edge,
  type EdgeProps,
  type Node,
  type NodeProps,
  type EdgeChangeset,
  type NodeChangeset,
} from "@xyflow/react"
import "@xyflow/react/dist/base.css"
import { ArrowLeftRight, ChevronDown, ChevronRight, ChevronUp, ChevronsDownUp, Link2, Pause, Plus, RotateCcw, Trash2, X } from "lucide-react"
import { KindIcon } from "@/components/kind-icon"
import { Picker, pickNodes } from "@/components/picker"
import { Button } from "@/components/ui/button"
import { Field, Input, Select } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { useCanWrite } from "@/lib/role"
import { ReadOnlyNote, ReadOnlyProvider } from "@/components/read-only"
import { cn } from "@/lib/utils"
import { classify, parseScope, scopeNodes, type MaintWindow } from "@/lib/maintenance"
import {
  highlightFromHash,
  presetCounts,
  sameHighlight,
  shade,
  splitHash,
  tagsOnMap,
  withHighlight,
  withPath,
  type Highlight,
  type Shading,
} from "@/lib/highlight"
import { HighlightBar, HighlightPopover, type Change } from "@/map-highlight"
import { BoundTo } from "@/map-bindings"
import { NodeChecks } from "@/map-checks"
import { NodeOps } from "@/map-issues"
import { StorageLine } from "@/storage-links"
import { pausedUntil, trailUntil } from "@/lib/holds"
import { activeUntil } from "@/lib/mute"
import { buildView, layoutGraph, loadOpen, saveOpen, viewStrength, type ShownState, type ViewNode } from "@/lib/stacks"
import {
  KINDS,
  LINK_DASH,
  LINK_LABEL,
  LINK_TYPES,
  LINK_VERB,
  NODE_H,
  NODE_W,
  STATE_WORD,
  call,
  defaultPasses,
  errorText,
  fieldOfMapError,
  layout,
  tagsOf,
  topology,
  type Kind,
  type LinkType,
  type MapData,
  type MapLink,
  type MapNode,
  type NodeState,
} from "@/lib/map"

type Sel =
  | { kind: "node"; id: string }
  | { kind: "link"; id: number }
  | { kind: "new-node" }
  | { kind: "new-link"; from: string; to: string }
  | null

type Notice = { kind: "ok" | "error"; text: string } | null

// Durations in trail-sign style, as on the Status screen.
function ago(iso?: string) {
  if (!iso) return "never"
  const secs = Math.round((Date.now() - new Date(iso).getTime()) / 1000)
  if (secs < 60) return "now"
  const mins = Math.round(secs / 60)
  if (mins < 60) return `${mins} min`
  const hours = Math.floor(mins / 60)
  if (hours < 48) return mins % 60 && hours < 10 ? `${hours} h ${mins % 60} min` : `${hours} h`
  return `${Math.round(hours / 24)} d`
}

function KindGlyph({ kind, className }: { kind: Kind | ""; className?: string }) {
  if (!kind) return <span className={cn("inline-block font-mono text-[0.75rem] leading-none text-ink-3", className)}>?</span>
  return <KindIcon kind={kind} className={className} />
}

function issuesWord(n: number) {
  return n === 1 ? "1 open issue" : `${n} open issues`
}

// The count plate of a node. A paused node (held, or all issues snoozed)
// keeps its colour at reduced strength and adds the pause glyph and the end
// time; a held node without issues shows only the glyph and the time.
function CountPlate({ n, issues, className }: { n: MapNode; issues: number; className?: string }) {
  const now = new Date()
  const until = pausedUntil(n, now)
  if (issues === 0 && !until) return null
  return (
    <span
      className={cn("map-count", className)}
      data-down={n.state === "down"}
      data-paused={until ? "true" : undefined}
      data-empty={issues === 0 ? "true" : undefined}
      title={until ? `${issues ? issuesWord(issues) + ", " : ""}paused ${trailUntil(until, now)}` : issuesWord(issues)}
    >
      {until ? (
        <>
          <span className="map-count-top">
            {issues > 0 && issues}
            <Pause className="map-count-glyph" aria-hidden />
          </span>
          <span className="map-count-until">{trailUntil(until, now)}</span>
        </>
      ) : (
        issues
      )}
    </span>
  )
}

function nodeLabel(n: MapNode) {
  const parts = [n.name, n.kind || "kind not set", STATE_WORD[n.state]]
  if (n.issues) parts.push(issuesWord(n.issues))
  const now = new Date()
  const fmt = (d: Date) => d.toLocaleString(undefined, { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })
  const held = activeUntil(n.heldUntil, now)
  const until = pausedUntil(n, now)
  if (held) parts.push(`held until ${fmt(held)}`)
  else if (until) parts.push(`snoozed until ${fmt(until)}`)
  if (n.foldedInto !== null) parts.push(`folded into issue ${n.foldedInto}`)
  return parts.join(", ")
}

// ---------------------------------------------------------------- graph

type SignData = { v: ViewNode; strength: number }
type SignNode = Node<SignData, "sign">
type FrameData = { v: ViewNode; strength: number; onFold: (id: string) => void }
type FrameNode = Node<FrameData, "frame">
type GraphNode = SignNode | FrameNode
type LinkData = { link: MapLink; strength: number }
type LinkEdgeT = Edge<LinkData, "link">

const SHOWN_CLASS: Record<ShownState, string> = {
  up: "text-ink-2",
  down: "font-semibold text-blaze",
  stale: "font-semibold text-ochre",
  warning: "font-semibold text-ochre",
  unknown: "text-ink-2",
  off: "text-ink-3",
}

// secondLine is what a sign says under its name: the kind and the state
// word, or for containers and stacks their own phrase ("restarting",
// "exited (137)", "compose, 4 containers, 1 restarting"). A healthy node
// says only its kind.
function SecondLine({ v }: { v: ViewNode }) {
  const n = v.node
  if (v.members) {
    const [base, ...rest] = v.detail.split(/, (?=\d+ (?:down|restarting|unhealthy))/)
    return (
      <>
        {base}
        {rest.length > 0 && <span className={cn("ml-1.5", SHOWN_CLASS[v.shown])}>{rest.join(", ")}</span>}
      </>
    )
  }
  const word = v.detail || (n.state !== "up" ? STATE_WORD[n.state] : "")
  return (
    <>
      {n.kind || "kind not set"}
      {word && <span className={cn("ml-1.5", SHOWN_CLASS[v.shown] === "text-ink-2" ? "font-semibold text-ink-2" : SHOWN_CLASS[v.shown])}>{word}</span>}
    </>
  )
}

// A node is a sign: a sheet white plate with the kind glyph on its own
// post, the state lozenge and the name in Mono, and the open issue count
// as a plate at the right edge. A container inside a stack frame is a
// smaller sign without a post: the frame names the kind.
function Sign({ data, selected }: NodeProps<SignNode>) {
  const { v } = data
  const n = v.node
  const down = n.state === "down"
  if (v.parent) {
    return (
      <div className="map-sign map-sign-sm" data-state={n.state} data-selected={selected} data-gone={!!n.goneSince}>
        <Handle type="source" position={Position.Top} id="up" className="map-handle" />
        <span className="min-w-0 flex-1 py-1 pl-2.5">
          <span className="flex items-center gap-2">
            <span className="lozenge" data-state={v.shown} data-paused={pausedUntil(n, new Date()) ? "true" : undefined} aria-hidden />
            <span className={cn("truncate font-mono text-[0.75rem]", down ? "font-bold text-blaze" : "font-medium")}>{n.name}</span>
          </span>
          {(v.detail || n.state !== "up") && (
            <span className={cn("mt-px block truncate pl-4 text-[0.6875rem] leading-tight", SHOWN_CLASS[v.shown])}>
              {v.detail || STATE_WORD[n.state]}
            </span>
          )}
        </span>
        <CountPlate n={n} issues={v.issues} />
        <Handle type="target" position={Position.Bottom} id="down" className="map-handle" />
      </div>
    )
  }
  return (
    <div className="map-sign" data-state={n.state} data-selected={selected} data-folded={!!v.members} data-gone={!!n.goneSince}>
      <Handle type="source" position={Position.Top} id="up" className="map-handle" />
      <span className="map-sign-post" title={n.kind || "kind not set"}>
        <KindGlyph kind={n.kind} className="size-4" />
      </span>
      <span className="min-w-0 flex-1 py-1.5 pl-2.5">
        <span className="flex items-center gap-2">
          <span className="lozenge" data-state={v.shown} data-paused={pausedUntil(n, new Date()) ? "true" : undefined} aria-hidden />
          <span className={cn("truncate font-mono text-[0.8125rem]", down ? "font-bold text-blaze" : "font-medium")}>{n.name}</span>
        </span>
        <span className="mt-px block truncate text-[0.6875rem] leading-tight text-ink-2">
          <SecondLine v={v} />
          {n.foldedInto !== null && (
            <span className="ml-1.5">
              folded into <span className="font-mono">L{n.foldedInto}</span>
            </span>
          )}
        </span>
      </span>
      <CountPlate n={n} issues={v.issues} />
      <Handle type="target" position={Position.Bottom} id="down" className="map-handle" />
    </div>
  )
}

// An unfolded compose stack is a frame, not a sign: a granite plate with
// the project name and its containers inside. Its one runs on link leaves
// from the frame.
function Frame({ data, selected }: NodeProps<FrameNode>) {
  const { v, onFold } = data
  const n = v.node
  const [base, ...rest] = v.detail.split(/, (?=\d+ (?:down|restarting|unhealthy))/)
  return (
    <div className="map-frame" data-state={n.state} data-selected={selected} style={{ width: v.w, height: v.h }}>
      <Handle type="source" position={Position.Top} id="up" className="map-handle" />
      <div className="map-frame-head">
        <KindGlyph kind="stack" className="size-3.5 shrink-0 text-ink-2" />
        <span className="lozenge" data-state={v.shown} data-paused={pausedUntil(n, new Date()) ? "true" : undefined} aria-hidden />
        <span className={cn("truncate font-mono text-[0.8125rem] font-semibold", n.state === "down" && "text-blaze")}>{n.name}</span>
        <span className="truncate text-[0.6875rem] text-ink-2">
          compose, {base}
          {rest.length > 0 && <span className={cn("ml-1.5", SHOWN_CLASS[v.shown])}>{rest.join(", ")}</span>}
        </span>
        <span className="flex-1" />
        <CountPlate n={n} issues={v.issues} className="!mr-0" />
        <button
          type="button"
          className="map-frame-fold nodrag"
          aria-label={`Fold ${n.name} into one sign`}
          title="Fold into one sign"
          onClick={(ev) => {
            ev.stopPropagation()
            onFold(n.id)
          }}
        >
          <ChevronsDownUp className="size-3.5" aria-hidden />
        </button>
      </div>
      <Handle type="target" position={Position.Bottom} id="down" className="map-handle" />
    </div>
  )
}

// A link is drawn from the dependant up to its parent. The pattern says the
// type, the weight whether a failure passes along it.
function LinkLine(p: EdgeProps<LinkEdgeT>) {
  const l = p.data!.link
  const [path] = getBezierPath({
    sourceX: p.sourceX,
    sourceY: p.sourceY,
    sourcePosition: p.sourcePosition,
    targetX: p.targetX,
    targetY: p.targetY,
    targetPosition: p.targetPosition,
  })
  const marker = p.selected ? "map-arrow-sel" : l.failurePasses ? "map-arrow-pass" : "map-arrow-loose"
  return (
    <BaseEdge
      id={p.id}
      path={path}
      markerEnd={`url(#${marker})`}
      interactionWidth={16}
      className="map-link"
      data-passes={l.failurePasses}
      data-selected={p.selected}
      style={{ strokeDasharray: LINK_DASH[l.type], opacity: p.selected ? 1 : p.data!.strength }}
    />
  )
}

const nodeTypes = { sign: Sign, frame: Frame }
const edgeTypes = { link: LinkLine }

function Markers() {
  return (
    <svg width="0" height="0" className="absolute" aria-hidden>
      <defs>
        {["pass", "loose", "sel"].map((k) => (
          <marker
            key={k}
            id={`map-arrow-${k}`}
            className={`map-arrow-${k}`}
            viewBox="0 0 10 10"
            refX="9"
            refY="5"
            markerWidth={k === "loose" ? 7 : 8}
            markerHeight={k === "loose" ? 7 : 8}
            markerUnits="userSpaceOnUse"
            orient="auto-start-reverse"
          >
            {k === "loose" ? <path d="M1 1 L9 5 L1 9" fill="none" strokeWidth="1.5" /> : <path d="M0 0 L10 5 L0 10 z" />}
          </marker>
        ))}
      </defs>
    </svg>
  )
}

// Room for the plates floating over the canvas: title and actions at the top,
// zoom and the folded legend at the bottom left.
const FIT_PADDING = { top: "76px", right: "24px", bottom: "64px", left: "72px" } as const

function Graph({
  data,
  sel,
  onSelect,
  onConnectNodes,
  onMoved,
  shading,
  open,
  onToggle,
}: {
  data: MapData
  shading: Shading
  sel: Sel
  onSelect: (s: Sel) => void
  onConnectNodes: (from: string, to: string) => void
  onMoved: (moves: { id: string; x: number; y: number }[]) => void
  // open lists the unfolded stacks; onToggle folds or unfolds one.
  open: ReadonlySet<string>
  onToggle: (id: string, open: boolean) => void
}) {
  const canWrite = useCanWrite()
  const flow = useReactFlow()
  const [auto, setAuto] = useState<Record<string, { x: number; y: number }> | null>(null)
  const [layoutError, setLayoutError] = useState("")
  const view = useMemo(() => buildView(data, open), [data, open])
  const graph = useMemo(() => layoutGraph(view), [view])
  const topo = topology(graph)
  const fitted = useRef(false)
  const graphRef = useRef(graph)
  graphRef.current = graph

  useEffect(() => {
    let live = true
    layout(graphRef.current)
      .then((p) => {
        if (!live) return
        setAuto(p)
        setLayoutError("")
      })
      .catch((e: Error) => live && setLayoutError(e.message))
    return () => {
      live = false
    }
  }, [topo])

  // Selecting a folded stack, by click or by Enter, unfolds it.
  const folded = useMemo(() => new Set(view.nodes.filter((v) => v.members).map((v) => v.node.id)), [view])
  const pick = useCallback(
    (s: Sel) => {
      if (s?.kind === "node" && folded.has(s.id)) onToggle(s.id, true)
      onSelect(s)
    },
    [folded, onSelect, onToggle],
  )

  // A node folded away stands for its stack in the selection.
  const selNode = sel?.kind === "node" ? (view.hidden.get(sel.id) ?? sel.id) : null
  const selLink = sel?.kind === "link" ? sel.id : null

  const built = useMemo<GraphNode[]>(() => {
    if (!auto) return []
    return view.nodes.map((v): GraphNode => {
      const n = v.node
      // A highlight never removes a node: it only changes how strongly the
      // node is drawn. The selected node stays at full strength.
      const vs = viewStrength(v, shading.node, shading.lit)
      const strength = n.id === selNode ? 1 : vs.strength
      const lit = vs.lit ? ", highlighted" : shading.chain.has(n.id) ? ", runs a highlighted node" : ""
      const label =
        nodeLabel(n) +
        (v.members ? `, compose stack of ${v.members.length} containers, folded: press Enter to unfold` : "") +
        (v.detail && !v.members ? `, ${v.detail}` : "") +
        (shading.on ? lit : "")
      const position = v.rel ?? (n.x !== null && n.y !== null ? { x: n.x, y: n.y } : (auto[n.id] ?? { x: 0, y: 0 }))
      const common = {
        id: n.id,
        position,
        style: strength < 1 ? { opacity: strength } : undefined,
        width: v.w,
        height: v.h,
        selected: n.id === selNode,
        ariaLabel: label,
      }
      if (v.frame)
        return { ...common, type: "frame", data: { v, strength, onFold: (id: string) => onToggle(id, false) }, zIndex: -1 }
      if (v.parent) return { ...common, type: "sign", data: { v, strength }, parentId: v.parent, extent: "parent", draggable: false }
      return { ...common, type: "sign", data: { v, strength } }
    })
  }, [view, auto, selNode, shading, onToggle])

  const [nodes, setNodes, onNodesChange] = useNodesState<GraphNode>([])
  useEffect(() => setNodes(built), [built, setNodes])

  const names = useMemo(() => new Map(view.nodes.map((v) => [v.node.id, v.node.name])), [view])
  const edges = useMemo<LinkEdgeT[]>(
    () =>
      view.links
        .filter((l) => names.has(l.from) && names.has(l.to))
        .map((l) => ({
          id: `l${l.id}`,
          type: "link",
          source: l.from,
          sourceHandle: "up",
          target: l.to,
          targetHandle: "down",
          data: {
            link: l,
            strength: Math.min(
              viewStrength(view.nodes.find((v) => v.node.id === l.from)!, shading.node, shading.lit).strength,
              viewStrength(view.nodes.find((v) => v.node.id === l.to)!, shading.node, shading.lit).strength,
            ),
          },
          selected: l.id === selLink,
          ariaLabel: `${names.get(l.from)} ${LINK_VERB[l.type]} ${names.get(l.to)}${l.failurePasses ? ", failure passes" : ""}`,
        })),
    [view, names, selLink, shading],
  )

  useEffect(() => {
    if (!auto || fitted.current || nodes.length === 0) return
    fitted.current = true
    // On a phone the whole estate would be too small to read: fit no
    // further out than 0.6 and let the reader pan.
    const narrow = window.matchMedia("(max-width: 639px)").matches
    // Opened on a node or link (#/map/node/<id>, #/map/link/<id>): centre
    // it; otherwise show the estate.
    const link = selLink !== null ? view.links.find((l) => l.id === selLink) : undefined
    const ends = (link ? [link.from, link.to] : selNode ? [selNode] : [])
      .map((id) => nodes.find((n) => n.id === id))
      .filter((n): n is GraphNode => n !== undefined && !n.parentId)
    window.requestAnimationFrame(() => {
      if (ends.length) {
        const x = ends.reduce((s, n) => s + n.position.x + (n.width ?? NODE_W) / 2, 0) / ends.length
        const y = ends.reduce((s, n) => s + n.position.y + (n.height ?? NODE_H) / 2, 0) / ends.length
        flow.setCenter(x, y, { zoom: narrow ? 0.8 : 1 })
      } else flow.fitView({ padding: FIT_PADDING, maxZoom: 1.1, minZoom: narrow ? 0.6 : 0.2 })
    })
  }, [auto, nodes, flow, selNode, selLink, view.links])

  // Selection follows what the reader does: a click, or Enter on a focused
  // node or link. Changes the screen makes itself do not come through here.
  const onNodesChangeSel = useCallback(
    (changes: NodeChangeset<GraphNode>) => {
      const picked = changes.getByType("select").filter((c) => c.selected)
      onNodesChange(changes)
      if (picked.length === 1 && picked[0].id !== selNode) pick({ kind: "node", id: picked[0].id })
    },
    [onNodesChange, pick, selNode],
  )
  const onEdgesChangeSel = useCallback(
    (changes: EdgeChangeset<LinkEdgeT>) => {
      const picked = changes.getByType("select").filter((c) => c.selected)
      if (picked.length === 1) {
        const id = Number(picked[0].id.slice(1))
        if (id !== selLink) onSelect({ kind: "link", id })
      }
    },
    [onSelect, selLink],
  )

  if (layoutError)
    return (
      <div className="absolute inset-0 grid place-content-center p-6">
        <div role="alert" className="max-w-[65ch] border border-blaze bg-blaze-wash p-4 text-sm">
          <p className="font-semibold text-blaze">Could not lay out the map</p>
          <p className="mt-1 text-ink-2">{layoutError}</p>
        </div>
      </div>
    )

  return (
    <div className={cn("map-canvas absolute inset-0 bg-background", !canWrite && "map-readonly")}>
      <Markers />
      {!auto && (
        <div aria-hidden className="absolute inset-0 grid place-content-center gap-2 p-6">
          <span className="skeleton w-40" />
          <span className="skeleton w-28" />
          <span className="skeleton w-36" />
        </div>
      )}
      <ReactFlow<GraphNode, LinkEdgeT>
        nodes={nodes}
        edges={edges}
        nodeTypes={nodeTypes}
        edgeTypes={edgeTypes}
        onNodesChange={onNodesChangeSel}
        onEdgesChange={onEdgesChangeSel}
        onNodeClick={(_, n) => pick({ kind: "node", id: n.id })}
        onEdgeClick={(_, e) => onSelect({ kind: "link", id: Number(e.id.slice(1)) })}
        onPaneClick={() => {
          if (sel?.kind === "node" || sel?.kind === "link") onSelect(null)
        }}
        nodesDraggable={canWrite}
        nodesConnectable={canWrite}
        onConnectEnd={(ev, c) => {
          if (!canWrite) return
          // The node the drag started on depends on the node it ends on,
          // whichever handle was used and wherever on the node it was let go.
          const from = c.fromNode?.id
          let to = c.toNode?.id
          if (!to) {
            const pt = "changedTouches" in ev ? ev.changedTouches[0] : ev
            const el = pt ? document.elementFromPoint(pt.clientX, pt.clientY) : null
            to = el?.closest(".react-flow__node")?.getAttribute("data-id") ?? undefined
          }
          if (from && to && from !== to) onConnectNodes(from, to)
        }}
        connectionRadius={36}
        onNodeDragStop={(_, __, moved) =>
          onMoved(
            moved
              .filter((n) => !n.parentId)
              .map((n) => ({ id: n.id, x: Math.round(n.position.x), y: Math.round(n.position.y) })),
          )
        }
        connectionMode={ConnectionMode.Loose}
        deleteKeyCode={null}
        selectionKeyCode={null}
        multiSelectionKeyCode={null}
        minZoom={0.2}
        maxZoom={2}
        proOptions={{ hideAttribution: true }}
        ariaLabelConfig={{ "node.a11yDescription.default": "Press Enter to open the node. Arrow keys move it." }}
      >
        <Controls showInteractive={false} position="bottom-left" className="map-controls" />
      </ReactFlow>
    </div>
  )
}

// ---------------------------------------------------------------- legend

function Legend({ narrow }: { narrow: boolean }) {
  const [open, setOpen] = useState(false)
  const g = "flex flex-wrap items-center gap-x-3 gap-y-1.5"
  const h = "text-[0.75rem] font-semibold text-ink-2"
  return (
    <section
      aria-label="Legend"
      className={cn(
        "pointer-events-auto absolute bottom-3 left-[3.625rem] max-h-[calc(100%-1.5rem)] overflow-y-auto border border-rule-strong bg-surface text-[0.75rem]",
        open && (narrow ? "right-3 lg:right-[27.25rem]" : "right-3"),
      )}
    >
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className="flex w-full items-center gap-1.5 px-3 py-1.5 text-left font-semibold text-ink-2 hover:bg-sunk hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-ink"
      >
        {open ? <ChevronDown className="size-3.5" aria-hidden /> : <ChevronUp className="size-3.5" aria-hidden />}
        Legend
      </button>
      {open && (
      <div className="flex flex-wrap gap-x-8 gap-y-2 border-t border-rule px-3 py-2">
      <div className={g}>
        <span className={h}>State</span>
        {(["up", "down", "stale", "unknown", "off"] as NodeState[]).map((s) => (
          <span key={s} className="flex items-center gap-1.5">
            <span className="lozenge" data-state={s} aria-hidden />
            {STATE_WORD[s]}
          </span>
        ))}
        <span className="flex items-center gap-1.5">
          <span className="map-count" data-down="false" aria-hidden>
            2
          </span>
          open issues
        </span>
        <span className="flex items-center gap-1.5">
          <span className="map-count" data-down="false" data-paused="true" aria-hidden>
            <span className="map-count-top">
              2<Pause className="map-count-glyph" aria-hidden />
            </span>
          </span>
          held
        </span>
      </div>
      <div className={g}>
        <span className={h}>Kind</span>
        {KINDS.map((k) => (
          <span key={k} className="flex items-center gap-1">
            <KindGlyph kind={k} className="size-3.5" />
            {k}
          </span>
        ))}
      </div>
      <div className={g}>
        <span className={h}>Link, drawn to what it depends on</span>
        {LINK_TYPES.map((t) => (
          <span key={t} className="flex items-center gap-1.5">
            <svg width="28" height="8" aria-hidden className="shrink-0">
              <line x1="1" y1="4" x2="27" y2="4" className="map-link" data-passes={defaultPasses(t)} style={{ strokeDasharray: LINK_DASH[t] }} />
            </svg>
            {LINK_LABEL[t].toLowerCase()}
          </span>
        ))}
        <span className="flex items-center gap-1.5">
          <svg width="28" height="8" aria-hidden className="shrink-0">
            <line x1="1" y1="4" x2="27" y2="4" className="map-link" data-passes="true" />
          </svg>
          heavy: failure passes
        </span>
        <span className="flex items-center gap-1.5">
          <svg width="28" height="8" aria-hidden className="shrink-0">
            <line x1="1" y1="4" x2="27" y2="4" className="map-link" data-passes="false" />
          </svg>
          light: it does not
        </span>
      </div>
      <p className="basis-full text-ink-3">
        Parents sit above what depends on them. Drag from one node's handle to another to add a link; drag a node to keep its place.
        Pinch or scroll to zoom.
      </p>
      </div>
      )}
    </section>
  )
}

// ---------------------------------------------------------------- screen

function selFromHash(): Sel {
  const m = /^#\/map\/(node|link)\/(.+)$/.exec(splitHash(location.hash).path)
  if (!m) return null
  if (m[1] === "node") return { kind: "node", id: decodeURIComponent(m[2]) }
  const id = Number(m[2])
  return Number.isInteger(id) && id > 0 ? { kind: "link", id } : null
}

export default function MapScreen({ tick }: { tick: number }) {
  const canWrite = useCanWrite()
  const [local, setLocal] = useState(0)
  const refresh = useCallback(() => setLocal((n) => n + 1), [])
  const map = useJSON<MapData>("/api/map", tick + local)
  const [sel, setSel] = useState<Sel>(selFromHash)
  const [notice, setNotice] = useState<Notice>(null)
  const [resetting, setResetting] = useState<"ask" | "busy" | null>(null)
  // Compose stacks are folded into one sign each until the reader opens one.
  const [unfolded, setUnfolded] = useState<Set<string>>(loadOpen)
  const toggleStack = useCallback((id: string, open: boolean) => {
    setUnfolded((cur) => {
      if (cur.has(id) === open) return cur
      const next = new Set(cur)
      if (open) next.add(id)
      else next.delete(id)
      saveOpen(next)
      return next
    })
  }, [])

  const data = map.data && Array.isArray(map.data.nodes) ? map.data : null
  const nodes = data?.nodes ?? []
  const placed = nodes.filter((n) => n.x !== null).length
  const count = (s: NodeState) => nodes.filter((n) => n.state === s).length

  const selected =
    sel?.kind === "node" ? (nodes.find((n) => n.id === sel.id) ?? null) : null
  const selectedLink = sel?.kind === "link" ? (data?.links.find((l) => l.id === sel.id) ?? null) : null
  const panelOpen =
    sel?.kind === "new-node" || sel?.kind === "new-link" || selected !== null || selectedLink !== null

  // Highlight: the conditions live in the hash (#/map?hl=stacks,tag:media),
  // so a view can be bookmarked and Back steps through the changes.
  const [hl, setHl] = useState<Highlight>(() => highlightFromHash(location.hash))
  const [hlOpen, setHlOpen] = useState(false)
  const hlButton = useRef<HTMLButtonElement>(null)
  const typing = useRef(false)
  const maint = useJSON<MaintWindow[]>("/api/maintenance?active=1", tick + local)

  // The open node or link lives in the hash (#/map/node/orion), so a
  // reload or a shared link opens the same panel.
  useEffect(() => {
    const on = () => {
      setSel(selFromHash())
      setHl((cur) => {
        const next = highlightFromHash(location.hash)
        return sameHighlight(cur, next) ? cur : next
      })
    }
    window.addEventListener("hashchange", on)
    window.addEventListener("popstate", on)
    return () => {
      window.removeEventListener("hashchange", on)
      window.removeEventListener("popstate", on)
    }
  }, [])
  useEffect(() => {
    const path = sel?.kind === "node" ? `#/map/node/${encodeURIComponent(sel.id)}` : sel?.kind === "link" ? `#/map/link/${sel.id}` : "#/map"
    const h = withPath(location.hash.startsWith("#/map") ? location.hash : "#/map", path)
    if (location.hash !== h) history.replaceState(null, "", h)
  }, [sel])

  // Each choice is a step Back can undo; typing in the text field is one
  // step however many letters it takes.
  const changeHl = useCallback<Change>((next, how = "push") => {
    const h = withHighlight(location.hash, next)
    if (h !== location.hash) {
      if (how === "type" && typing.current) history.replaceState(null, "", h)
      else history.pushState(null, "", h)
    }
    typing.current = how === "type"
    setHl(next)
  }, [])
  const closeHl = useCallback((refocus: boolean) => {
    setHlOpen(false)
    typing.current = false
    if (refocus) hlButton.current?.focus()
  }, [])

  const maintIds = useMemo(() => {
    const now = new Date()
    const ids = new Set<string>()
    for (const w of Array.isArray(maint.data) ? maint.data : [])
      if (classify(w, now) === "active") for (const n of scopeNodes(parseScope(w.scope), nodes)) ids.add(n.id)
    return ids
  }, [maint.data, nodes])
  const shading = useMemo(() => shade(hl, data ?? { nodes: [], links: [] }, { maint: maintIds }), [hl, data, maintIds])
  const counts = useMemo(() => presetCounts(nodes, { maint: maintIds }), [nodes, maintIds])
  const tagList = useMemo(() => tagsOnMap(nodes), [nodes])

  const select = useCallback((s: Sel) => {
    setNotice(null)
    setSel(s)
  }, [])

  async function moved(moves: { id: string; x: number; y: number }[]) {
    const failed: string[] = []
    for (const m of moves) {
      const res = await call("PATCH", `/api/map/nodes/${encodeURIComponent(m.id)}`, { x: m.x, y: m.y })
      if (!res.ok) failed.push(`${m.id}: ${errorText(res)}`)
    }
    if (failed.length) setNotice({ kind: "error", text: `Position not saved for ${failed.join("; ")}` })
    else
      setNotice({
        kind: "ok",
        text: moves.length === 1 ? `Position of ${moves[0].id} saved.` : `Positions of ${moves.length} nodes saved.`,
      })
    refresh()
  }

  async function resetLayout() {
    setResetting("busy")
    const failed: string[] = []
    for (const n of nodes.filter((n) => n.x !== null)) {
      const res = await call("PATCH", `/api/map/nodes/${encodeURIComponent(n.id)}`, { x: null, y: null })
      if (!res.ok) failed.push(`${n.id}: ${errorText(res)}`)
    }
    setResetting(null)
    setNotice(
      failed.length
        ? { kind: "error", text: `Layout not fully reset: ${failed.join("; ")}` }
        : { kind: "ok", text: `Layout reset: ${placed} saved ${placed === 1 ? "position" : "positions"} cleared.` },
    )
    refresh()
  }

  return (
    <main
      className="relative min-h-0 flex-1 overflow-hidden"
      onKeyDown={(ev) => {
        if (ev.key === "Escape" && panelOpen) setSel(null)
      }}
    >
      <h1 className="sr-only">Map</h1>

      {map.signedOut ? (
        <div className="mx-auto max-w-[90rem] px-4 py-6 sm:px-6">
          <SignInAgain />
        </div>
      ) : map.error ? (
        <div className="absolute inset-0 grid place-content-center p-6">
          <div role="alert" className="max-w-[65ch] border border-blaze bg-blaze-wash p-4 text-sm">
            <p className="font-semibold text-blaze">Could not load the map</p>
            <p className="mt-1 text-ink-2">{map.error}. Check that the Panopticon service is running; this page retries every 30 s.</p>
          </div>
        </div>
      ) : (
        <>
          {!data ? (
            <div aria-hidden className="absolute inset-0 grid place-content-center gap-2 bg-background p-6">
              <span className="skeleton w-40" />
              <span className="skeleton w-28" />
            </div>
          ) : nodes.length === 0 ? (
            <div className="absolute inset-0 grid place-content-center bg-background p-6">
              <Empty />
            </div>
          ) : (
            <ReactFlowProvider>
              <Graph
                data={data}
                sel={sel}
                onSelect={select}
                onConnectNodes={(from, to) => select({ kind: "new-link", from, to })}
                onMoved={moved}
                shading={shading}
                open={unfolded}
                onToggle={toggleStack}
              />
            </ReactFlowProvider>
          )}

          {/* Floating plates over the canvas, as in a node editor: the page itself never scrolls. */}
          <div className="pointer-events-none absolute inset-x-3 top-3 flex flex-wrap items-start justify-between gap-2">
            <div className="pointer-events-auto flex max-w-full flex-wrap items-stretch border border-rule-strong bg-surface">
              <div className="min-w-0 px-3 py-2">
              <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1">
                <h2 className="text-base font-bold tracking-[-0.01em]">Map</h2>
                {data && nodes.length > 0 && (
                  <p className="text-sm text-ink-2">
                    <span className="tabular font-semibold text-ink">{nodes.length}</span> nodes,{" "}
                    <span className="tabular font-semibold text-ink">{data.links.length}</span> links:{" "}
                    <span className="tabular font-semibold text-ink">{count("up")}</span> up
                    {count("down") > 0 && (
                      <>
                        , <span className="tabular font-bold text-blaze">{count("down")}</span> down
                      </>
                    )}
                    {count("stale") > 0 && (
                      <>
                        , <span className="tabular font-bold text-ochre">{count("stale")}</span> stale
                      </>
                    )}
                    {count("unknown") > 0 && (
                      <>
                        , <span className="tabular font-semibold text-ink">{count("unknown")}</span> unknown
                      </>
                    )}
                    {count("off") > 0 && (
                      <>
                        , <span className="tabular font-semibold text-ink">{count("off")}</span> off
                      </>
                    )}
                  </p>
                )}
              </div>
              <p
                role={notice?.kind === "error" ? "alert" : "status"}
                className={cn("mt-1 max-w-[60ch] text-sm", notice ? (notice.kind === "error" ? "font-semibold text-blaze" : "text-ink-2") : "sr-only")}
              >
                {notice?.text}
              </p>
              </div>
              {data && nodes.length > 0 && (
                <div className="relative flex min-w-0 items-center border-t border-rule px-2 py-1.5 max-sm:basis-full sm:border-t-0 sm:border-l">
                  <HighlightBar
                    hl={hl}
                    lit={shading.lit.size}
                    total={nodes.length}
                    open={hlOpen}
                    onOpen={(o) => (o ? setHlOpen(true) : closeHl(false))}
                    onChange={changeHl}
                    buttonRef={hlButton}
                  />
                  {hlOpen && (
                    <HighlightPopover
                      hl={hl}
                      counts={counts}
                      maintUnknown={maint.error !== null}
                      tags={tagList}
                      onChange={changeHl}
                      onClose={closeHl}
                      buttonRef={hlButton}
                    />
                  )}
                </div>
              )}
            </div>
            {canWrite && (
            <span
              className={cn(
                "pointer-events-auto flex flex-wrap items-center gap-2",
                resetting && "border border-rule-strong bg-surface px-2 py-1.5",
              )}
            >
              {resetting ? (
                <span role="group" aria-label="Reset layout" className="flex flex-wrap items-center gap-2">
                  <span className="text-sm">
                    Clear <span className="tabular font-semibold">{placed}</span> saved {placed === 1 ? "position" : "positions"}?
                  </span>
                  <Button size="sm" onClick={resetLayout} disabled={resetting === "busy"} autoFocus>
                    <RotateCcw aria-hidden /> Reset
                  </Button>
                  <Button variant="outline" size="sm" onClick={() => setResetting(null)} disabled={resetting === "busy"}>
                    Keep
                  </Button>
                </span>
              ) : (
                <Button
                  variant="outline"
                  size="sm"
                  disabled={placed === 0}
                  title={placed === 0 ? "No node has a saved position; the layout is automatic" : undefined}
                  onClick={() => setResetting("ask")}
                >
                  <RotateCcw aria-hidden /> Reset layout
                </Button>
              )}
              <Button variant="outline" size="sm" onClick={() => select({ kind: "new-node" })} disabled={!data}>
                <Plus aria-hidden /> New node
              </Button>
            </span>
            )}
          </div>

          {data && nodes.length > 0 && <Legend narrow={panelOpen} />}

          {panelOpen && (
            <div className="pointer-events-auto absolute inset-x-3 bottom-3 max-h-[60%] overflow-y-auto lg:inset-x-auto lg:right-3 lg:top-[4.25rem] lg:max-h-none lg:w-[25rem]">
          {data && canWrite && sel?.kind === "new-node" && (
            <NodePanel
              key="new"
              node={null}
              links={data.links}
              nodes={nodes}
              onClose={() => setSel(null)}
              onNotice={setNotice}
              onSelect={select}
              onDone={(id) => {
                setSel(id ? { kind: "node", id } : null)
                refresh()
              }}
            />
          )}
          {data && selected && (
            <NodePanel
              key={selected.id}
              node={selected}
              links={data.links}
              nodes={nodes}
              onClose={() => setSel(null)}
              onNotice={setNotice}
              onRefresh={refresh}
              tick={tick + local}
              onSelect={select}
              onDone={(id) => {
                setSel(id ? { kind: "node", id } : null)
                refresh()
              }}
            />
          )}
          {data && (selectedLink || (canWrite && sel?.kind === "new-link")) && (
            <LinkPanel
              key={selectedLink ? selectedLink.id : `new-${sel?.kind === "new-link" ? sel.from + ">" + sel.to : ""}`}
              link={selectedLink}
              preset={sel?.kind === "new-link" ? { from: sel.from, to: sel.to } : null}
              nodes={nodes}
              links={data.links}
              onClose={() => setSel(null)}
              onNotice={setNotice}
              onDone={(id) => {
                setSel(id ? { kind: "link", id } : null)
                refresh()
              }}
            />
          )}
            </div>
          )}
        </>
      )}
    </main>
  )
}

function Empty() {
  return (
    <div className="border border-rule-strong bg-surface p-4">
      <p className="font-semibold">The map has no nodes yet</p>
      <p className="mt-1 max-w-[65ch] text-sm text-ink-2">
        Hosts appear here when a source reports them. The dependencies between them come from a one-time import of{" "}
        <span className="font-mono text-[0.8125rem]">outage-dependencies.json</span>: send the file as the body of{" "}
        <span className="font-mono text-[0.8125rem]">POST /api/map/import</span>, or start Panopticon once with{" "}
        <span className="font-mono text-[0.8125rem]">-import-map &lt;file&gt;</span>. The import is safe to repeat. Nodes can also be
        added here by hand with New node.
      </p>
    </div>
  )
}

// ---------------------------------------------------------------- panels

const sectionH = "mb-2 text-[0.75rem] font-semibold uppercase tracking-[0.04em] text-ink-2"

function PanelShell({
  title,
  sub,
  onClose,
  onSubmit,
  footer,
  children,
  label,
}: {
  title: React.ReactNode
  sub?: React.ReactNode
  onClose: () => void
  onSubmit: (e: React.FormEvent) => void
  footer: React.ReactNode
  children: React.ReactNode
  label: string
}) {
  const head = useRef<HTMLHeadingElement>(null)
  useEffect(() => {
    head.current?.focus()
  }, [])
  return (
    <section aria-labelledby="map-panel-h" className="min-w-0">
      <form onSubmit={onSubmit} noValidate className="border border-rule-strong bg-surface">
        <header className="flex items-start gap-3 border-b border-rule px-4 py-3">
          <div className="min-w-0 flex-1">
            <h2 id="map-panel-h" ref={head} tabIndex={-1} className="break-words text-[0.9375rem] font-bold leading-snug outline-none">
              {title}
            </h2>
            {sub}
          </div>
          <Button type="button" variant="ghost" size="icon" className="-my-1.5 -mr-2 size-8" onClick={onClose} aria-label={`Close ${label}`}>
            <X aria-hidden />
          </Button>
        </header>
        <div className="space-y-5 px-4 py-4">{children}</div>
        <footer className="border-t border-rule px-4 py-3">{footer}</footer>
      </form>
    </section>
  )
}

function ConfirmDelete({ what, busy, onDelete, onKeep, verb }: { what: string; busy: boolean; onDelete: () => void; onKeep: () => void; verb: string }) {
  return (
    <div role="alertdialog" aria-labelledby="map-del-h" className="flex flex-wrap items-center gap-x-4 gap-y-2">
      <p id="map-del-h" className="min-w-0 flex-1 text-sm">
        <span className="font-semibold">Delete {what}?</span> <span className="text-ink-2">This cannot be undone.</span>
      </p>
      <Button type="button" size="sm" onClick={onDelete} disabled={busy} autoFocus>
        <Trash2 aria-hidden /> {verb}
      </Button>
      <Button type="button" variant="outline" size="sm" onClick={onKeep}>
        Keep it
      </Button>
    </div>
  )
}

type NodeDraft = { id: string; name: string; kind: Kind | ""; doc: string; tags: string; address: string }

function nodeDraft(n: MapNode | null): NodeDraft {
  return n
    ? { id: n.id, name: n.name, kind: n.kind, doc: n.doc, tags: n.tags.join(", "), address: n.address }
    : { id: "", name: "", kind: "host", doc: "", tags: "", address: "" }
}

function NodePanel({
  node,
  nodes,
  links,
  onClose,
  onNotice,
  onRefresh,
  onSelect,
  onDone,
  tick = 0,
}: {
  tick?: number
  node: MapNode | null
  nodes: MapNode[]
  links: MapLink[]
  onClose: () => void
  onNotice: (n: Notice) => void
  onRefresh?: () => void
  onSelect: (s: Sel) => void
  onDone: (id: string | null) => void
}) {
  const [d, setD] = useState<NodeDraft>(() => nodeDraft(node))
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [general, setGeneral] = useState("")
  const [saving, setSaving] = useState(false)
  const [confirming, setConfirming] = useState(false)
  const canWrite = useCanWrite()
  // A viewer reads every field: the editor is always open and disabled.
  // The editor is open for a new node or one with nothing to look at first, until the
  // person toggles it. It is computed from the role as it is now, so it does not
  // depend on whether /api/me had answered when the panel opened.
  const [toggled, setToggled] = useState<boolean | null>(null)
  const editOpen = !canWrite || (toggled ?? (!node || (node.issues === 0 && node.foldedInto === null)))
  const set = <K extends keyof NodeDraft>(k: K, v: NodeDraft[K]) => setD((x) => ({ ...x, [k]: v }))
  const isNew = node === null
  const reported = node?.origin === "reported"
  const nameOf = (id: string) => nodes.find((n) => n.id === id)?.name ?? id

  function fail(msg: string, what: string) {
    const f = fieldOfMapError(msg, false)
    if (f) {
      setErrors({ [f]: msg })
      window.setTimeout(() => document.getElementById(`n-${f}`)?.focus(), 0)
    } else setGeneral(msg)
    onNotice({ kind: "error", text: `${what}: ${msg}` })
  }

  async function save(e: React.FormEvent) {
    e.preventDefault()
    setErrors({})
    setGeneral("")
    let res
    if (isNew) {
      setSaving(true)
      res = await call("POST", "/api/map/nodes", {
        id: d.id.trim(),
        name: d.name.trim(),
        kind: d.kind,
        doc: d.doc.trim(),
        tags: tagsOf(d.tags),
        address: d.address.trim(),
      })
    } else {
      const body: Record<string, unknown> = {}
      if (!reported && d.name.trim() !== node.name) body.name = d.name.trim()
      if (d.kind !== node.kind) body.kind = d.kind
      if (d.doc.trim() !== node.doc) body.doc = d.doc.trim()
      if (tagsOf(d.tags).join("\u0000") !== node.tags.join("\u0000")) body.tags = tagsOf(d.tags)
      if (d.address.trim() !== node.address) body.address = d.address.trim()
      if (Object.keys(body).length === 0) {
        onNotice({ kind: "ok", text: `Nothing to save for ${node.name}: no field changed.` })
        return
      }
      setSaving(true)
      res = await call("PATCH", `/api/map/nodes/${encodeURIComponent(node.id)}`, body)
    }
    setSaving(false)
    if (res.ok) {
      const saved = res.body as MapNode
      onNotice({ kind: "ok", text: `${saved.name} ${isNew ? "created" : "saved"}.` })
      onDone(saved.id)
    } else fail(errorText(res), "Not saved")
  }

  async function remove() {
    if (!node) return
    setSaving(true)
    const res = await call("DELETE", `/api/map/nodes/${encodeURIComponent(node.id)}`)
    setSaving(false)
    if (res.ok) {
      onNotice({ kind: "ok", text: `${node.name} deleted, with its links.` })
      onDone(null)
    } else {
      setConfirming(false)
      fail(errorText(res), "Not deleted")
    }
  }

  const dependsOn = node ? links.filter((l) => l.from === node.id) : []
  const neededBy = node ? links.filter((l) => l.to === node.id) : []
  const e = errors

  const deps = node ? (
    <div>
      <h3 className={sectionH}>Dependencies</h3>
      <LinkList title="Depends on" empty="Nothing: this node is a root" links={dependsOn} other={(l) => nameOf(l.to)} onSelect={onSelect} />
      <LinkList title="Needed by" empty="Nothing depends on it" links={neededBy} other={(l) => nameOf(l.from)} onSelect={onSelect} reverse />
      {canWrite && (
        <Button type="button" variant="outline" size="sm" className="mt-3" onClick={() => onSelect({ kind: "new-link", from: node.id, to: "" })}>
          <Link2 aria-hidden /> Add dependency
        </Button>
      )}
    </div>
  ) : null
  return (
    <PanelShell
      label="node panel"
      title={isNew ? "New node" : <span className="font-mono">{node.name}</span>}
      sub={
        node && (
          <>
            <p className="mt-0.5 flex flex-wrap items-center gap-x-1.5 text-[0.8125rem] text-ink-2">
              <span className="lozenge" data-state={node.state} aria-hidden />
              <span
                className={cn(
                  "font-semibold",
                  node.state === "down" && "text-blaze",
                  node.state === "stale" && "text-ochre",
                  node.state === "off" && "text-ink-3",
                  node.state === "up" && "text-ink",
                )}
              >
                {STATE_WORD[node.state]}
              </span>
              {node.lastSeen && <span>· seen {ago(node.lastSeen) === "now" ? "just now" : `${ago(node.lastSeen)} ago`}</span>}
              {node.issues > 0 && <span>· {issuesWord(node.issues)}</span>}
              {node.foldedInto !== null && (
                <span>
                  · folded into issue <a href={`#/issues/L${node.foldedInto}`} className="font-mono underline underline-offset-2">L{node.foldedInto}</a>
                </span>
              )}
            </p>
            <p className="mt-0.5 text-[0.75rem] text-ink-3">
              <span className="font-mono">{node.id}</span> ·{" "}
              {reported ? (
                <>
                  reported by <span className="font-mono">{node.source || "a source"}</span>
                </>
              ) : (
                "manual node"
              )}
            </p>
          </>
        )
      }
      onClose={onClose}
      onSubmit={save}
      footer={
        node && (!editOpen || !canWrite) ? (
          <Button type="button" variant="outline" size="sm" onClick={onClose}>
            Close
          </Button>
        ) : confirming && node ? (
          <ConfirmDelete what={node.name} verb="Delete node" busy={saving} onDelete={remove} onKeep={() => setConfirming(false)} />
        ) : (
          <div className="flex flex-wrap items-center gap-2">
            <Button type="submit" size="sm" disabled={saving}>
              {saving ? "Saving" : isNew ? "Create node" : "Save changes"}
            </Button>
            <Button type="button" variant="outline" size="sm" onClick={onClose}>
              {isNew ? "Cancel" : "Close"}
            </Button>
            {node && !reported && (
              <Button type="button" variant="outline" size="sm" className="ml-auto" onClick={() => setConfirming(true)}>
                <Trash2 aria-hidden /> Delete
              </Button>
            )}
            {node && reported && (
              <span className="ml-auto text-[0.75rem] text-ink-3">Reported nodes stay while their source reports them</span>
            )}
          </div>
        )
      }
    >
      {general && (
        <p role="alert" className="border border-blaze bg-blaze-wash p-3 text-sm font-semibold text-blaze">
          {general}
        </p>
      )}
      {node && <NodeOps node={node} tick={tick} onChanged={() => onRefresh?.()} onNotice={onNotice} />}
      {node && <NodeChecks node={node.id} tick={tick} />}
      {node && <StorageLine node={node.id} tick={tick} />}
      {node && <BoundTo node={node} onNotice={onNotice} onChanged={() => onRefresh?.()} />}
      {node && canWrite && (
        <button
          type="button"
          aria-expanded={editOpen}
          aria-controls="node-editor"
          onClick={() => setToggled(!editOpen)}
          className="flex w-full items-center gap-1.5 border-y border-rule py-2 text-left text-[0.8125rem] font-semibold hover:bg-sunk"
        >
          {editOpen ? <ChevronDown className="size-3.5" aria-hidden /> : <ChevronRight className="size-3.5" aria-hidden />}
          Edit node
        </button>
      )}
      <ReadOnlyProvider value={!canWrite}>
      {!canWrite && <ReadOnlyNote className="mb-3" />}
      <fieldset className="m-0 min-w-0 border-0 p-0">
      <div id="node-editor" hidden={!editOpen} className="space-y-5">
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-1 xl:grid-cols-2">
        {isNew && (
          <Field id="n-id" label="Id" hint="Lowercase letters, digits, '.', '-' or '_'; fixed once created" error={e.id}>
            {(a) => <Input {...a} value={d.id} onChange={(ev) => set("id", ev.target.value)} placeholder="ups" autoComplete="off" spellCheck={false} />}
          </Field>
        )}
        <Field
          id="n-name"
          label="Name"
          hint={reported ? `Set by ${node?.source || "its source"}` : isNew ? "The id when left empty" : undefined}
          error={e.name}
        >
          {(a) => (
            <Input
              {...a}
              value={d.name}
              onChange={(ev) => set("name", ev.target.value)}
              readOnly={reported}
              className={cn(reported && "bg-sunk text-ink-2 hover:border-rule-strong")}
              autoComplete="off"
              spellCheck={false}
            />
          )}
        </Field>
        <Field id="n-kind" label="Kind" error={e.kind}>
          {(a) => (
            <Select {...a} value={d.kind} onChange={(ev) => set("kind", ev.target.value as Kind)}>
              {d.kind === "" && <option value="">Not set</option>}
              {KINDS.map((k) => (
                <option key={k} value={k}>
                  {k}
                </option>
              ))}
            </Select>
          )}
        </Field>
        <Field id="n-address" label="Address" error={e.address} className={cn(!isNew && "sm:col-span-2 lg:col-span-1 xl:col-span-2")}>
          {(a) => (
            <Input
              {...a}
              value={d.address}
              onChange={(ev) => set("address", ev.target.value)}
              placeholder={isNew ? "198.51.100.50" : undefined}
              autoComplete="off"
              spellCheck={false}
            />
          )}
        </Field>
      </div>
      <Field id="n-doc" label="Vault note" hint="Path relative to the vault, ending in .md" error={e.doc}>
        {(a) => (
          <Input
            {...a}
            value={d.doc}
            onChange={(ev) => set("doc", ev.target.value)}
            placeholder={isNew ? "ops-notes/UPS monitoring.md" : undefined}
            autoComplete="off"
            spellCheck={false}
          />
        )}
      </Field>
      <Field id="n-tags" label="Tags" hint="Separated by commas, for example path:lan, probe:none" error={e.tags}>
        {(a) => <Input {...a} value={d.tags} onChange={(ev) => set("tags", ev.target.value)} autoComplete="off" spellCheck={false} />}
      </Field>

      {node && canWrite && deps}
      </div>
      </fieldset>
      </ReadOnlyProvider>
      {node && !canWrite && deps}
    </PanelShell>
  )
}

function LinkList({
  title,
  empty,
  links,
  other,
  onSelect,
  reverse = false,
}: {
  title: string
  empty: string
  links: MapLink[]
  other: (l: MapLink) => string
  onSelect: (s: Sel) => void
  reverse?: boolean
}) {
  return (
    <div className="mt-2">
      <p className="text-[0.75rem] font-semibold text-ink-2">{title}</p>
      {links.length === 0 ? (
        <p className="text-[0.8125rem] text-ink-3">{empty}</p>
      ) : (
        <ul className="mt-1 border-y border-rule">
          {links.map((l) => (
            <li key={l.id} className="border-b border-rule last:border-b-0">
              <button
                type="button"
                onClick={() => onSelect({ kind: "link", id: l.id })}
                className="flex w-full items-center gap-2 py-1.5 text-left text-[0.8125rem] hover:bg-sunk"
              >
                <svg width="22" height="8" aria-hidden className="shrink-0">
                  <line x1="1" y1="4" x2="21" y2="4" className="map-link" data-passes={l.failurePasses} style={{ strokeDasharray: LINK_DASH[l.type] }} />
                </svg>
                {reverse ? (
                  <>
                    <span className="min-w-0 truncate font-mono font-medium">{other(l)}</span>
                    <span className="shrink-0 text-ink-2">{LINK_VERB[l.type]} this</span>
                  </>
                ) : (
                  <>
                    <span className="shrink-0 text-ink-2">{LINK_VERB[l.type]}</span>
                    <span className="min-w-0 truncate font-mono font-medium">{other(l)}</span>
                  </>
                )}
                {!l.failurePasses && <span className="ml-auto shrink-0 text-[0.75rem] text-ink-3">no folding</span>}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

type LinkDraft = { from: string; to: string; type: LinkType; failurePasses: boolean; note: string }

function LinkPanel({
  link,
  preset,
  nodes,
  links,
  onClose,
  onNotice,
  onDone,
}: {
  link: MapLink | null
  preset: { from: string; to: string } | null
  nodes: MapNode[]
  links: MapLink[]
  onClose: () => void
  onNotice: (n: Notice) => void
  onDone: (id: number | null) => void
}) {
  // A viewer reads the link: inputs disabled, nothing saves.
  const ro = !useCanWrite()
  const [d, setD] = useState<LinkDraft>(() =>
    link
      ? { from: link.from, to: link.to, type: link.type, failurePasses: link.failurePasses, note: link.note }
      : { from: preset?.from ?? "", to: preset?.to ?? "", type: "runs_on", failurePasses: true, note: "" },
  )
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [general, setGeneral] = useState("")
  const [saving, setSaving] = useState(false)
  const [confirming, setConfirming] = useState(false)
  const set = <K extends keyof LinkDraft>(k: K, v: LinkDraft[K]) => setD((x) => ({ ...x, [k]: v }))
  const isNew = link === null
  const sortedNodes = useMemo(() => [...nodes].sort((a, b) => a.name.localeCompare(b.name)), [nodes])
  const nameOf = (id: string) => nodes.find((n) => n.id === id)?.name ?? id

  function fail(msg: string, what: string) {
    const f = fieldOfMapError(msg, true)
    if (f) {
      setErrors({ [f]: msg })
      window.setTimeout(() => document.getElementById(`l-${f}`)?.focus(), 0)
    } else setGeneral(msg)
    onNotice({ kind: "error", text: `${what}: ${msg}` })
  }

  async function save(e: React.FormEvent) {
    e.preventDefault()
    setErrors({})
    setGeneral("")
    let res
    if (isNew) {
      setSaving(true)
      res = await call("POST", "/api/map/links", { from: d.from, to: d.to, type: d.type, failurePasses: d.failurePasses, note: d.note })
    } else {
      const body: Record<string, unknown> = {}
      if (d.from !== link.from) body.from = d.from
      if (d.to !== link.to) body.to = d.to
      if (d.type !== link.type) body.type = d.type
      if (d.failurePasses !== link.failurePasses || d.type !== link.type) body.failurePasses = d.failurePasses
      if (d.note !== link.note) body.note = d.note
      if (Object.keys(body).length === 0) {
        onNotice({ kind: "ok", text: "Nothing to save: no field changed." })
        return
      }
      setSaving(true)
      res = await call("PATCH", `/api/map/links/${link.id}`, body)
    }
    setSaving(false)
    if (res.ok) {
      const saved = res.body as MapLink
      onNotice({ kind: "ok", text: `Link ${isNew ? "created" : "saved"}: ${nameOf(saved.from)} ${LINK_VERB[saved.type]} ${nameOf(saved.to)}.` })
      onDone(saved.id)
    } else fail(errorText(res), "Not saved")
  }

  async function remove() {
    if (!link) return
    setSaving(true)
    const res = await call("DELETE", `/api/map/links/${link.id}`)
    setSaving(false)
    if (res.ok) {
      onNotice({ kind: "ok", text: `Link deleted: ${nameOf(link.from)} no longer ${LINK_VERB[link.type]} ${nameOf(link.to)}.` })
      onDone(null)
    } else {
      setConfirming(false)
      fail(errorText(res), "Not deleted")
    }
  }

  const e = errors
  const from = d.from ? nameOf(d.from) : "the dependant"
  const to = d.to ? nameOf(d.to) : "its parent"

  const pickable = useMemo(() => {
    // The parent of a node is what it runs on, taken from the runs_on links.
    const parent = new Map<string, string>()
    for (const l of links) if (l.type === "runs_on" && !parent.has(l.from)) parent.set(l.from, l.to)
    return pickNodes(sortedNodes.map((n) => ({ id: n.id, name: n.name, kind: n.kind || undefined, parent: parent.get(n.id), state: n.state })))
  }, [sortedNodes, links])

  return (
    <PanelShell
      label="link panel"
      title={
        isNew ? (
          "New link"
        ) : (
          <>
            <span className="font-mono">{nameOf(link.from)}</span> <span className="font-normal text-ink-2">{LINK_VERB[link.type]}</span>{" "}
            <span className="font-mono">{nameOf(link.to)}</span>
          </>
        )
      }
      sub={
        link && (
          <p className="mt-0.5 text-[0.75rem] text-ink-3">
            <span className="font-mono">link {link.id}</span> · {link.origin === "import" ? "from the import" : link.origin === "agent" ? "from the agent manifest" : "added on the map"}
          </p>
        )
      }
      onClose={onClose}
      onSubmit={save}
      footer={
        ro ? (
          <Button type="button" variant="outline" size="sm" onClick={onClose}>
            Close
          </Button>
        ) : confirming && link ? (
          <ConfirmDelete what="this link" verb="Delete link" busy={saving} onDelete={remove} onKeep={() => setConfirming(false)} />
        ) : (
          <div className="flex flex-wrap items-center gap-2">
            <Button type="submit" size="sm" disabled={saving}>
              {saving ? "Saving" : isNew ? "Create link" : "Save changes"}
            </Button>
            <Button type="button" variant="outline" size="sm" onClick={onClose}>
              {isNew ? "Cancel" : "Close"}
            </Button>
            {link && (
              <Button type="button" variant="outline" size="sm" className="ml-auto" onClick={() => setConfirming(true)}>
                <Trash2 aria-hidden /> Delete
              </Button>
            )}
          </div>
        )
      }
    >
      <ReadOnlyProvider value={ro}>
      {ro && <ReadOnlyNote />}
      <fieldset className="m-0 min-w-0 space-y-5 border-0 p-0">
      {general && (
        <p role="alert" className="border border-blaze bg-blaze-wash p-3 text-sm font-semibold text-blaze">
          {general}
        </p>
      )}
      {link?.origin === "import" && (
        <p className="text-[0.8125rem] text-ink-2">Edits stay: a later import does not change or bring back an imported link.</p>
      )}
      <div className="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-x-2 gap-y-3">
        <Field id="l-from" label="Depends (child)" error={e.from}>
          {(a) => (
            <Picker
              id={a.id}
              mode="node"
              nodes={pickable}
              value={d.from ? { node: d.from } : null}
              onChange={(v) => set("from", v?.node ?? "")}
              placeholder="Choose a node"
              describedBy={a["aria-describedby"]}
              invalid={a["aria-invalid"]}
            />
          )}
        </Field>
        {!ro && (
          <Button
            type="button"
            variant="outline"
            size="icon"
            className={cn(e.from && "self-center")}
            aria-label="Swap the two nodes"
            title="Swap the two nodes"
            onClick={() => setD((x) => ({ ...x, from: x.to, to: x.from }))}
          >
            <ArrowLeftRight aria-hidden />
          </Button>
        )}
        <Field id="l-to" label="On (parent)" error={e.to} className="col-span-2">
          {(a) => (
            <Picker
              id={a.id}
              mode="node"
              nodes={pickable}
              value={d.to ? { node: d.to } : null}
              onChange={(v) => set("to", v?.node ?? "")}
              placeholder="Choose a node"
              describedBy={a["aria-describedby"]}
              invalid={a["aria-invalid"]}
            />
          )}
        </Field>
      </div>
      <Field id="l-type" label="Type" error={e.type}>
        {(a) => (
          <Select
            {...a}
            value={d.type}
            onChange={(ev) => {
              const t = ev.target.value as LinkType
              setD((x) => ({ ...x, type: t, failurePasses: defaultPasses(t) }))
            }}
          >
            {LINK_TYPES.map((t) => (
              <option key={t} value={t}>
                {LINK_LABEL[t]} ({t})
              </option>
            ))}
          </Select>
        )}
      </Field>
      <p className="-mt-3 text-[0.8125rem] text-ink-2">
        Reads: <span className="font-mono text-ink">{from}</span> {LINK_VERB[d.type]} <span className="font-mono text-ink">{to}</span>.
      </p>
      <div>
        <div className="flex items-center gap-2">
          <Switch
            id="l-failurePasses"
            checked={d.failurePasses}
            onCheckedChange={(v) => set("failurePasses", v)}
            aria-labelledby="l-fp-l"
            aria-describedby="l-fp-d"
            className="-ml-1.5"
          />
          <span id="l-fp-l" className="text-sm font-semibold">
            Failure passes
          </span>
          {d.failurePasses !== defaultPasses(d.type) && <span className="text-[0.75rem] text-ink-3">not the default for this type</span>}
        </div>
        <p id="l-fp-d" className="mt-1 text-[0.8125rem] text-ink-2">
          {d.failurePasses ? (
            <>
              When <span className="font-mono">{to}</span> is down, issues on <span className="font-mono">{from}</span> fold into its issue.
            </>
          ) : (
            <>
              Issues on <span className="font-mono">{from}</span> open on their own, whatever <span className="font-mono">{to}</span> does.
            </>
          )}
        </p>
        {e.failurePasses && <p className="mt-1 text-[0.8125rem] font-semibold text-blaze">{e.failurePasses}</p>}
      </div>
      <Field id="l-note" label="Note (optional)" error={e.note}>
        {(a) => <Input {...a} mono={false} value={d.note} onChange={(ev) => set("note", ev.target.value)} maxLength={1000} autoComplete="off" />}
      </Field>
      </fieldset>
      </ReadOnlyProvider>
    </PanelShell>
  )
}
