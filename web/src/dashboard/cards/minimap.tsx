import { useEffect, useMemo, useRef, useState, type CSSProperties } from "react"
import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { readMinimap, type MinimapSettings } from "@/lib/cards"
import { PRESETS, decodeHl, encodeHl, presetCounts, shade, type PresetId } from "@/lib/highlight"
import type { MapData } from "@/lib/map"
import type { MaintWindow } from "@/lib/maintenance"
import { bestCols, bounds, crop, gridLayout, linkPath, maintIds, nodeHref, type Box } from "@/lib/minimap"
import { buildView, layoutGraph, viewStrength } from "@/lib/stacks"
import { CardPlate } from "@/dashboard/plate"
import { FieldLabel } from "@/dashboard/pickers"
import { Picker, pickNodes, usePickCatalog } from "@/components/picker"
import { Select } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { customTitle, type CardType, type DashboardData } from "@/dashboard/registry"

// Mini map: a read-only, cropped view of the map (one node and what runs
// on it, or the whole estate) with every compose stack folded. Signs are
// compact: the state lozenge, the name and the open issue count. A
// highlight from the map's presets dims what does not match, as on the map.
// A sign is a link that opens the full map at that node.

const SIGN_W = 150
const SIGN_H = 30

function useSize<T extends HTMLElement>() {
  const ref = useRef<T>(null)
  const [size, setSize] = useState({ w: 0, h: 0 })
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const ro = new ResizeObserver(([e]) => setSize({ w: Math.round(e.contentRect.width), h: Math.round(e.contentRect.height) }))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  return { ref, ...size }
}

function useMap(tick: number) {
  return useJSON<MapData>("/api/map", tick)
}

