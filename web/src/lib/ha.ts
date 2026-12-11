import type { Field, FormValues } from "@/lib/integrations"

// Home Assistant entity picker model. Mirrors POST /api/integrations/catalog
// for the home_assistant type (internal/integrations/homeassistant). The
// selection rules here must give the same answer as selection.go; both run
// the cases in internal/integrations/homeassistant/testdata.

export const WIDGET = "ha-selection"

export type HAArea = { id: string; name: string }

export type HADevice = {
  id: string
  ext: string
  name: string
  area?: string
  manufacturer?: string
  model?: string
  platform?: string
  kind: string
  via?: string
  agent?: boolean
}

export type HAEntity = {
  id: string
  domain: string
  platform?: string
  area?: string
  device?: string
  deviceClass?: string
  hidden?: boolean
  disabled?: boolean
  agent?: boolean
  ext: string
  name: string
  unit?: string
  state?: string
  kind: string
}

export type HACatalog = { version: string; fallback?: string; limit: number; areas: HAArea[]; devices: HADevice[]; entities: HAEntity[] }

export type Suggestion = { ext: string; name: string; kind?: string; node?: string; match: string; auto: boolean }

export type CatalogAnswer = { data: HACatalog; nodes: Suggestion[]; durationMs: number }

export type Rule = {
  domain?: string[]
  platform?: string[]
  area?: string[]
  device?: string[]
  device_class?: string[]
  entity_id?: string[]
}

export type Override = { node?: string; key?: string; name?: string; unit?: string; kind?: string; availability?: boolean }

export type Selection = {
  include: Rule[]
  exclude: Rule[]
  entities: string[]
  skip: string[]
  hidden: boolean
  map: Record<string, Override>
}

export const RULE_KEYS = ["domain", "platform", "area", "device", "device_class", "entity_id"] as const

export const emptySelection = (): Selection => ({ include: [], exclude: [], entities: [], skip: [], hidden: false, map: {} })

export function hasPicker(fields: Field[]): boolean {
  return fields.some((f) => f.widget === WIDGET)
}

const list = (v: unknown): string[] => (typeof v === "string" ? [v] : Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [])

function rules(v: unknown): Rule[] {
  const arr = Array.isArray(v) ? v : v && typeof v === "object" ? [v] : []
  return arr
    .filter((r): r is Record<string, unknown> => !!r && typeof r === "object")
    .map((r) => {
      const out: Rule = {}
      for (const k of RULE_KEYS) if (k in r) out[k] = list(r[k])
      return out
    })
}

export function selectionFromConfig(cfg: Record<string, unknown>): Selection {
  const map: Record<string, Override> = {}
  const m = cfg.map
  if (m && typeof m === "object" && !Array.isArray(m)) for (const [k, v] of Object.entries(m)) if (v && typeof v === "object") map[k] = v as Override
  return {
    include: rules(cfg.include),
    exclude: rules(cfg.exclude),
    entities: list(cfg.entities),
    skip: list(cfg.skip),
    hidden: cfg.include_hidden === true,
    map,
  }
}

// The selection as form values: JSON text per object field, so the generic
// buildConfig sends it like any other field.
export function selectionToValues(sel: Selection): FormValues {
  const json = (v: unknown[] | Record<string, unknown>) => ((Array.isArray(v) ? v.length : Object.keys(v).length) ? JSON.stringify(v, null, 2) : "")
  const map: Record<string, Override> = {}
  for (const [k, o] of Object.entries(sel.map)) {
    const clean = Object.fromEntries(Object.entries(o).filter(([, v]) => v !== "" && v !== undefined && v !== false)) as Override
    if (Object.keys(clean).length) map[k] = clean
  }
  return {
    include: json(sel.include),
    exclude: json(sel.exclude),
    entities: json([...sel.entities].sort()),
    skip: json([...sel.skip].sort()),
    map: json(map),
    include_hidden: sel.hidden,
  }
}

export function selectionFromValues(values: FormValues): Selection {
  const parse = (k: string) => {
    const v = values[k]
    if (typeof v !== "string" || !v.trim()) return undefined
    try {
      return JSON.parse(v) as unknown
    } catch {
      return undefined
    }
  }
  return selectionFromConfig({
    include: parse("include"),
    exclude: parse("exclude"),
    entities: parse("entities"),
    skip: parse("skip"),
    map: parse("map"),
    include_hidden: values.include_hidden === true,
  })
}

