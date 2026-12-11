// Map node bindings, after docs/API.md "Map node bindings". A map node is
// bound to source entities (an agent host, an item, a systemd unit, a
// probe, a container, an integration object) and reads its state from them.

import { STATE_WORD, type NodeState } from "@/lib/map"

export type EntityItem = {
  id: string
  node: string
  key: string
  name: string
  unit?: string
  value: string
  seen?: string
}

export type Entity = {
  ref: string
  provider: string
  kind: string
  label: string
  group?: string
  state: NodeState
  detail?: string
  node?: string
  boundTo?: string[]
  // A systemd unit the agent has never reported: it lists only failed
  // units, so the unit reads unknown.
  notReported?: boolean
}

export type Binding = Entity & {
  items: EntityItem[]
  providerLabel: string
  missing: boolean
  stored: "node" | "source"
}

export type Suggestion = Entity & {
  node: string
  nodeName: string
  providerLabel: string
  reason: "id" | "name" | "inbox"
}

export type NodeBindings = { node: string; bindings: Binding[]; suggestions: Suggestion[] }

export type Group = { provider: string; label: string; entities: Entity[]; more: number }

export function bindingsURL(node: string): string {
  return `/api/map/nodes/${encodeURIComponent(node)}/bindings`
}

export function entitiesURL(q: string, limit = 8): string {
  const p = new URLSearchParams({ limit: String(limit) })
  if (q.trim()) p.set("q", q.trim())
  return `/api/bindings/entities?${p.toString()}`
}

// refsAfter is the reference list a PUT sends: the current one with ref
// added or removed, each once, order kept.
export function refsAfter(current: Binding[], add?: string, remove?: string): string[] {
  const out = current.map((b) => b.ref).filter((r) => r !== remove)
  if (add && !out.includes(add)) out.push(add)
  return out
}

// reasonText says why a suggestion is offered.
export function reasonText(s: Pick<Suggestion, "reason" | "providerLabel">): string {
  switch (s.reason) {
    case "inbox":
      return "Proposed by the integration's discovery inbox"
    case "id":
      return "Its name is this node's id"
    case "name":
      return "Its name is this node's name"
  }
}

// isNotReported is true for a unit the agent has never reported.
export function isNotReported(e: Pick<Entity, "state" | "notReported">): boolean {
  return e.notReported === true && e.state === "unknown"
}

// stateLabel is the word beside an entity: "not reported" for a unit the
// agent has never reported, else the state's own word.
export function stateLabel(e: Pick<Entity, "state" | "notReported">): string {
  return isNotReported(e) ? "not reported" : STATE_WORD[e.state]
}

// whereText places an entity: "Systemd units · marlin".
export function whereText(e: Pick<Entity, "group">, providerLabel: string): string {
  return e.group ? `${providerLabel} · ${e.group}` : providerLabel
}

// boundElsewhere lists the nodes other than self an entity is bound to.
export function boundElsewhere(e: Pick<Entity, "boundTo">, self: string): string[] {
  return (e.boundTo ?? []).filter((n) => n !== self)
}

// flatOptions lists the picker's entities in display order, for the arrow
// keys.
export function flatOptions(groups: Group[]): Entity[] {
  return groups.flatMap((g) => g.entities)
}

// itemValue is an item's value with its unit, or "no value yet".
export function itemValue(it: Pick<EntityItem, "value" | "unit">): string {
  if (it.value === "" || it.value === undefined) return "no value yet"
  return it.unit ? `${it.value} ${it.unit}` : it.value
}