function MinimapView({ settings, data, headingId }: { settings: MinimapSettings; data: DashboardData; headingId: string }) {
  const map = useMap(data.tick)
  const maint = useJSON<MaintWindow[]>("/api/maintenance?active=1", data.tick)
  const cropped = useMemo(() => (map.data ? crop(map.data, settings.root) : null), [map.data, settings.root])
  const view = useMemo(() => (cropped ? buildView(cropped, new Set()) : null), [cropped])
  const graph = useMemo(() => {
    if (!view) return null
    const g = layoutGraph(view)
    return { ...g, nodes: g.nodes.map((n) => ({ ...n, w: SIGN_W, h: SIGN_H })) }
  }, [view])
  const { ref, w: boxW, h: boxH } = useSize<HTMLDivElement>()
  const aspect = boxW > 0 && boxH > 0 ? boxW / boxH : 1.4
  const at = useMemo(() => {
    if (!graph || !view) return null
    const g = { nodes: graph.nodes.map((n) => ({ id: n.id, name: view.nodes.find((v) => v.node.id === n.id)?.node.name ?? n.id })), links: graph.links }
    return gridLayout(g, bestCols(g, aspect, SIGN_W, SIGN_H), SIGN_W, SIGN_H)
  }, [graph, view, aspect])
  const err = ""

  const hl = decodeHl(settings.hl)
  const ctx = useMemo(() => ({ maint: maintIds(maint.data, cropped?.nodes ?? []) }), [maint.data, cropped])
  const shading = cropped ? shade(hl, cropped, ctx) : null
  const rootNode = map.data?.nodes.find((n) => n.id === settings.root)
  const title = settings.title ?? "Map"
  const count = rootNode ? `${rootNode.name} and below` : settings.root ? `${settings.root} is not on the map` : "whole estate"
  const top = view?.nodes.filter((v) => !v.parent) ?? []
  const boxes = new Map<string, Box>()
  if (at) for (const v of top) if (at[v.node.id]) boxes.set(v.node.id, { ...at[v.node.id], w: SIGN_W, h: SIGN_H })
  const box = bounds([...boxes.values()])
  const down = top.filter((v) => v.node.state === "down").length
  const lit = shading?.on ? top.filter((v) => viewStrength(v, shading.node, shading.lit).lit).length : 0
  const words = `Map of ${count}: ${top.length} ${top.length === 1 ? "node" : "nodes"}${down ? `, ${down} down` : ""}${shading?.on ? `, ${lit} highlighted` : ""}`

  return (
    <CardPlate headingId={headingId} title={title} count={count} link={{ href: `#/map${settings.root ? `/node/${encodeURIComponent(settings.root)}` : ""}${settings.hl ? `?hl=${settings.hl}` : ""}`, label: "Open map" }}>
      <div ref={ref} className="h-full min-h-36">
      {map.signedOut ? (
        <SignInAgain />
      ) : map.error || err ? (
        <p className="text-sm text-blaze">Could not draw the map: {map.error || err}</p>
      ) : !map.data || boxes.size === 0 ? (
        top.length === 0 && map.data ? (
          <p className="text-sm text-ink-2">The map is empty. Nodes appear as sources report them, or import a map on the Map screen.</p>
        ) : (
          <span aria-hidden className="skeleton h-full! min-h-16 w-full" />
        )
      ) : (
        <svg className="minimap" viewBox={`${box.x} ${box.y} ${box.w} ${box.h}`} preserveAspectRatio="xMidYMid meet" role="group" aria-label={words}>
          {graph!.links.map((l) => {
            const child = boxes.get(l.from)
            const parent = boxes.get(l.to)
            if (!child || !parent) return null
            const raw = view!.links.find((x) => `e${x.id}` === l.id)
            const s = Math.min(shading?.node.get(l.from) ?? 1, shading?.node.get(l.to) ?? 1)
            return <path key={l.id} d={linkPath(parent, child)} className="mm-link" data-pass={raw?.failurePasses ?? true} opacity={s < 1 ? s : undefined} />
          })}
          {top.map((v) => {
            const b = boxes.get(v.node.id)
            if (!b || !shading) return null
            const st = viewStrength(v, shading.node, shading.lit)
            const n = v.node
            const name = n.name.length > 17 ? `${n.name.slice(0, 16)}…` : n.name
            const label = `${n.name}, ${v.members ? "compose stack" : n.kind || "node"}, ${v.shown}${v.issues ? `, ${v.issues} open ${v.issues === 1 ? "issue" : "issues"}` : ""}. Open on the map`
            return (
              <a key={n.id} href={nodeHref(n.id, settings.hl)} className="mm-sign" data-state={v.shown} aria-label={label} style={st.strength < 1 ? ({ "--mm-strength": st.strength } as CSSProperties) : undefined}>
                <title>{label}</title>
                <rect className="mm-face" x={b.x} y={b.y} width={b.w} height={b.h} rx={2} />
                <rect className="mm-loz" x={b.x + 10} y={b.y + b.h / 2 - 4} width={8} height={8} transform={`rotate(45 ${b.x + 14} ${b.y + b.h / 2})`} />
                <text className="mm-name" x={b.x + 26} y={b.y + b.h / 2 + 4.5}>
                  {name}
                </text>
                {v.issues > 0 && (
                  <g className="mm-count" data-down={n.state === "down"}>
                    <rect x={b.x + b.w - 24} y={b.y + 6} width={18} height={18} rx={2} />
                    <text x={b.x + b.w - 15} y={b.y + 19} textAnchor="middle">
                      {v.issues > 9 ? "9+" : v.issues}
                    </text>
                  </g>
                )}
              </a>
            )
          })}
        </svg>
      )}
      </div>
    </CardPlate>
  )
}

// The presets offered in the editor: the ones that make sense on a card
// that is looked at rather than worked in.
const CARD_PRESETS: PresetId[] = ["issues", "down", "stale", "maint", "hosts", "vms", "containers", "stacks"]