// glob matches * and ? like Go's path.Match on entity ids.
export function glob(pattern: string, s: string): boolean {
  const re = pattern
    .toLowerCase()
    .replace(/[.+^${}()|[\]\\]/g, "\\$&")
    .replace(/\*/g, ".*")
    .replace(/\?/g, ".")
  return new RegExp(`^${re}$`).test(s.toLowerCase())
}

const anyEq = (vals: string[], v?: string) => !!v && vals.some((x) => x.toLowerCase() === v.toLowerCase())

export type Entry = Pick<HAEntity, "id" | "domain" | "platform" | "area" | "device" | "deviceClass" | "hidden" | "disabled" | "agent"> & {
  areaName?: string
}

export function ruleMatches(r: Rule, e: Entry): boolean {
  if (r.domain?.length && !anyEq(r.domain, e.domain)) return false
  if (r.platform?.length && !anyEq(r.platform, e.platform)) return false
  if (r.area?.length && (!e.area || !(anyEq(r.area, e.area) || anyEq(r.area, e.areaName)))) return false
  if (r.device?.length && !anyEq(r.device, e.device)) return false
  if (r.device_class?.length && !anyEq(r.device_class, e.deviceClass)) return false
  if (r.entity_id?.length && !r.entity_id.some((g) => glob(g, e.id))) return false
  return true
}

// isSelected follows selection.go: agent never, skip never, picks always,
// exclude never, hidden only on request, then include.
export function isSelected(e: Entry, sel: Selection): boolean {
  if (e.agent || sel.skip.includes(e.id)) return false
  if (sel.entities.includes(e.id)) return true
  if (sel.exclude.some((r) => ruleMatches(r, e))) return false
  if ((e.hidden || e.disabled) && !sel.hidden) return false
  return sel.include.some((r) => ruleMatches(r, e))
}

export function entryOf(e: HAEntity, areas: Map<string, string>): Entry {
  return { ...e, areaName: e.area ? areas.get(e.area) : undefined }
}

// toggle picks or leaves out one entity, keeping the rules as they are.
export function toggle(sel: Selection, e: Entry): Selection {
  const on = isSelected(e, sel)
  const next: Selection = { ...sel, entities: sel.entities.filter((x) => x !== e.id), skip: sel.skip.filter((x) => x !== e.id) }
  if (on) {
    if (isSelected(e, next)) next.skip = [...next.skip, e.id]
  } else if (!isSelected(e, next)) next.entities = [...next.entities, e.id]
  return next
}

export type Filters = {
  q: string
  domains: string[]
  area: string
  deviceClass: string
  selectedOnly: boolean
  showHidden: boolean
}

export const emptyFilters = (): Filters => ({ q: "", domains: [], area: "", deviceClass: "", selectedOnly: false, showHidden: false })

export function visible(e: HAEntity, f: Filters, sel: Selection, areas: Map<string, string>): boolean {
  if ((e.hidden || e.disabled) && !f.showHidden) return false
  if (f.domains.length && !f.domains.includes(e.domain)) return false
  if (f.area && e.area !== f.area) return false
  if (f.deviceClass && e.deviceClass !== f.deviceClass) return false
  const q = f.q.trim().toLowerCase()
  if (q && !e.id.toLowerCase().includes(q) && !e.name.toLowerCase().includes(q)) return false
  if (f.selectedOnly && !isSelected(entryOf(e, areas), sel)) return false
  return true
}

// ruleFromFilters turns the filters into a rule; the search becomes an
// entity id glob. Null when no filter is set.
export function ruleFromFilters(f: Filters): Rule | null {
  const r: Rule = {}
  if (f.domains.length) r.domain = [...f.domains]
  if (f.area) r.area = [f.area]
  if (f.deviceClass) r.device_class = [f.deviceClass]
  const q = f.q.trim().toLowerCase()
  if (q && /^[a-z0-9_.*?]+$/.test(q)) r.entity_id = [q.includes("*") || q.includes("?") ? q : `*${q}*`]
  return Object.keys(r).length ? r : null
}

