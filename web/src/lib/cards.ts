// Settings of the dashboard card types that read history or the map: how
// stored settings (any JSON object) become typed settings with defaults.
// Each reader accepts {} and ignores keys it does not know, so a layout
// saved by a newer version still draws.
import type { CardSettings } from "@/lib/dashboard"
import { RANGES, SOURCES, type RangeId, type SourceChoice } from "@/lib/series"
import { decodeHl, encodeHl } from "@/lib/highlight"

const str = (v: unknown, max = 200): string => (typeof v === "string" ? v.trim().slice(0, max) : "")
const numOrNull = (v: unknown): number | null => (typeof v === "number" && Number.isFinite(v) ? v : null)
const strList = (v: unknown, max: number): string[] => {
  if (!Array.isArray(v)) return []
  const out: string[] = []
  for (const x of v) {
    const s = str(x)
    if (s && !out.includes(s)) out.push(s)
    if (out.length === max) break
  }
  return out
}

// ---------------------------------------------------------------- hosts

export type SparkMetric = "cpu" | "mem" | "disk"
export const SPARK_METRICS: { id: SparkMetric; label: string; key: string }[] = [
  { id: "cpu", label: "CPU", key: "cpu_usage" },
  { id: "mem", label: "Memory", key: "memory_used" },
  { id: "disk", label: "Disk /", key: "fs_usage/root" },
]
export type SparkRange = "1h" | "24h"

export type HostsSettings = { title?: string; note: boolean; sparks: SparkMetric[]; sparkRange: SparkRange }

export function readHosts(raw: CardSettings, title?: string): HostsSettings {
  const sparks = Array.isArray(raw.sparks)
    ? SPARK_METRICS.map((m) => m.id).filter((id) => (raw.sparks as unknown[]).includes(id))
    : (["cpu"] as SparkMetric[])
  return { title, note: raw.note !== false, sparks, sparkRange: raw.sparkRange === "1h" ? "1h" : "24h" }
}

// ---------------------------------------------------------------- gauge

export type GaugeItem = {
  // node is the id of the node the gauge reads; each gauge has its own.
  node: string
  key: string
  // label overrides the item's name under the dial.
  label: string
  // unit overrides the item's unit; min and max the dial's span; warn and
  // crit the levels. null takes them from the item and its rules.
  unit: string
  min: number | null
  max: number | null
  warn: number | null
  crit: number | null
}

export type GaugeSettings = { title?: string; gauges: GaugeItem[] }

// readGaugeItem reads one stored gauge; cardNode is the node of older
// layouts, which named one node for the whole card.
export function readGaugeItem(raw: unknown, cardNode: string): GaugeItem | null {
  if (!raw || typeof raw !== "object") return null
  const o = raw as Record<string, unknown>
  const key = str(o.key)
  if (!key) return null
  return {
    node: str(o.node) || cardNode,
    key,
    label: str(o.label, 40),
    unit: str(o.unit, 12),
    min: numOrNull(o.min),
    max: numOrNull(o.max),
    warn: numOrNull(o.warn),
    crit: numOrNull(o.crit),
  }
}

export function readGauge(raw: CardSettings, title?: string): GaugeSettings {
  const list = Array.isArray(raw.gauges) ? raw.gauges : typeof raw.key === "string" ? [{ key: raw.key }] : []
  const cardNode = str(raw.node)
  const gauges: GaugeItem[] = []
  for (const g of list) {
    const it = readGaugeItem(g, cardNode)
    if (it && !gauges.some((x) => x.node === it.node && x.key === it.key)) gauges.push(it)
  }
  return { title, gauges }
}

// writeGauge stores the gauges with their node on each and no card-level node.
export function writeGauge(s: GaugeSettings): CardSettings {
  const out: CardSettings = { gauges: s.gauges.map((g) => ({ ...g })) }
  if (s.title) out.title = s.title
  return out
}

export const newGaugeItem = (node: string, key: string): GaugeItem => ({ node, key, label: "", unit: "", min: null, max: null, warn: null, crit: null })

// gaugeNodes lists the distinct nodes of the gauges, in gauge order.
export function gaugeNodes(s: GaugeSettings): string[] {
  const out: string[] = []
  for (const g of s.gauges) if (g.node && !out.includes(g.node)) out.push(g.node)
  return out
}

export function gaugeTitle(s: GaugeSettings, nameOf: (id: string) => string): string {
  if (s.title) return s.title
  const nodes = gaugeNodes(s)
  return nodes.length === 1 ? nameOf(nodes[0]) : "Gauges"
}

// gaugeCount is the card header's count text; hidden is how many gauges do
// not fit the card.
export function gaugeCount(s: GaugeSettings, kindOf: (id: string) => string, hidden: number): string {
  const nodes = gaugeNodes(s)
  if (nodes.length === 0) return ""
  const base = nodes.length === 1 ? `${kindOf(nodes[0]) || "node"}, now` : `${nodes.length} nodes, now`
  return hidden > 0 ? `${base}, ${hidden} not shown` : base
}

export function moveGauge<T>(list: T[], from: number, to: number): T[] {
  if (from === to || from < 0 || from >= list.length) return list
  const out = list.slice()
  const [x] = out.splice(from, 1)
  out.splice(Math.max(0, Math.min(out.length, to)), 0, x)
  return out
}

// ---------------------------------------------------------------- time series

export const MAX_LINES = 6

export type SeriesSettings = {
  title?: string
  key: string
  nodes: string[]
  // ink is the node drawn in ink; the others are grey. Empty is the first.
  ink: string
  range: RangeId
  source: SourceChoice
  // limit draws the level of the rule that selects the item.
  limit: boolean
  // yMin and yMax fix the value axis; null follows the data.
  yMin: number | null
  yMax: number | null
}

// fixedAxis reads the optional fixed bounds of the value axis; a pair where
// the minimum is not below the maximum is dropped.
export function fixedAxis(raw: CardSettings): { yMin: number | null; yMax: number | null } {
  const yMin = numOrNull(raw.yMin)
  const yMax = numOrNull(raw.yMax)
  return yMin !== null && yMax !== null && yMin >= yMax ? { yMin: null, yMax: null } : { yMin, yMax }
}

export function readSeries(raw: CardSettings, title?: string): SeriesSettings {
  const nodes = strList(raw.nodes, MAX_LINES)
  const ink = str(raw.ink)
  return {
    title,
    key: str(raw.key),
    nodes,
    ink: nodes.includes(ink) ? ink : (nodes[0] ?? ""),
    range: RANGES.some((r) => r.id === raw.range) ? (raw.range as RangeId) : "24h",
    source: SOURCES.includes(raw.source as SourceChoice) ? (raw.source as SourceChoice) : "auto",
    limit: raw.limit !== false,
    ...fixedAxis(raw),
  }
}

// ---------------------------------------------------------------- mini map

export type MinimapSettings = {
  title?: string
  // root shows that node and everything that runs on it, is powered by it
  // or reaches the network through it; empty shows the whole map.
  root: string
  // hl is a highlight in the map's hash form ("issues", "down,chain").
  hl: string
}

export function readMinimap(raw: CardSettings, title?: string): MinimapSettings {
  return { title, root: str(raw.root), hl: encodeHl(decodeHl(str(raw.hl, 400))) }
}