function MinimapEditor({ idPrefix, settings, onChange, data }: { idPrefix: string; settings: MinimapSettings; onChange: (s: MinimapSettings) => void; data: DashboardData }) {
  const map = useMap(0)
  const { catalog, loading: catalogLoading, error: catalogError } = usePickCatalog(0)
  const hl = decodeHl(settings.hl)
  const counts = map.data ? presetCounts(map.data.nodes, { maint: new Set() }) : null
  const roots = useMemo(
    () => [...(map.data?.nodes ?? [])].filter((n) => n.kind !== "container").sort((a, b) => a.name.localeCompare(b.name)),
    [map.data],
  )
  void data
  const setHl = (next: typeof hl) => onChange({ ...settings, hl: encodeHl(next) })
  const only = hl.presets.length === 1 ? hl.presets[0] : hl.presets.length === 0 ? "none" : "mixed"
  return (
    <div className="space-y-4">
      <div>
        <FieldLabel htmlFor={`${idPrefix}-root`}>Show</FieldLabel>
        <Picker
          id={`${idPrefix}-root`}
          mode="node"
          none="The whole estate"
          loading={!map.data || catalogLoading}
          error={catalogError}
          catalog={catalog}
          value={settings.root ? { node: settings.root } : null}
          nodes={pickNodes(roots, catalog)}
          onChange={(v) => onChange({ ...settings, root: v?.node ?? "" })}
        />
        <p className="mt-1 text-[0.75rem] text-ink-3">A node and everything that runs on it, is powered by it or reaches the network through it.</p>
      </div>
      <div>
        <FieldLabel htmlFor={`${idPrefix}-hl`}>Highlight</FieldLabel>
        <Select id={`${idPrefix}-hl`} value={only === "mixed" ? "mixed" : only} onChange={(e) => setHl({ ...hl, presets: e.target.value === "none" ? [] : [e.target.value as PresetId] })}>
          <option value="none">None: every node at full strength</option>
          {only === "mixed" && <option value="mixed">{hl.presets.map((p) => PRESETS.find((x) => x.id === p)!.label).join(", ")}</option>}
          {CARD_PRESETS.map((p) => (
            <option key={p} value={p}>
              {PRESETS.find((x) => x.id === p)!.label}
              {counts ? ` (${counts[p]} now)` : ""}
            </option>
          ))}
        </Select>
        <p className="mt-1 text-[0.75rem] text-ink-3">What does not match drops to a quarter; down and stale nodes never go below half. Open map keeps the highlight.</p>
      </div>
      {hl.presets.length > 0 && (
        <div className="flex items-center justify-between gap-3 text-sm">
          <label htmlFor={`${idPrefix}-chain`}>
            <span className="block font-semibold">Also light what they run on</span>
            <span className="block text-xs text-ink-2">At half strength, up to the root</span>
          </label>
          <Switch id={`${idPrefix}-chain`} checked={hl.chain} onCheckedChange={(chain) => setHl({ ...hl, chain })} />
        </div>
      )}
    </div>
  )
}

export const minimapCard: CardType<MinimapSettings> = {
  type: "minimap",
  label: "Map",
  description: "A cropped, live view of the map",
  group: "Fleet",
  size: { initial: { w: 4, h: 5 }, min: { w: 4, h: 3 }, maxH: 16 },
  read: (raw) => readMinimap(raw, customTitle(raw)),
  title: (s) => s.title ?? "Map",
  summary: (s) => (s.root ? `${s.root} and below` : "whole estate"),
  Thumb: () => (
    <svg viewBox="0 0 72 48" aria-hidden className="thumb">
      <path d="M26 6h20v8H26zM8 32h20v8H8zM44 32h20v8H44z" />
      <path d="M36 14v6M18 32v-6h36v6" className="thumb-accent" />
    </svg>
  ),
  View: ({ settings, data, headingId }) => <MinimapView settings={settings} data={data} headingId={headingId} />,
  Editor: (p) => <MinimapEditor {...p} />,
}