export function ruleLabel(r: Rule, cat?: HACatalog): string {
  const parts: string[] = []
  const name = (k: string, v: string) => {
    if (k === "area") return cat?.areas.find((a) => a.id === v)?.name ?? v
    if (k === "device") return cat?.devices.find((d) => d.id === v)?.name ?? v
    return v
  }
  const labels: Record<string, string> = { domain: "domain", platform: "integration", area: "area", device: "device", device_class: "class", entity_id: "id" }
  for (const k of RULE_KEYS) {
    const vals = r[k]
    if (vals?.length) parts.push(`${labels[k]} ${vals.map((v) => name(k, v)).join(" or ")}`)
  }
  return parts.join(", ")
}

export function sameRule(a: Rule, b: Rule): boolean {
  return RULE_KEYS.every((k) => JSON.stringify([...(a[k] ?? [])].sort()) === JSON.stringify([...(b[k] ?? [])].sort()))
}

// Target is where a selected entity goes.
export type Target = { node: string; why: "override" | "device" | "default" | "instance"; match?: string; auto: boolean }

export function targetOf(e: HAEntity, sel: Selection, sugg: Map<string, Suggestion>, defaultNode: string, devices: Map<string, HADevice>): Target {
  const o = sel.map[e.id]
  if (o?.node) return { node: o.node, why: "override", auto: true }
  if (e.device && devices.has(e.device) && !devices.get(e.device)?.agent) {
    const s = sugg.get(`device:${e.device}`)
    return { node: s?.node ?? "", why: "device", match: s?.match, auto: s?.auto ?? false }
  }
  if (defaultNode) return { node: defaultNode, why: "default", auto: true }
  const s = sugg.get("hass")
  return { node: s?.node ?? "home-assistant", why: "instance", match: s?.match, auto: s?.auto ?? false }
}

export const itemKey = (e: HAEntity, sel: Selection) => `ha/${sel.map[e.id]?.key || e.id}`

// matchText says what happens to a target node, in words.
export function matchText(t: Target): string {
  if (t.why === "override") return "chosen here"
  if (t.why === "default") return "node for entities without a device"
  switch (t.match) {
    case "bound":
      return t.why === "instance" ? "this Home Assistant's node" : "bound to this node"
    case "ignored":
      return "ignored in the inbox"
    case "name":
      return "same name as a map node, waits in the inbox"
    case "address":
      return "same address as a map node, waits in the inbox"
    case "nodeid":
      return "existing node"
  }
  return t.auto ? "new node, added to the map" : "new node, waits in the inbox"
}

export type Summary = { entities: number; nodes: number; inbox: number; fresh: number; existing: number; over: boolean }

export function summarize(cat: HACatalog, sel: Selection, sugg: Map<string, Suggestion>, defaultNode: string): Summary {
  const areas = new Map(cat.areas.map((a) => [a.id, a.name]))
  const devices = new Map(cat.devices.map((d) => [d.id, d]))
  const nodes = new Map<string, Target>()
  let n = 0
  for (const e of cat.entities) {
    if (!isSelected(entryOf(e, areas), sel)) continue
    n++
    const t = targetOf(e, sel, sugg, defaultNode, devices)
    nodes.set(t.node, t)
  }
  let inbox = 0
  let fresh = 0
  let existing = 0
  for (const t of nodes.values()) {
    if (t.match === "name" || t.match === "address" || (t.match === "new" && !t.auto)) inbox++
    else if (t.match === "new") fresh++
    else existing++
  }
  return { entities: n, nodes: nodes.size, inbox, fresh, existing, over: n > cat.limit }
}

// selectionLine describes a saved selection without the catalogue.
export function selectionLine(sel: Selection): string {
  const n = (k: number, one: string, many: string) => `${k} ${k === 1 ? one : many}`
  const parts: string[] = []
  if (sel.include.length) parts.push(n(sel.include.length, "include rule", "include rules"))
  if (sel.exclude.length) parts.push(n(sel.exclude.length, "exclude rule", "exclude rules"))
  if (sel.entities.length) parts.push(n(sel.entities.length, "picked entity", "picked entities"))
  if (sel.skip.length) parts.push(n(sel.skip.length, "left out", "left out"))
  return parts.length ? parts.join(", ") : "No entity chosen yet"
}
